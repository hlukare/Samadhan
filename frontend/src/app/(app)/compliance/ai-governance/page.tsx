import { redirect } from "next/navigation";

import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { fetchAIGovernance, fetchMe, type AIGovernance } from "@/lib/api";
import { humanize } from "@/lib/vocab";

export const dynamic = "force-dynamic";

export default async function AIGovernancePage() {
  let allowed = false;
  try {
    const me = await fetchMe();
    allowed = me.roles.includes("compliance");
  } catch {
    allowed = false;
  }
  if (!allowed) redirect("/dashboard");

  let data: AIGovernance | null = null;
  let error: string | null = null;
  try {
    data = await fetchAIGovernance();
  } catch (e) {
    error = (e as Error).message;
  }

  return (
    <div className="space-y-4">
      <header>
        <h1 className="text-xl font-semibold tracking-tight text-foreground">AI governance</h1>
        <p className="text-sm text-muted-foreground">
          RBI FREE-AI framework (Aug 2025): a centralized inventory of every AI
          model in production use (Recommendation 23), plus evidence of the
          learning loop — how often agents correct AI drafts before they are sent.
        </p>
      </header>

      {error ? (
        <Card>
          <CardContent className="p-6 text-sm">
            <p className="font-medium text-destructive">Failed to load AI governance.</p>
            <p className="mt-1 font-mono text-xs text-muted-foreground">{error}</p>
          </CardContent>
        </Card>
      ) : (
        <>
          <ModelInventory models={data?.models ?? []} />
          <LearningLoop learning={data?.learning} />
        </>
      )}
    </div>
  );
}

function ModelInventory({ models }: { models: AIGovernance["models"] }) {
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">Model inventory</CardTitle>
        <p className="mt-0.5 text-2xs text-muted-foreground">
          Every model fingerprint that has processed a complaint, by pipeline stage.
        </p>
      </CardHeader>
      <CardContent className="pt-0">
        {models.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            No model usage recorded yet. Process a complaint with a real LLM
            provider configured to populate the inventory.
          </p>
        ) : (
          <div className="overflow-x-auto">
            <table className="min-w-full divide-y divide-border text-sm">
              <thead className="text-left text-2xs font-medium uppercase tracking-wider text-muted-foreground">
                <tr>
                  <th className="py-2 pr-4">Stage</th>
                  <th className="py-2 pr-4">Model</th>
                  <th className="py-2 pr-4">Version</th>
                  <th className="py-2 pr-4">Prompt</th>
                  <th className="py-2 pr-4">Provider</th>
                  <th className="py-2 pr-4">Uses</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {models.map((m, i) => (
                  <tr key={i}>
                    <td className="py-2 pr-4">
                      <Badge variant="muted">{m.component}</Badge>
                    </td>
                    <td className="py-2 pr-4 font-mono text-xs">{m.model_name}</td>
                    <td className="py-2 pr-4 text-xs text-muted-foreground">{m.model_version || "—"}</td>
                    <td className="py-2 pr-4 text-xs text-muted-foreground">{m.prompt_version || "—"}</td>
                    <td className="py-2 pr-4 text-xs text-muted-foreground">{m.provider || "—"}</td>
                    <td className="py-2 pr-4 font-mono text-xs">{m.usage_count}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

function LearningLoop({ learning }: { learning?: AIGovernance["learning"] }) {
  const total = learning?.total_drafts ?? 0;
  const edited = learning?.edited_drafts ?? 0;
  const rate = learning?.edit_rate ?? 0;
  return (
    <Card>
      <CardHeader className="pb-2">
        <CardTitle className="text-sm">Learning loop — agent corrections</CardTitle>
        <p className="mt-0.5 text-2xs text-muted-foreground">
          Agent edits to AI drafts are captured as correction signals for
          continuous improvement.
        </p>
      </CardHeader>
      <CardContent className="space-y-3 pt-0">
        <div className="flex flex-wrap gap-6 text-sm">
          <Stat label="AI drafts" value={String(total)} />
          <Stat label="Edited before send" value={String(edited)} />
          <Stat label="Edit rate" value={`${Math.round(rate * 100)}%`} />
        </div>
        {learning?.by_kind && learning.by_kind.length > 0 ? (
          <div className="flex flex-wrap gap-2">
            {learning.by_kind.map((k) => (
              <Badge key={k.edit_kind} variant="outline">
                {humanize(k.edit_kind)} · {k.count}
              </Badge>
            ))}
          </div>
        ) : (
          <p className="text-2xs text-muted-foreground">No agent edits recorded yet.</p>
        )}
      </CardContent>
    </Card>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <div className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">{label}</div>
      <div className="mt-0.5 text-lg font-semibold text-foreground">{value}</div>
    </div>
  );
}
