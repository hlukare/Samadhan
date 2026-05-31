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
import { useEffect, useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { toast } from "sonner";

import { JSONViewer } from "@/components/json-viewer/JSONViewer";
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

import { AnnexureButton } from "./AnnexureButton";
import { SendDraftButton } from "./SendDraftButton";
import { TicketWorkspace } from "./TicketWorkspace";
import {
  generateAnnexureAction,
  reassignTicketWithToast,
  submitToRBICMSFormAction,
} from "./actions";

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
  return (
    <div className="grid grid-cols-12 gap-4">
      <div className="col-span-12 space-y-4 lg:col-span-9">
        <TicketHeader ticket={ticket} />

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
            <ConversationTab touches={ticket.channel_touches} />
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
          <FactsCard ticket={ticket} agents={agents} />
          <ActionsCard ticket={ticket} isCompliance={isCompliance} />
        </div>
      </aside>
    </div>
  );
}

// ===== Header ============================================================

function TicketHeader({ ticket }: { ticket: TicketDetail }) {
  return (
    <header className="space-y-2">
      <Link
        href="/tickets"
        className="inline-flex items-center text-xs text-primary hover:underline"
      >
        ← Back to queue
      </Link>
      <div className="flex flex-wrap items-baseline gap-3">
        <h1 className="font-mono text-xl font-semibold tracking-tight text-foreground">
          {ticket.ticket_no}
        </h1>
        <StatusBadge status={ticket.status} />
        <ClassPill cls={ticket.resolution_class} />
        {ticket.severity ? <SeverityBadge severity={ticket.severity} /> : null}
        {ticket.rbi_reportable ? (
          <Badge variant="warning">RBI reportable</Badge>
        ) : null}
      </div>
      <p className="text-xs text-muted-foreground">
        {ticket.category_label ?? ticket.category ?? "Uncategorised"} ·
        opened {new Date(ticket.opened_at).toLocaleString()}
      </p>
    </header>
  );
}

// ===== Overview tab ======================================================

function OverviewTab({ ticket }: { ticket: TicketDetail }) {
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
          <Field label="Sentiment" capitalize>{ticket.sentiment ?? "—"}</Field>
          <Field label="Product">{ticket.product ?? "—"}</Field>
          <Field label="Detected language">
            {ticket.detected_language ?? ticket.primary_language ?? "—"}
          </Field>
          <Field label="Confidence">
            {ticket.confidence != null ? ticket.confidence.toFixed(2) : "—"}
          </Field>
        </Grid>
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
            <Field label="Scope" capitalize>{ticket.queue_scope ?? "—"}</Field>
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

      {ticket.classification ? (
        <SectionCard title="Full classification">
          <JSONViewer value={ticket.classification} />
        </SectionCard>
      ) : null}

      {ticket.model_name ? (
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

function ConversationTab({ touches }: { touches: ChannelTouch[] }) {
  if (touches.length === 0) {
    return (
      <Card>
        <CardContent className="px-6 py-10 text-center text-sm text-muted-foreground">
          No messages on file. The Conversation tab will populate once the
          ticket has channel touches (WhatsApp, email, RBI CMS, etc.).
        </CardContent>
      </Card>
    );
  }
  return (
    <ol className="space-y-3">
      {touches.map((t) => (
        <ConversationItem key={t.id} touch={t} />
      ))}
    </ol>
  );
}

function ConversationItem({ touch }: { touch: ChannelTouch }) {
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
          <Badge variant={inbound ? "muted" : "primary"}>{touch.channel}</Badge>
          <span>{inbound ? "Customer" : "Bank"}</span>
          {touch.source_ticket_no ? (
            <span className="rounded bg-surface-muted px-1.5 py-0.5 font-mono normal-case text-muted-foreground/80">
              via {touch.source_ticket_no}
            </span>
          ) : null}
          {touch.language ? (
            <span className="font-mono normal-case text-muted-foreground/80">
              {touch.language}
            </span>
          ) : null}
          {touch.delivery_status ? (
            <span className="normal-case text-muted-foreground/80">
              · {touch.delivery_status}
            </span>
          ) : null}
          <span className="ml-auto normal-case">
            {new Date(touch.received_at).toLocaleString()}
          </span>
        </header>
        <p className="mt-2 whitespace-pre-wrap text-sm text-foreground">
          {touch.raw_content}
        </p>
        {touch.external_message_id ? (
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
        <SectionCard title="Agent loop · LangGraph">
          <AgentRunPanel run={ticket.latest_agent_run} />
        </SectionCard>
      ) : (
        <Card>
          <CardContent className="px-6 py-8 text-center text-sm text-muted-foreground">
            No agent run yet. Class B / C tickets trigger the LangGraph loop
            after triage.
          </CardContent>
        </Card>
      )}

      {ticket.latest_draft ? (
        <SectionCard title="Reply draft">
          <DraftPanel
            draft={ticket.latest_draft}
            ticketId={ticket.id}
            canSend={canSend}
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
  const findings = (run.findings ?? null) as
    | {
        summary?: string;
        next_steps?: string[];
        promised_actions?: Array<{ kind?: string; deadline_days?: number }>;
      }
    | null;
  return (
    <div className="space-y-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <AgentStatusBadge status={run.status} />
        <span className="font-mono text-xs text-muted-foreground">
          {run.tool_calls} tool call{run.tool_calls === 1 ? "" : "s"}
        </span>
        {run.confidence !== null ? (
          <Badge variant="primary">confidence {run.confidence.toFixed(2)}</Badge>
        ) : null}
        <span className="text-xs text-muted-foreground">
          {new Date(run.started_at).toLocaleString()}
          {run.completed_at
            ? ` · finished ${new Date(run.completed_at).toLocaleString()}`
            : ""}
        </span>
      </div>

      {run.error ? (
        <Callout tone="destructive" label="Error">{run.error}</Callout>
      ) : null}

      {findings?.summary ? (
        <Callout label="Summary">{findings.summary}</Callout>
      ) : null}
      {Array.isArray(findings?.next_steps) && findings.next_steps.length > 0 ? (
        <Callout label="Next steps">
          <ul className="ml-4 list-disc space-y-0.5">
            {findings.next_steps.map((step, idx) => (
              <li key={idx}>{step}</li>
            ))}
          </ul>
        </Callout>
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

      {run.trace && run.trace.length > 0 ? (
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
}: {
  draft: DraftReply;
  ticketId: string;
  canSend: boolean;
}) {
  return (
    <div className="space-y-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <AutoSendBadge autoSend={draft.auto_send} sent={draft.sent} />
        <Badge variant="muted">{draft.language}</Badge>
        <Badge variant="muted">{draft.channel.replace("_", " ")}</Badge>
        <Badge variant="primary">confidence {draft.confidence.toFixed(2)}</Badge>
        <span className="text-xs text-muted-foreground">
          {new Date(draft.created_at).toLocaleString()}
        </span>
      </div>

      {canSend ? (
        <SendDraftButton ticketId={ticketId} alreadySent={draft.sent} />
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
                  {c.relevance != null ? (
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
  const [showState, setShowState] = useState(false);
  const hasState = event.before_state || event.after_state;
  return (
    <li className="rounded-md border border-border bg-card p-3">
      <div className="flex items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-mono text-2xs text-muted-foreground/70">
            #{index + 1}
          </span>
          <Badge variant="muted">{event.actor_type}</Badge>
          <span className="font-mono text-xs text-foreground">
            {event.action}
          </span>
          <Badge variant="outline">{event.scope}</Badge>
        </div>
        <span className="text-2xs text-muted-foreground">
          {new Date(event.at).toLocaleString()}
        </span>
      </div>
      {event.reason ? (
        <p className="mt-1.5 text-xs text-muted-foreground">{event.reason}</p>
      ) : null}
      <div className="mt-2 flex items-center gap-3 font-mono text-2xs text-muted-foreground/80">
        <span title={event.prev_hash}>
          prev <span className="text-muted-foreground">{event.prev_hash.slice(0, 12)}…</span>
        </span>
        <ChevronRight className="h-3 w-3" />
        <span title={event.this_hash}>
          this <span className="text-foreground">{event.this_hash.slice(0, 12)}…</span>
        </span>
      </div>
      {hasState ? (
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
  if (report) {
    const short = report.file_hash.slice(0, 12);
    return (
      <div className="space-y-3 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant="success">generated</Badge>
          <span className="font-mono text-xs text-muted-foreground">
            {short}…
          </span>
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

function FactsCard({ ticket, agents }: { ticket: TicketDetail; agents: Agent[] | null }) {
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">Details</CardTitle>
      </CardHeader>
      <CardContent className="space-y-2 pt-0 text-xs">
        <FactRow label="Customer" value={ticket.customer_phone ?? "—"} mono />
        <FactRow label="Tier" value={ticket.customer_tier ?? "STANDARD"} />
        <FactRow
          label="Assurance"
          value={ticket.assurance_tier}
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
          <span className="font-mono text-xs text-foreground">{action.kind}</span>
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
      {action.result_payload ? (
        <div className="mt-2 rounded bg-surface-muted/80 p-2">
          <JSONViewer value={action.result_payload} />
        </div>
      ) : null}
    </li>
  );
}

function IncidentBanner({ incident }: { incident: Incident }) {
  return (
    <Card className="border-warning/40 bg-warning-soft">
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
        </div>
        {incident.root_cause_hypothesis ? (
          <p className="text-xs text-foreground/80">
            <span className="font-medium">Root cause hypothesis:</span>{" "}
            {incident.root_cause_hypothesis}
          </p>
        ) : null}
      </CardContent>
    </Card>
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
