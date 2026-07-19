"use client";

// M15 — Ticket detail.
//
// Two-column layout: tabbed primary surface (Overview / Conversation / AI /
// Audit / Annexure) + sticky right-rail with SLA countdown, key facts, and
// quick actions. JSON viewer for agent traces. Audit-chain timeline.

import Link from "next/link";
import {
  Bot,
  CheckCircle2,
  ChevronRight,
  Clock,
  FileText,
  GitMerge,
  History,
  MessageSquare,
  PenLine,
  ShieldAlert,
  ShieldCheck,
} from "lucide-react";
import { createContext, useContext, useEffect, useRef, useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { toast } from "sonner";

import { JSONViewer } from "@/components/json-viewer/JSONViewer";
import { PlaybookCard } from "@/components/PlaybookCard";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type {
  Agent,
  AgentRun,
  AgentTraceStep,
  AnnexureReport,
  AuditEvent,
  Attachment,
  ChannelTouch,
  DraftReply,
  Escalation,
  Incident,
  IOReview,
  OpsAction,
  OpsActionStatus,
  ResolutionClass,
  TicketDetail,
  TicketLink,
} from "@/lib/api";
import { cn } from "@/lib/utils";
import {
  actorLabel,
  assuranceLabel,
  confidenceLabel,
  deliveryLabel,
  humanize,
  languageLabel,
  sentimentLabel,
} from "@/lib/vocab";

import { AnnexureButton } from "./AnnexureButton";
import { ReplyComposer } from "./ReplyComposer";
import { SendDraftButton } from "./SendDraftButton";
import { StatusControl } from "./StatusControl";
import { TicketWorkspace } from "./TicketWorkspace";
import {
  generateAnnexureAction,
  reassignTicketWithToast,
  submitToRBICMSFormAction,
} from "./actions";

// Default-off so the banker view stays plain language; staff opt in to see the
// engineering internals (model provenance, JSON payloads, hash chain, traces).
const TechnicalContext = createContext(false);
const useTechnical = () => useContext(TechnicalContext);

export function TicketDetailClient({
  ticket,
  isCompliance,
  canSend,
  agents,
}: {
  ticket: TicketDetail;
  isCompliance: boolean;
  canSend: boolean;
  agents: Agent[] | null;
}) {
  const [showTech, setShowTech] = useState(false);
  const staff = canSend || isCompliance;
  return (
    <TechnicalContext.Provider value={showTech}>
    <div className="grid grid-cols-12 gap-4">
      <div className="col-span-12 space-y-4 lg:col-span-9">
        <TicketHeader
          ticket={ticket}
          staff={staff}
          showTech={showTech}
          onToggleTech={setShowTech}
        />

        {ticket.incident ? <IncidentBanner incident={ticket.incident} /> : null}

        <Tabs defaultValue="overview" className="space-y-3">
          <TabsList>
            <TabsTrigger value="overview">
              <FileText className="h-3.5 w-3.5" />
              Overview
            </TabsTrigger>
            <TabsTrigger value="conversation">
              <MessageSquare className="h-3.5 w-3.5" />
              Conversation
              {ticket.channel_touches.length > 0 ? (
                <span className="ml-1 rounded bg-muted px-1 font-mono text-2xs text-muted-foreground">
                  {ticket.channel_touches.length}
                </span>
              ) : null}
            </TabsTrigger>
            <TabsTrigger value="ai">
              <Bot className="h-3.5 w-3.5" />
              AI
            </TabsTrigger>
            <TabsTrigger value="audit">
              <History className="h-3.5 w-3.5" />
              Audit
              {ticket.audit_events.length > 0 ? (
                <span className="ml-1 rounded bg-muted px-1 font-mono text-2xs text-muted-foreground">
                  {ticket.audit_events.length}
                </span>
              ) : null}
            </TabsTrigger>
            <TabsTrigger value="annexure">
              <ShieldCheck className="h-3.5 w-3.5" />
              Annexure-A
            </TabsTrigger>
            {canSend ? (
              <TabsTrigger value="workspace">
                <PenLine className="h-3.5 w-3.5" />
                Workspace
                {ticket.notes.length > 0 ? (
                  <span className="ml-1 rounded bg-muted px-1 font-mono text-2xs text-muted-foreground">
                    {ticket.notes.length}
                  </span>
                ) : null}
              </TabsTrigger>
            ) : null}
          </TabsList>

          <TabsContent value="overview" className="space-y-4">
            <OverviewTab ticket={ticket} />
          </TabsContent>
          <TabsContent value="conversation" className="space-y-4">
            <ConversationTab ticket={ticket} canSend={canSend} />
          </TabsContent>
          <TabsContent value="ai" className="space-y-4">
            <AITab ticket={ticket} canSend={canSend} />
          </TabsContent>
          <TabsContent value="audit" className="space-y-4">
            <AuditTab ticket={ticket} />
          </TabsContent>
          <TabsContent value="annexure" className="space-y-4">
            <AnnexureTab ticket={ticket} isCompliance={isCompliance} />
          </TabsContent>
          {canSend ? (
            <TabsContent value="workspace" className="space-y-4">
              <TicketWorkspace ticket={ticket} />
            </TabsContent>
          ) : null}
        </Tabs>
      </div>

      <aside className="col-span-12 lg:col-span-3">
        <div className="sticky top-4 space-y-3">
          <SLACard ticket={ticket} />
          {canSend ? <StatusControl ticket={ticket} /> : null}
          {ticket.playbook ? (
            <PlaybookCard
              playbook={ticket.playbook}
              ticketId={ticket.id}
              canCheck={canSend}
              caseFacts={caseFactsLine(ticket)}
              collapsible
            />
          ) : null}
          <FactsCard ticket={ticket} agents={agents} />
          <ActionsCard ticket={ticket} isCompliance={isCompliance} />
        </div>
      </aside>
    </div>
    </TechnicalContext.Provider>
  );
}

// ===== Header ============================================================

function TicketHeader({
  ticket,
  staff,
  showTech,
  onToggleTech,
}: {
  ticket: TicketDetail;
  staff: boolean;
  showTech: boolean;
  onToggleTech: (v: boolean) => void;
}) {
  return (
    <header className="space-y-1.5">
      <div className="flex items-center justify-between gap-2">
        <Link
          href="/tickets"
          className="inline-flex items-center text-xs text-primary hover:underline"
        >
          ← Back to queue
        </Link>
        {staff ? (
          <label className="flex items-center gap-1.5 text-2xs text-muted-foreground">
            <input
              type="checkbox"
              checked={showTech}
              onChange={(e) => onToggleTech(e.target.checked)}
              className="h-3 w-3"
            />
            Technical details
          </label>
        ) : null}
      </div>
      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1.5">
        <h1 className="font-mono text-lg font-semibold tracking-tight text-foreground">
          {ticket.ticket_no}
        </h1>
        <StatusBadge status={ticket.status} />
        <ClassPill cls={ticket.resolution_class} />
        {ticket.severity ? <SeverityBadge severity={ticket.severity} /> : null}
        {ticket.rbi_reportable ? (
          <Badge variant="warning">RBI reportable</Badge>
        ) : null}
        <span className="ml-auto text-2xs text-muted-foreground">
          {ticket.category_label ?? ticket.category ?? "Uncategorised"} · opened{" "}
          {new Date(ticket.opened_at).toLocaleString()}
        </span>
      </div>
    </header>
  );
}

// ===== Overview tab ======================================================

function OverviewTab({ ticket }: { ticket: TicketDetail }) {
  const tech = useTechnical();
  return (
    <>
      {ticket.parent_ticket_id ? (
        <Card>
          <CardContent className="flex items-center gap-3 p-4 text-sm">
            <GitMerge className="h-4 w-4 text-primary" />
            <span>
              {ticket.status === "merged" ? "Merged into" : "Child of"}{" "}
              <Link
                href={`/tickets/${ticket.parent_ticket_id}`}
                className="font-mono text-primary hover:underline"
              >
                parent ticket
              </Link>
              <span className="ml-2 text-muted-foreground">
                Ops Spec §3 rule {ticket.status === "merged" ? "3" : "4/5"}
              </span>
            </span>
          </CardContent>
        </Card>
      ) : null}

      <SectionCard title="Triage">
        <Grid>
          <Field label="Category">
            {ticket.category_label ?? ticket.category ?? "—"}
          </Field>
          <Field label="Sub-category">{ticket.sub_category ?? "—"}</Field>
          <Field label="Class"><ClassPill cls={ticket.resolution_class} /></Field>
          <Field label="Severity">{ticket.severity ?? "—"}</Field>
          <Field label="Sentiment">{sentimentLabel(ticket.sentiment)}</Field>
          <Field label="Product">{ticket.product ?? "—"}</Field>
          <Field label="Language">
            {languageLabel(ticket.detected_language ?? ticket.primary_language)}
          </Field>
          <Field label="AI confidence">{confidenceLabel(ticket.confidence)}</Field>
        </Grid>
        {ticket.key_issues && ticket.key_issues.length > 0 ? (
          <Callout label="Key issues">
            <div className="flex flex-wrap gap-1.5">
              {ticket.key_issues.map((issue, idx) => (
                <Badge key={idx} variant="muted">{issue}</Badge>
              ))}
            </div>
          </Callout>
        ) : null}
        {ticket.rationale ? (
          <Callout label="Why this category">{ticket.rationale}</Callout>
        ) : null}
        {ticket.root_cause_hypothesis ? (
          <Callout label="Root cause">{ticket.root_cause_hypothesis}</Callout>
        ) : null}
      </SectionCard>

      {ticket.queue_name ? (
        <SectionCard title="Routing — Ops Spec §7">
          <Grid>
            <Field label="Queue">
              <span className="font-mono">{ticket.queue_name}</span>
            </Field>
            <Field label="Scope">{humanize(ticket.queue_scope)}</Field>
            <Field label="Branch">{ticket.branch_code ?? "—"}</Field>
            <Field label="Customer tier">
              {ticket.customer_tier ?? "STANDARD"}
            </Field>
          </Grid>
        </SectionCard>
      ) : null}

      {ticket.children && ticket.children.length > 0 ? (
        <SectionCard title={`Linked / child tickets (${ticket.children.length})`}>
          <ul className="space-y-1.5 text-sm">
            {ticket.children.map((c) => (
              <ChildTicketItem key={c.id} child={c} />
            ))}
          </ul>
        </SectionCard>
      ) : null}

      {ticket.related_tickets && ticket.related_tickets.length > 0 ? (
        <SectionCard title={`Related tickets (${ticket.related_tickets.length})`}>
          <p className="mb-2 text-xs text-muted-foreground">
            Cross-category partial-overlap link (Ops Spec §3 rule 5/6) — kept as
            separate tickets, associated for the 360 view.
          </p>
          <ul className="space-y-1.5 text-sm">
            {ticket.related_tickets.map((c) => (
              <ChildTicketItem key={c.id} child={c} />
            ))}
          </ul>
        </SectionCard>
      ) : null}

      {tech && ticket.classification ? (
        <SectionCard title="Full classification">
          <JSONViewer value={ticket.classification} />
        </SectionCard>
      ) : null}

      {tech && ticket.model_name ? (
        <SectionCard title="Provenance">
          <Grid>
            <Field label="Model">{ticket.model_name}</Field>
            <Field label="Version">{ticket.model_version ?? "—"}</Field>
            <Field label="Prompt">{ticket.prompt_version ?? "—"}</Field>
            <Field label="Provider">{ticket.provider ?? "—"}</Field>
          </Grid>
        </SectionCard>
      ) : null}
    </>
  );
}

// ===== Conversation tab ===================================================

function ConversationTab({
  ticket,
  canSend,
}: {
  ticket: TicketDetail;
  canSend: boolean;
}) {
  const touches = ticket.channel_touches;
  // Chat model: the thread scrolls inside a bounded panel (newest at the
  // bottom, ORDER BY received_at ASC), and the composer sits below it always
  // in view. Beats window-level sticky, which floated the composer over a
  // thread that never scrolled. max-h is the tunable knob.
  const threadRef = useRef<HTMLOListElement>(null);
  useEffect(() => {
    const el = threadRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [touches.length]);
  return (
    <div className="space-y-4">
      {touches.length === 0 ? (
        <Card>
          <CardContent className="px-6 py-10 text-center text-sm text-muted-foreground">
            No messages on file. The Conversation tab will populate once the
            ticket has channel touches (WhatsApp, email, RBI CMS, etc.).
          </CardContent>
        </Card>
      ) : (
        <ol
          ref={threadRef}
          className="max-h-[55vh] space-y-3 overflow-y-auto pr-1"
        >
          {touches.map((t) => (
            <ConversationItem key={t.id} touch={t} />
          ))}
        </ol>
      )}
      {canSend ? <ReplyComposer ticket={ticket} /> : null}
    </div>
  );
}

function attachmentHref(uri: string): string {
  return `/api/attachments?uri=${encodeURIComponent(uri)}`;
}

function formatBytes(n?: number | null): string {
  if (!n || n <= 0) return "";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(0)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

// Renders the attachments carried on a channel_touch. Images preview inline;
// everything else is a download chip. Bytes stream through the /api/attachments
// server route so the bearer token never reaches the browser.
function AttachmentList({ attachments }: { attachments: Attachment[] }) {
  if (!attachments.length) return null;
  return (
    <ul className="mt-2 flex flex-wrap gap-2">
      {attachments.map((a) => {
        const isImage = (a.content_type ?? "").startsWith("image/");
        const label = a.filename || a.content_type || "attachment";
        const href = attachmentHref(a.uri);
        return (
          <li key={a.uri}>
            <a
              href={href}
              target="_blank"
              rel="noreferrer"
              title={`${label}${a.size_bytes ? ` · ${formatBytes(a.size_bytes)}` : ""}`}
              className="block"
            >
              {isImage ? (
                // eslint-disable-next-line @next/next/no-img-element
                <img
                  src={href}
                  alt={label}
                  className="max-h-40 rounded-md border border-border object-cover"
                />
              ) : (
                <span className="inline-flex items-center gap-1.5 rounded-md border border-border bg-surface-muted px-2 py-1 text-xs text-foreground hover:bg-surface-muted/70">
                  <span aria-hidden>📎</span>
                  <span className="max-w-[16rem] truncate">{label}</span>
                  {a.size_bytes ? (
                    <span className="text-muted-foreground/80">
                      {formatBytes(a.size_bytes)}
                    </span>
                  ) : null}
                </span>
              )}
            </a>
          </li>
        );
      })}
    </ul>
  );
}

function ConversationItem({ touch }: { touch: ChannelTouch }) {
  const tech = useTechnical();
  const inbound = touch.direction === "in";
  return (
    <li
      className={cn(
        "flex",
        inbound ? "justify-start" : "justify-end",
      )}
    >
      <article
        className={cn(
          "max-w-2xl rounded-lg border p-3 shadow-xs",
          inbound
            ? "border-border bg-card"
            : "border-info-soft bg-info-soft/40",
        )}
      >
        <header className="flex items-center gap-2 text-2xs uppercase tracking-wider text-muted-foreground">
          <Badge variant={inbound ? "muted" : "primary"}>{humanize(touch.channel)}</Badge>
          <span>{inbound ? "Customer" : "Bank"}</span>
          {tech && touch.source_ticket_no ? (
            <span className="rounded bg-surface-muted px-1.5 py-0.5 font-mono normal-case text-muted-foreground/80">
              via {touch.source_ticket_no}
            </span>
          ) : null}
          {touch.language ? (
            <span className="normal-case text-muted-foreground/80">
              {languageLabel(touch.language)}
            </span>
          ) : null}
          {touch.delivery_status ? (
            <span className="normal-case text-muted-foreground/80">
              · {deliveryLabel(touch.delivery_status)}
            </span>
          ) : null}
          <span className="ml-auto normal-case">
            {new Date(touch.received_at).toLocaleString()}
          </span>
        </header>
        <p className="mt-2 whitespace-pre-wrap text-sm text-foreground">
          {touch.raw_content}
        </p>
        {touch.attachments?.length ? (
          <AttachmentList attachments={touch.attachments} />
        ) : null}
        {tech && touch.external_message_id ? (
          <p className="mt-2 font-mono text-2xs text-muted-foreground/70">
            {touch.external_message_id}
          </p>
        ) : null}
      </article>
    </li>
  );
}

// ===== AI tab =============================================================

function AITab({ ticket, canSend }: { ticket: TicketDetail; canSend: boolean }) {
  return (
    <>
      {ticket.latest_agent_run ? (
        <SectionCard title="AI assistant">
          <AgentRunPanel run={ticket.latest_agent_run} />
        </SectionCard>
      ) : (
        <Card>
          <CardContent className="px-6 py-8 text-center text-sm text-muted-foreground">
            The AI assistant has not run on this ticket yet. It runs
            automatically after triage for tickets that need a drafted reply.
          </CardContent>
        </Card>
      )}

      {ticket.latest_draft ? (
        <SectionCard title="Reply draft">
          <DraftPanel
            draft={ticket.latest_draft}
            ticketId={ticket.id}
            canSend={canSend}
            fourEyesPending={ticket.four_eyes_pending}
          />
        </SectionCard>
      ) : null}

      {ticket.ops_actions && ticket.ops_actions.length > 0 ? (
        <SectionCard title="Ops actions">
          <ul className="space-y-2 text-sm">
            {ticket.ops_actions.map((a) => (
              <OpsActionItem key={a.id} action={a} />
            ))}
          </ul>
        </SectionCard>
      ) : null}
    </>
  );
}

function AgentRunPanel({ run }: { run: AgentRun }) {
  const tech = useTechnical();
  const findings = (run.findings ?? null) as
    | {
        summary?: string;
        // next_steps (LLM advice) intentionally not surfaced — the Resolution
        // playbook owns procedure (deterministic, auditable). The AI tab shows
        // facts (summary) + committed SLA promises only.
        promised_actions?: Array<{ kind?: string; deadline_days?: number }>;
      }
    | null;
  return (
    <div className="space-y-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <AgentStatusBadge status={run.status} />
        <span className="text-xs text-muted-foreground">
          {run.tool_calls} automated check{run.tool_calls === 1 ? "" : "s"}
        </span>
        {run.confidence !== null ? (
          <Badge variant="primary">Confidence: {confidenceLabel(run.confidence)}</Badge>
        ) : null}
        <span className="text-xs text-muted-foreground">
          {new Date(run.started_at).toLocaleString()}
          {run.completed_at
            ? ` · finished ${new Date(run.completed_at).toLocaleString()}`
            : ""}
        </span>
      </div>

      {run.error ? (
        tech ? (
          <Callout tone="destructive" label="Error">{run.error}</Callout>
        ) : (
          <Callout tone="destructive" label="Note">
            The AI assistant could not complete automatically — please review
            and reply manually.
          </Callout>
        )
      ) : null}

      {findings?.summary ? (
        <Callout label="Summary">{findings.summary}</Callout>
      ) : null}
      {Array.isArray(findings?.promised_actions) &&
      findings.promised_actions.length > 0 ? (
        <Callout label="Promised actions">
          <ul className="ml-4 list-disc space-y-0.5">
            {findings.promised_actions.map((p, idx) => (
              <li key={idx} className="font-mono">
                {p.kind ?? "—"}
                {typeof p.deadline_days === "number"
                  ? ` (within ${p.deadline_days} d)`
                  : ""}
              </li>
            ))}
          </ul>
        </Callout>
      ) : null}

      {tech && run.trace && run.trace.length > 0 ? (
        <details className="rounded-md border border-border bg-surface-muted/60 p-3">
          <summary className="cursor-pointer text-2xs font-medium uppercase tracking-wider text-muted-foreground">
            Tool-call trace · {run.trace.length} step{run.trace.length === 1 ? "" : "s"}
          </summary>
          <ol className="mt-3 space-y-3">
            {run.trace.map((step, idx) => (
              <TraceStep key={idx} step={step} />
            ))}
          </ol>
        </details>
      ) : null}
    </div>
  );
}

function TraceStep({ step }: { step: AgentTraceStep }) {
  const kindVariant: Record<AgentTraceStep["kind"], "muted" | "primary" | "warning" | "success"> = {
    input:       "muted",
    llm:         "primary",
    tool_call:   "warning",
    tool_result: "success",
  };
  return (
    <li className="rounded-md border border-border bg-card p-2.5">
      <div className="flex items-center gap-2">
        <span className="font-mono text-2xs text-muted-foreground/70">
          #{step.step}
        </span>
        <Badge variant={kindVariant[step.kind]}>{step.kind.replace("_", " ")}</Badge>
        {step.tool_name ? (
          <span className="font-mono text-xs text-foreground">{step.tool_name}</span>
        ) : null}
      </div>
      {step.input ? (
        <div className="mt-2 rounded bg-surface-muted/80 p-2">
          <JSONViewer value={step.input} />
        </div>
      ) : null}
      {step.output !== undefined && step.output !== null ? (
        <div className="mt-2 rounded bg-surface-muted/80 p-2">
          {typeof step.output === "string" ? (
            <pre className="whitespace-pre-wrap font-mono text-xs text-foreground">
              {step.output}
            </pre>
          ) : (
            <JSONViewer value={step.output} />
          )}
        </div>
      ) : null}
      {step.content ? (
        <p className="mt-2 whitespace-pre-wrap text-xs text-muted-foreground">
          {step.content}
        </p>
      ) : null}
    </li>
  );
}

function DraftPanel({
  draft,
  ticketId,
  canSend,
  fourEyesPending,
}: {
  draft: DraftReply;
  ticketId: string;
  canSend: boolean;
  fourEyesPending: boolean;
}) {
  const tech = useTechnical();
  return (
    <div className="space-y-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <AutoSendBadge autoSend={draft.auto_send} sent={draft.sent} />
        <Badge variant="muted">{languageLabel(draft.language)}</Badge>
        <Badge variant="muted">{humanize(draft.channel)}</Badge>
        <Badge variant="primary">Confidence: {confidenceLabel(draft.confidence)}</Badge>
        <SupervisorBadge review={draft.review} />
        <span className="text-xs text-muted-foreground">
          {new Date(draft.created_at).toLocaleString()}
        </span>
      </div>

      {canSend ? (
        <SendDraftButton
          ticketId={ticketId}
          alreadySent={draft.sent}
          fourEyesPending={fourEyesPending}
        />
      ) : null}

      {draft.subject ? (
        <div className="rounded-md border border-border bg-surface-muted/60 p-3">
          <div className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
            Subject
          </div>
          <div className="mt-1 text-foreground">{draft.subject}</div>
        </div>
      ) : null}

      <pre className="whitespace-pre-wrap rounded-md border border-border bg-surface-muted/60 p-3 font-sans text-sm leading-relaxed text-foreground">
        {draft.body}
      </pre>

      {draft.citations.length > 0 ? (
        <details className="rounded-md border border-border bg-surface-muted/60 p-3">
          <summary className="cursor-pointer text-2xs font-medium uppercase tracking-wider text-muted-foreground">
            Citations · {draft.citations.length}
          </summary>
          <ul className="mt-2 space-y-2">
            {draft.citations.map((c) => (
              <li key={c.id} className="rounded border border-border bg-card p-2">
                <div className="flex items-baseline justify-between gap-2">
                  <div className="text-xs font-medium text-foreground">
                    {c.source_title ?? "Source"}
                    {c.paragraph_ref ? (
                      <span className="ml-1 text-muted-foreground">
                        · {c.paragraph_ref}
                      </span>
                    ) : null}
                  </div>
                  {tech && c.relevance != null ? (
                    <span className="font-mono text-2xs text-muted-foreground">
                      r={c.relevance.toFixed(2)}
                    </span>
                  ) : null}
                </div>
                <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                  {c.passage}
                </p>
              </li>
            ))}
          </ul>
        </details>
      ) : null}
    </div>
  );
}

// ===== Audit tab ==========================================================

function AuditTab({ ticket }: { ticket: TicketDetail }) {
  const events = ticket.audit_events;
  const verified = verifyChain(events);
  return (
    <>
      <SectionCard
        title="Hash-chained audit trail"
        right={
          events.length > 0 ? (
            verified ? (
              <Badge variant="success">
                <CheckCircle2 className="h-3 w-3" />
                Chain intact · {events.length}
              </Badge>
            ) : (
              <Badge variant="destructive">
                <ShieldAlert className="h-3 w-3" />
                Chain mismatch detected
              </Badge>
            )
          ) : null
        }
      >
        {events.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            No audit events recorded yet.
          </p>
        ) : (
          <ol className="space-y-2.5">
            {events.map((e, idx) => (
              <AuditEventItem key={e.id} event={e} index={idx} />
            ))}
          </ol>
        )}
      </SectionCard>

      {ticket.escalations && ticket.escalations.length > 0 ? (
        <SectionCard title={`Escalations · ${ticket.escalations.length}`}>
          <ol className="space-y-2 text-sm">
            {ticket.escalations.map((e) => (
              <EscalationItem key={e.id} esc={e} />
            ))}
          </ol>
        </SectionCard>
      ) : null}

      {ticket.io_reviews && ticket.io_reviews.length > 0 ? (
        <SectionCard title="Internal Ombudsman reviews">
          <ul className="space-y-2 text-sm">
            {ticket.io_reviews.map((r) => (
              <IOReviewItem key={r.id} review={r} />
            ))}
          </ul>
        </SectionCard>
      ) : null}
    </>
  );
}

function AuditEventItem({
  event,
  index,
}: {
  event: AuditEvent;
  index: number;
}) {
  const tech = useTechnical();
  const [showState, setShowState] = useState(false);
  const hasState = event.before_state || event.after_state;
  return (
    <li className="rounded-md border border-border bg-card p-3">
      <div className="flex items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-mono text-2xs text-muted-foreground/70">
            #{index + 1}
          </span>
          <Badge variant="muted">{actorLabel(event.actor_type)}</Badge>
          <span className="text-xs text-foreground">
            {humanize(event.action)}
          </span>
          <Badge variant="outline">{humanize(event.scope)}</Badge>
        </div>
        <span className="text-2xs text-muted-foreground">
          {new Date(event.at).toLocaleString()}
        </span>
      </div>
      {event.reason ? (
        <p className="mt-1.5 text-xs text-muted-foreground">{event.reason}</p>
      ) : null}
      {tech ? (
        <div className="mt-2 flex items-center gap-3 font-mono text-2xs text-muted-foreground/80">
          <span title={event.prev_hash}>
            prev <span className="text-muted-foreground">{event.prev_hash.slice(0, 12)}…</span>
          </span>
          <ChevronRight className="h-3 w-3" />
          <span title={event.this_hash}>
            this <span className="text-foreground">{event.this_hash.slice(0, 12)}…</span>
          </span>
        </div>
      ) : null}
      {tech && hasState ? (
        <>
          <button
            type="button"
            onClick={() => setShowState((s) => !s)}
            className="mt-2 text-2xs uppercase tracking-wider text-primary hover:underline"
          >
            {showState ? "Hide" : "Show"} state diff
          </button>
          {showState ? (
            <div className="mt-2 grid grid-cols-1 gap-2 md:grid-cols-2">
              {event.before_state ? (
                <div className="rounded bg-surface-muted/80 p-2">
                  <div className="mb-1 text-2xs font-medium uppercase tracking-wider text-muted-foreground">
                    before
                  </div>
                  <JSONViewer value={event.before_state} />
                </div>
              ) : null}
              {event.after_state ? (
                <div className="rounded bg-surface-muted/80 p-2">
                  <div className="mb-1 text-2xs font-medium uppercase tracking-wider text-muted-foreground">
                    after
                  </div>
                  <JSONViewer value={event.after_state} />
                </div>
              ) : null}
            </div>
          ) : null}
        </>
      ) : null}
    </li>
  );
}

// Verify the internal consistency of the per-ticket sub-chain. The first
// event's prev_hash legitimately points to the previous entry in the global
// chain (which we don't load), so we can't anchor it; instead we check that
// every subsequent event's prev_hash equals the previous event's this_hash.
function verifyChain(events: AuditEvent[]): boolean {
  for (let i = 1; i < events.length; i++) {
    if (events[i].prev_hash !== events[i - 1].this_hash) return false;
  }
  return true;
}

// ===== Annexure tab =======================================================

function AnnexureTab({
  ticket,
  isCompliance,
}: {
  ticket: TicketDetail;
  isCompliance: boolean;
}) {
  return (
    <SectionCard title="Annexure-A · RBI Ombudsman final response">
      <AnnexurePanel
        ticketId={ticket.id}
        report={ticket.latest_annexure_a ?? null}
        canGenerate={isCompliance}
      />
    </SectionCard>
  );
}

function AnnexurePanel({
  ticketId,
  report,
  canGenerate,
}: {
  ticketId: string;
  report: AnnexureReport | null;
  canGenerate: boolean;
}) {
  const tech = useTechnical();
  if (report) {
    const short = report.file_hash.slice(0, 12);
    return (
      <div className="space-y-3 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant="success">generated</Badge>
          {tech ? (
            <span className="font-mono text-xs text-muted-foreground">
              {short}…
            </span>
          ) : null}
          <span className="text-xs text-muted-foreground">
            {new Date(report.generated_at).toLocaleString()}
          </span>
          {report.submitted_to_rbi ? (
            <Badge variant="primary">
              submitted to RBI CMS
              {report.rbi_acknowledgement_no ? ` · ${report.rbi_acknowledgement_no}` : ""}
            </Badge>
          ) : null}
        </div>
        <p className="text-xs text-muted-foreground">
          The Annexure-A document is the bank&apos;s final response per the RBI
          Integrated Ombudsman Scheme 2021. The customer has 30 days from
          generation to escalate to the external Banking Ombudsman.
        </p>
        <div className="flex flex-wrap items-center gap-3">
          <a
            href={`/api/annexure/${report.id}`}
            className="inline-flex items-center rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground transition-colors hover:opacity-90"
          >
            Download PDF
          </a>
          {canGenerate ? (
            <form action={generateAnnexureAction}>
              <input type="hidden" name="ticket_id" value={ticketId} />
              <button
                type="submit"
                className="inline-flex items-center rounded-md border border-input bg-background px-3 py-1.5 text-xs font-medium text-foreground hover:bg-surface-muted"
              >
                Regenerate
              </button>
            </form>
          ) : null}
          {canGenerate && !report.submitted_to_rbi ? (
            <form action={submitToRBICMSFormAction}>
              <input type="hidden" name="ticket_id" value={ticketId} />
              <button
                type="submit"
                className="inline-flex items-center rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground transition-colors hover:opacity-90"
              >
                Submit to RBI CMS
              </button>
            </form>
          ) : null}
        </div>
      </div>
    );
  }
  if (!canGenerate) {
    return (
      <p className="text-sm text-muted-foreground">
        No Annexure-A on file. Compliance must generate the final-response PDF
        before the customer can be informed of their right to approach the RBI
        Banking Ombudsman.
      </p>
    );
  }
  return (
    <div className="space-y-3 text-sm">
      <p className="text-muted-foreground">
        Generates the RBI RB-IOS 2021 final-response PDF, uploads it to MinIO,
        and records the action in the hash-chained audit log.
      </p>
      <form action={generateAnnexureAction}>
        <input type="hidden" name="ticket_id" value={ticketId} />
        <button
          type="submit"
          className="inline-flex items-center rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground transition-colors hover:opacity-90"
        >
          Generate Annexure-A
        </button>
      </form>
    </div>
  );
}

// ===== Right-rail cards ===================================================

function SLACard({ ticket }: { ticket: TicketDetail }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(t);
  }, []);

  if (!ticket.sla_resolution_deadline && !ticket.sla_response_deadline) {
    return (
      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="flex items-center gap-2 text-sm">
            <Clock className="h-3.5 w-3.5 text-muted-foreground" />
            SLA
          </CardTitle>
        </CardHeader>
        <CardContent className="pt-0 text-xs text-muted-foreground">
          No SLA policy attached yet.
        </CardContent>
      </Card>
    );
  }
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="flex items-center gap-2 text-sm">
          <Clock className="h-3.5 w-3.5 text-muted-foreground" />
          SLA
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-3 pt-0">
        {ticket.sla_paused_at ? (
          <div className="rounded bg-warning-soft px-2 py-1 text-2xs font-medium uppercase tracking-wide text-warning">
            Paused — awaiting customer
          </div>
        ) : null}
        {ticket.sla_response_deadline ? (
          <SLARow
            label="Response"
            deadline={ticket.sla_response_deadline}
            now={now}
            resolvedAt={ticket.resolved_at}
          />
        ) : null}
        {ticket.sla_resolution_deadline ? (
          <SLARow
            label="Resolution"
            deadline={ticket.sla_resolution_deadline}
            now={now}
            resolvedAt={ticket.resolved_at}
          />
        ) : null}
        {ticket.sla_breach_count > 0 ? (
          <div className="rounded bg-brand-soft px-2 py-1 text-2xs font-medium uppercase tracking-wide text-destructive">
            breached × {ticket.sla_breach_count}
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}

function SLARow({
  label,
  deadline,
  now,
  resolvedAt,
}: {
  label: string;
  deadline: string;
  now: number;
  resolvedAt: string | null | undefined;
}) {
  const deadlineMs = new Date(deadline).getTime();
  const resolved = resolvedAt ? new Date(resolvedAt).getTime() : null;
  const cutoff = resolved !== null && resolved < deadlineMs ? resolved : now;
  const diffMs = deadlineMs - cutoff;
  const breached = diffMs < 0;
  const cliff = !breached && diffMs < 60 * 60 * 1000; // <1h
  const text = breached
    ? `breached ${formatDuration(-diffMs)} ago`
    : resolved && resolved < deadlineMs
      ? `met with ${formatDuration(diffMs)} to spare`
      : `${formatDuration(diffMs)} left`;
  return (
    <div>
      <div className="flex items-center justify-between text-2xs uppercase tracking-wider text-muted-foreground">
        <span>{label}</span>
        <span className="font-mono normal-case">
          {new Date(deadline).toLocaleString()}
        </span>
      </div>
      <div
        className={cn(
          "mt-1 inline-flex items-center rounded-sm px-1.5 py-0.5 text-2xs font-medium",
          breached
            ? "bg-brand-soft text-destructive"
            : cliff
              ? "bg-warning-soft text-warning"
              : "bg-success-soft text-success",
        )}
      >
        {text}
      </div>
    </div>
  );
}

function formatDuration(ms: number): string {
  const total = Math.max(0, Math.floor(ms / 60_000));
  const days = Math.floor(total / (60 * 24));
  const hours = Math.floor((total % (60 * 24)) / 60);
  const minutes = total % 60;
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  return `${minutes}m`;
}

// Deterministic per-ticket facts for the playbook header — pulled from the
// agent's check_transaction tool result + the draft's top citation. No LLM
// call, so nothing here can hallucinate. Returns null when there's nothing
// concrete (e.g. informational Class-A tickets with no transaction).
function caseFactsLine(ticket: TicketDetail): string | null {
  const parts: string[] = [];
  const txn = findCheckTransaction(ticket.latest_agent_run?.trace ?? null);
  if (txn) {
    if (txn.rrn) parts.push(`RRN ${String(txn.rrn)}`);
    const amt = txn.amount_inr;
    if (typeof amt === "number") parts.push(`₹${amt.toLocaleString("en-IN")}`);
    else if (amt) parts.push(`₹${String(amt)}`);
    if (txn.status) parts.push(String(txn.status).replace(/_/g, " "));
  }
  const cite = ticket.latest_draft?.citations?.[0];
  const ref = cite?.paragraph_ref ?? cite?.source_title;
  if (ref) parts.push(`Ref: ${ref}`);
  return parts.length > 0 ? parts.join(" · ") : null;
}

function findCheckTransaction(
  trace: AgentTraceStep[] | null,
): Record<string, unknown> | null {
  if (!trace) return null;
  for (const s of trace) {
    if (
      s.kind === "tool_result" &&
      s.tool_name === "check_transaction" &&
      s.output &&
      typeof s.output === "object"
    ) {
      const out = s.output as Record<string, unknown>;
      if (out.status !== "not_found") return out;
    }
  }
  return null;
}

function FactsCard({ ticket, agents }: { ticket: TicketDetail; agents: Agent[] | null }) {
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">Details</CardTitle>
      </CardHeader>
      <CardContent className="space-y-2 pt-0 text-xs">
        <FactRow label="Customer" value={ticket.customer_name ?? "Unidentified"} />
        {ticket.customer_cif ? (
          <FactRow label="CIF" value={ticket.customer_cif} mono />
        ) : null}
        <FactRow label="Phone" value={ticket.customer_phone ?? "—"} mono />
        <FactRow label="Tier" value={ticket.customer_tier ?? "STANDARD"} />
        <FactRow
          label="Identity"
          value={assuranceLabel(ticket.assurance_tier)}
        />
        {ticket.queue_name ? (
          <FactRow label="Queue" value={ticket.queue_name} mono />
        ) : null}
        {ticket.branch_code ? (
          <FactRow label="Branch" value={ticket.branch_code} mono />
        ) : null}
        <FactRow label="Assigned to" value={ticket.assigned_to_name ?? "Unassigned"} />
        {agents ? (
          <ReassignControl
            ticketId={ticket.id}
            agents={agents}
            currentUsername={ticket.assigned_to_username ?? null}
          />
        ) : null}
        <Separator className="my-1" />
        <FactRow
          label="Opened"
          value={new Date(ticket.opened_at).toLocaleString()}
        />
        {ticket.resolved_at ? (
          <FactRow
            label="Resolved"
            value={new Date(ticket.resolved_at).toLocaleString()}
          />
        ) : null}
      </CardContent>
    </Card>
  );
}

function ReassignControl({
  ticketId,
  agents,
  currentUsername,
}: {
  ticketId: string;
  agents: Agent[];
  currentUsername: string | null;
}) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  const [selected, setSelected] = useState("");

  const reassign = () =>
    startTransition(async () => {
      const res = await reassignTicketWithToast(ticketId, selected);
      if (res.ok) {
        toast.success(res.message);
        setSelected("");
        router.refresh();
      } else {
        toast.error(res.message);
      }
    });

  return (
    <div className="flex items-center gap-1.5">
      <select
        value={selected}
        onChange={(e) => setSelected(e.target.value)}
        className="min-w-0 flex-1 rounded border border-border bg-background px-1.5 py-1 text-xs"
        aria-label="Reassign to agent"
      >
        <option value="">Reassign to…</option>
        {agents.map((a) => (
          <option key={a.id} value={a.id} disabled={a.username === currentUsername}>
            {a.display_name} ({a.workload}/{a.capacity}
            {a.username === currentUsername ? " · current" : ""})
          </option>
        ))}
      </select>
      <Button size="sm" variant="outline" onClick={reassign} disabled={pending || !selected}>
        Go
      </Button>
    </div>
  );
}

function FactRow({
  label,
  value,
  mono,
}: {
  label: string;
  value: string;
  mono?: boolean;
}) {
  return (
    <div className="flex items-baseline justify-between gap-2">
      <span className="text-muted-foreground">{label}</span>
      <span className={cn("text-right text-foreground", mono && "font-mono")}>
        {value}
      </span>
    </div>
  );
}

function ActionsCard({
  ticket,
  isCompliance,
}: {
  ticket: TicketDetail;
  isCompliance: boolean;
}) {
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">Quick actions</CardTitle>
      </CardHeader>
      <CardContent className="space-y-2 pt-0">
        {isCompliance ? (
          <AnnexureButton
            ticketId={ticket.id}
            alreadyGenerated={Boolean(ticket.latest_annexure_a)}
          />
        ) : (
          <p className="text-2xs text-muted-foreground">
            Annexure-A generation is compliance-only.
          </p>
        )}
        {ticket.latest_annexure_a ? (
          <a
            href={`/api/annexure/${ticket.latest_annexure_a.id}`}
            className="inline-flex w-full items-center justify-center rounded-md border border-input bg-background px-3 py-1.5 text-xs font-medium text-foreground hover:bg-surface-muted"
          >
            Download PDF
          </a>
        ) : null}
      </CardContent>
    </Card>
  );
}

// ===== Shared building blocks =============================================

function SectionCard({
  title,
  right,
  children,
}: {
  title: string;
  right?: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between pb-2">
        <CardTitle className="text-sm">{title}</CardTitle>
        {right}
      </CardHeader>
      <CardContent className="pt-0">{children}</CardContent>
    </Card>
  );
}

function Grid({ children }: { children: React.ReactNode }) {
  return (
    <dl className="grid grid-cols-2 gap-x-6 gap-y-3 text-sm md:grid-cols-3 xl:grid-cols-4">
      {children}
    </dl>
  );
}

function Field({
  label,
  capitalize,
  children,
}: {
  label: string;
  capitalize?: boolean;
  children: React.ReactNode;
}) {
  return (
    <div>
      <dt className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
        {label}
      </dt>
      <dd
        className={cn(
          "mt-0.5 text-foreground",
          capitalize && "capitalize",
        )}
      >
        {children}
      </dd>
    </div>
  );
}

function Callout({
  label,
  tone,
  children,
}: {
  label: string;
  tone?: "destructive";
  children: React.ReactNode;
}) {
  return (
    <div
      className={cn(
        "mt-3 rounded-md border p-3 text-sm",
        tone === "destructive"
          ? "border-destructive/30 bg-brand-soft text-destructive"
          : "border-border bg-surface-muted/60 text-foreground",
      )}
    >
      <span className="mr-1 text-2xs font-medium uppercase tracking-wider text-muted-foreground">
        {label}:
      </span>
      {children}
    </div>
  );
}

function ChildTicketItem({ child }: { child: TicketLink }) {
  return (
    <li className="flex items-center gap-2">
      <Link
        href={`/tickets/${child.id}`}
        className="font-mono text-primary hover:underline"
      >
        {child.ticket_no}
      </Link>
      <span className="text-muted-foreground">
        {child.category ?? "—"} · {child.severity ?? "—"} · {child.status}
      </span>
    </li>
  );
}

function EscalationItem({ esc }: { esc: Escalation }) {
  const variant = esc.reason.includes("legal") || esc.reason.includes("fraud") || esc.reason === "customer_rejection"
    ? "destructive"
    : esc.reason.includes("breach")
      ? "warning"
      : "primary";
  return (
    <li className="rounded-md border border-border bg-card p-3">
      <div className="flex items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant="muted">L{esc.escalation_level}</Badge>
          <Badge variant={variant}>{esc.reason.replace(/_/g, " ")}</Badge>
          {esc.escalation_to_role ? (
            <span className="text-xs text-muted-foreground">
              → {esc.escalation_to_role.replace(/_/g, " ")}
            </span>
          ) : null}
        </div>
        <span className="text-2xs text-muted-foreground">
          {new Date(esc.at).toLocaleString()}
        </span>
      </div>
      {esc.reason_detail ? (
        <p className="mt-1 text-xs text-muted-foreground">{esc.reason_detail}</p>
      ) : null}
    </li>
  );
}

function IOReviewItem({ review }: { review: IOReview }) {
  const decision = review.decision ?? "pending";
  const variant: Record<string, "muted" | "success" | "destructive" | "warning"> = {
    pending: "warning",
    upheld: "success",
    reversed: "destructive",
    partially_reversed: "warning",
  };
  return (
    <li className="rounded-md border border-border bg-card p-3">
      <div className="flex items-center justify-between gap-2">
        <Badge variant={variant[decision] ?? "muted"}>
          {decision.replace(/_/g, " ")}
        </Badge>
        <span className="text-2xs text-muted-foreground">
          requested {new Date(review.requested_at).toLocaleString()}
          {review.decided_at
            ? ` · decided ${new Date(review.decided_at).toLocaleString()}`
            : ""}
        </span>
      </div>
      {review.rationale ? (
        <p className="mt-1 text-xs text-muted-foreground">{review.rationale}</p>
      ) : null}
    </li>
  );
}

function OpsActionItem({ action }: { action: OpsAction }) {
  const tech = useTechnical();
  const variant: Record<OpsActionStatus, "muted" | "primary" | "success" | "destructive" | "warning"> = {
    requested:   "muted",
    authorised:  "primary",
    in_progress: "primary",
    completed:   "success",
    failed:      "destructive",
    cancelled:   "muted",
  };
  return (
    <li className="rounded-md border border-border bg-card p-3">
      <div className="flex items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-foreground">{humanize(action.kind)}</span>
          <Badge variant={variant[action.status]}>
            {action.status.replace("_", " ")}
          </Badge>
        </div>
        <span className="text-2xs text-muted-foreground">
          {new Date(action.requested_at).toLocaleString()}
          {action.completed_at
            ? ` · completed ${new Date(action.completed_at).toLocaleString()}`
            : ""}
        </span>
      </div>
      {action.failed_reason ? (
        <p className="mt-1 text-xs text-destructive">{action.failed_reason}</p>
      ) : null}
      {tech && action.result_payload ? (
        <div className="mt-2 rounded bg-surface-muted/80 p-2">
          <JSONViewer value={action.result_payload} />
        </div>
      ) : null}
    </li>
  );
}

function IncidentBanner({ incident }: { incident: Incident }) {
  return (
    <Link href={`/incidents/${incident.id}`} className="block">
      <Card className="border-warning/40 bg-warning-soft transition-colors hover:bg-warning-soft/70">
        <CardContent className="space-y-1 p-3 text-sm">
          <div className="flex flex-wrap items-center gap-2">
            <SeverityBadge severity={incident.severity} />
            <span className="font-medium text-foreground">
              Part of incident INC-{incident.id.slice(0, 8)}
            </span>
            <span className="text-xs text-muted-foreground">
              {incident.affected_ticket_count} tickets ·
              {" "}{incident.affected_customer_count} customers
            </span>
            {incident.geo_city ? (
              <span className="text-xs text-muted-foreground">
                · {incident.geo_city}
              </span>
            ) : null}
            {incident.affected_category ? (
              <span className="text-xs text-muted-foreground">
                · {incident.affected_category.replace(/_/g, " ")}
              </span>
            ) : null}
            <span className="ml-auto inline-flex items-center text-xs font-medium text-primary">
              View incident <ChevronRight className="h-3 w-3" />
            </span>
          </div>
          {incident.root_cause_hypothesis ? (
            <p className="text-xs text-foreground/80">
              <span className="font-medium">Root cause hypothesis:</span>{" "}
              {incident.root_cause_hypothesis}
            </p>
          ) : null}
        </CardContent>
      </Card>
    </Link>
  );
}

// ===== Pills / Badges =====================================================

function StatusBadge({ status }: { status: string }) {
  const variant: Record<string, "muted" | "primary" | "success" | "warning" | "destructive"> = {
    open:                 "muted",
    triaged:              "primary",
    assigned:             "primary",
    in_review:            "warning",
    awaiting_customer:    "warning",
    awaiting_third_party: "warning",
    escalated:            "destructive",
    resolved:             "success",
    closed:               "success",
    withdrawn:            "muted",
    rejected:             "destructive",
    merged:               "muted",
  };
  return (
    <Badge variant={variant[status] ?? "muted"}>
      {status.replace(/_/g, " ")}
    </Badge>
  );
}

function SeverityBadge({ severity }: { severity: string }) {
  if (severity === "P0") return <Badge variant="destructive">{severity}</Badge>;
  if (severity === "P1" || severity === "P2") return <Badge variant="warning">{severity}</Badge>;
  return <Badge variant="muted">{severity}</Badge>;
}

function ClassPill({ cls }: { cls: ResolutionClass | null }) {
  if (!cls) return <span className="text-muted-foreground/40">—</span>;
  if (cls === "A") return <Badge variant="success">Class A · auto</Badge>;
  if (cls === "B") return <Badge variant="primary">Class B · ops</Badge>;
  return <Badge variant="destructive">Class C · HITL</Badge>;
}

function AgentStatusBadge({ status }: { status: AgentRun["status"] }) {
  const variant: Record<AgentRun["status"], "muted" | "primary" | "success" | "destructive" | "warning"> = {
    pending:   "muted",
    running:   "primary",
    succeeded: "success",
    failed:    "destructive",
    timeout:   "warning",
  };
  return <Badge variant={variant[status]}>{status}</Badge>;
}

function AutoSendBadge({ autoSend, sent }: { autoSend: boolean; sent: boolean }) {
  if (sent) return <Badge variant="success">sent</Badge>;
  if (autoSend) return <Badge variant="primary">ready · auto-send</Badge>;
  return <Badge variant="warning">ready · awaiting HITL</Badge>;
}

// The supervisor/critic verdict on the draft. Hidden when the critic didn't
// run (skipped — e.g. no real LLM configured).
function SupervisorBadge({ review }: { review: DraftReply["review"] }) {
  if (!review || review.verdict === "skipped") return null;
  if (review.verdict === "pass")
    return <Badge variant="success">Supervisor check: passed</Badge>;
  const title = review.issues && review.issues.length ? review.issues.join("; ") : undefined;
  return (
    <span title={title}>
      <Badge variant={review.verdict === "escalate" ? "destructive" : "warning"}>
        Supervisor check: {review.verdict === "escalate" ? "escalate" : "needs revision"}
      </Badge>
    </span>
  );
}
