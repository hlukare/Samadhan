"""LangGraph agent loop — Master Plan §5, §8.

Agent runs after triage to gather the facts the drafting step (M9) needs:
transaction details (`check_transaction`), customer context
(`fetch_customer`), and grounding policy (`retrieve_policy`). The output
is a structured `findings` dict + a confidence score + a step-by-step
trace. No reply prose is produced here — that's M9's job.

The graph itself lives in `graph.py`; tools in `tools.py`; the orchestrator
that loads a ticket, runs the graph, and persists the result in `service.py`.
"""
