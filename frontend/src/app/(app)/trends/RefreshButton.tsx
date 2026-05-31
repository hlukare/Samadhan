"use client";

import { useTransition } from "react";
import { useRouter } from "next/navigation";
import { Loader2, RefreshCw } from "lucide-react";
import { toast } from "sonner";

import { refreshRootCauseAction } from "./actions";

// Compliance/admin-only: recompute clusters and (re)generate their Gen-AI
// narratives via ai-service, then refresh the view. The narratives are cached
// server-side so the page itself never waits on the LLM.
export function RefreshButton({ days }: { days: number }) {
  const router = useRouter();
  const [pending, start] = useTransition();
  return (
    <button
      type="button"
      disabled={pending}
      onClick={() =>
        start(async () => {
          const res = await refreshRootCauseAction(days);
          if (res.ok) {
            toast.success(res.message);
            router.refresh();
          } else {
            toast.error(res.message);
          }
        })
      }
      className="inline-flex items-center gap-1.5 rounded-md border border-input bg-background px-2.5 py-1 text-xs font-medium hover:bg-surface-muted disabled:opacity-60"
      title="Recompute clusters and regenerate their Gen-AI narratives"
    >
      {pending ? (
        <Loader2 className="h-3.5 w-3.5 animate-spin" />
      ) : (
        <RefreshCw className="h-3.5 w-3.5" />
      )}
      Regenerate narratives
    </button>
  );
}
