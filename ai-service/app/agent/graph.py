"""LangGraph StateGraph for the SAMADHAN resolution agent.

Shape:

   ┌──────┐  bound tools   ┌──────┐
   │agent │ ─────────────► │tools │
   └──┬───┘                └──┬───┘
      │  no more tool calls   │
      ▼                       ▼
   ┌──────┐                   │
   │ END  │ ◄─────────────────┘
   └──────┘

`agent` is a Groq-backed `langchain_groq.ChatGroq` instance with our three
tools bound. After every assistant message we inspect its `tool_calls`:
if any, route to `tools`; otherwise, terminate. Hard-cap at
`settings.agent_max_tool_calls` to avoid runaway loops.

The compiled graph is reusable across requests — the only per-request
state is the `AgentDeps` context var the tools read.
"""

from __future__ import annotations

import time
from collections.abc import Sequence
from dataclasses import dataclass, field
from typing import Annotated, Any, TypedDict

from langchain_core.messages import AIMessage, BaseMessage, HumanMessage, SystemMessage, ToolMessage
from langgraph.graph import END, StateGraph
from langgraph.graph.message import add_messages
from langgraph.prebuilt import ToolNode

from app.agent.tools import ALL_TOOLS
from app.config import settings
from app.log import log

SYSTEM_PROMPT = """You are SAMADHAN's complaint-resolution agent for Union Bank of India.

Your job: given a customer complaint, gather the facts a human-readable reply will need. You DO NOT write the reply itself — another module does that. You only collect the structured findings.

You have three tools:
  - check_transaction(rrn): pull a transaction's status, amount, beneficiary, failure reason
  - fetch_customer(customer_id): pull profile, tier, preferred language, identifiers, recent-complaint count
  - retrieve_policy(query, top_k): retrieve grounding passages from RBI master circulars

CRITICAL — issue every tool call you need in a SINGLE assistant turn (parallel tool calling). The three tools are independent: none consumes another's output, and all their inputs are available from the initial prompt. Do NOT call them sequentially across turns.

In your first turn, emit (in one message) the tool calls you need:
  - check_transaction with any RRN / UTR / transaction reference present in the complaint text. Skip this tool entirely if no such reference appears — do not invent one.
  - fetch_customer with the customer_id given in the prompt. Always include this.
  - retrieve_policy with a concise query tied to the complaint category (e.g. "UPI failed transaction compensation timeline" or "Internal Ombudsman scheme rejection appeal"). Always include this.

After the tool results return, respond (no more tool calls) with a short JSON object summarising your findings. The schema:

  {
    "summary": "one-sentence factual summary of what happened",
    "next_steps": ["short imperative steps the bank will take"],
    "promised_actions": [
      {"kind": "<chargeback|reversal|investigation|callback|none>", "deadline_days": <int>}
    ],
    "confidence": <float between 0 and 1>
  }

Be concise. Don't hallucinate transaction data — if check_transaction returns "not_found", say so in summary. Never invent RRNs."""


class AgentState(TypedDict):
    """LangGraph state. Messages accumulate; everything else is for telemetry."""

    messages: Annotated[list[BaseMessage], add_messages]
    started_at: float
    tool_call_count: int
    max_tool_calls: int
    max_seconds: int


@dataclass
class AgentOutcome:
    findings: dict[str, Any]
    confidence: float
    rationale: str
    trace: list[dict[str, Any]]
    tool_call_count: int
    tokens_input: int
    tokens_output: int
    status: str  # 'succeeded' | 'timeout' | 'failed'
    error: str | None
    model_name: str
    model_version: str
    prompt_version: str = "agent-v1"
    provider: str = "groq"
    started_at: float = field(default_factory=time.time)
    completed_at: float = field(default_factory=time.time)


def _build_llm() -> Any:
    """Pick the LangChain chat model that matches `settings.llm_provider`.

    ChatGroq, ChatGoogleGenerativeAI, and ChatOllama all expose the same
    `bind_tools` + `ainvoke` surface — the rest of the graph is
    provider-agnostic.

    Groq counts requested tokens against the daily TPD even on 429s, and
    the agent loop fires up to agent_max_tool_calls LLM calls per ticket;
    we default both providers' max_retries to 0 (env-overridable) so a
    rate-limited run doesn't 3x its token burn. Ollama (local) has no
    rate-limit retry to worry about.
    """
    if settings.llm_provider == "ollama-local":
        from langchain_ollama import ChatOllama

        return ChatOllama(
            base_url=settings.ollama_url,
            model=settings.ollama_model,
            temperature=0.1,
        )

    if settings.llm_provider == "gemini":
        from langchain_google_genai import ChatGoogleGenerativeAI

        if not settings.gemini_api_key:
            raise RuntimeError("GEMINI_API_KEY is required when LLM_PROVIDER=gemini")
        return ChatGoogleGenerativeAI(
            google_api_key=settings.gemini_api_key,
            model=settings.gemini_model,
            temperature=0.1,
            max_retries=settings.gemini_max_retries,
        )

    if settings.llm_provider != "groq":
        raise RuntimeError(
            f"agent graph: unsupported LLM_PROVIDER={settings.llm_provider!r}; "
            "the LangGraph agent supports 'groq', 'gemini', or 'ollama-local'."
        )
    from langchain_groq import ChatGroq

    return ChatGroq(
        api_key=settings.groq_api_key,
        model=settings.groq_model,
        temperature=0.1,
        max_retries=settings.groq_max_retries,
    )


def build_graph() -> Any:
    """Compile and return the agent StateGraph. Cached at module level."""
    llm = _build_llm()
    llm_with_tools = llm.bind_tools(ALL_TOOLS)

    async def agent_node(state: AgentState) -> dict[str, Any]:
        # Timeout / call-count guards. We surface them by emitting a final
        # AIMessage with no tool_calls so should_continue routes to END.
        if state["tool_call_count"] >= state["max_tool_calls"]:
            return {
                "messages": [
                    AIMessage(
                        content="(reached max_tool_calls; producing findings with what I have)"
                    )
                ]
            }
        if time.time() - state["started_at"] >= state["max_seconds"]:
            return {
                "messages": [
                    AIMessage(
                        content="(time budget exceeded; producing findings with what I have)"
                    )
                ]
            }
        response = await llm_with_tools.ainvoke(state["messages"])
        return {"messages": [response]}

    def should_continue(state: AgentState) -> str:
        last = state["messages"][-1]
        if isinstance(last, AIMessage) and last.tool_calls:
            return "tools"
        return END

    tool_node = ToolNode(ALL_TOOLS)

    async def tools_node(state: AgentState) -> dict[str, Any]:
        # Run the tools, but bump our counter so the next agent step can
        # enforce the cap. ToolNode itself is sync-friendly + handles async.
        new_state = await tool_node.ainvoke(state)
        # ToolNode returns {"messages": [...]}. Count tool calls from the
        # last AIMessage that triggered this run.
        ai_msg = next(
            (m for m in reversed(state["messages"]) if isinstance(m, AIMessage)), None
        )
        bumped = 0 if ai_msg is None else len(ai_msg.tool_calls or [])
        return {
            "messages": new_state["messages"],
            "tool_call_count": state["tool_call_count"] + bumped,
        }

    graph = StateGraph(AgentState)
    graph.add_node("agent", agent_node)
    graph.add_node("tools", tools_node)
    graph.set_entry_point("agent")
    graph.add_conditional_edges("agent", should_continue, {"tools": "tools", END: END})
    graph.add_edge("tools", "agent")
    return graph.compile()


_compiled_graph: Any | None = None


def get_compiled_graph() -> Any:
    global _compiled_graph
    if _compiled_graph is None:
        _compiled_graph = build_graph()
    return _compiled_graph


def reset_compiled_graph() -> None:
    global _compiled_graph
    _compiled_graph = None


def build_initial_messages(
    *,
    ticket_no: str,
    customer_id: str,
    category: str,
    primary_intent: str,
    severity: str | None,
    customer_text: str,
) -> list[BaseMessage]:
    """Render the LangGraph entry messages for one run."""
    return [
        SystemMessage(content=SYSTEM_PROMPT),
        HumanMessage(
            content=(
                f"Ticket: {ticket_no}\n"
                f"Customer: {customer_id}\n"
                f"Category: {category}\n"
                f"Primary intent: {primary_intent}\n"
                f"Severity: {severity or 'unknown'}\n"
                f"Complaint text (verbatim):\n---\n{customer_text}\n---"
            )
        ),
    ]


def trace_from_messages(messages: Sequence[BaseMessage]) -> list[dict[str, Any]]:
    """Flatten LangGraph messages into the JSONB shape stored on agent_runs."""
    trace: list[dict[str, Any]] = []
    for step, msg in enumerate(messages):
        if isinstance(msg, SystemMessage):
            continue  # system prompt is constant, not worth storing per run
        if isinstance(msg, HumanMessage):
            trace.append({"step": step, "kind": "input", "content": msg.content})
        elif isinstance(msg, AIMessage):
            if msg.tool_calls:
                for call in msg.tool_calls:
                    trace.append(
                        {
                            "step": step,
                            "kind": "tool_call",
                            "tool_name": call.get("name"),
                            "input": call.get("args"),
                            "tool_call_id": call.get("id"),
                        }
                    )
            else:
                trace.append({"step": step, "kind": "llm", "content": msg.content})
        elif isinstance(msg, ToolMessage):
            trace.append(
                {
                    "step": step,
                    "kind": "tool_result",
                    "tool_name": msg.name,
                    "output": _safe_json(msg.content),
                    "tool_call_id": getattr(msg, "tool_call_id", None),
                }
            )
    return trace


def _safe_json(content: Any) -> Any:
    """LangChain tool messages serialise to strings; restore JSON when it
    parses cleanly so the dashboard renders structured output."""
    if isinstance(content, (dict, list)):
        return content
    if not isinstance(content, str):
        return str(content)
    import json

    try:
        return json.loads(content)
    except (ValueError, TypeError):
        return content


def parse_final_findings(content: str) -> tuple[dict[str, Any], float]:
    """The final AIMessage is expected to be a JSON object matching the
    findings schema in SYSTEM_PROMPT. Best-effort parse; on failure the
    caller falls back to the raw content + confidence=0.5."""
    import json
    import re

    match = re.search(r"\{.*\}", content, flags=re.DOTALL)
    if not match:
        log.warning("agent_findings_no_json", content_len=len(content))
        return {"summary": content[:500], "next_steps": [], "promised_actions": []}, 0.5
    try:
        parsed = json.loads(match.group(0))
    except json.JSONDecodeError:
        log.warning("agent_findings_invalid_json", content_len=len(content))
        return {"summary": content[:500], "next_steps": [], "promised_actions": []}, 0.5
    confidence = float(parsed.pop("confidence", 0.75))
    confidence = max(0.0, min(confidence, 1.0))
    return parsed, confidence
