"use client";

import { useState, useTransition } from "react";
import { Loader2, Send } from "lucide-react";
import { toast } from "sonner";

import { cn } from "@/lib/utils";

import { sendDraftWithToast } from "./actions";

// M18 HITL "Send draft" button. Renders inside the Reply-draft panel; only
// shown when the caller holds a staff role (agent / supervisor / compliance).
// Hidden when the draft is already sent.
//
// markFinal flips the ticket to `resolved` server-side. Off by default — an
// agent typing a brief "we're investigating" probably isn't closing the loop
// yet; explicit opt-in mirrors how the bank's CRM treats outbound replies.
export function SendDraftButton({
  ticketId,
  alreadySent,
  fourEyesPending = false,
  className,
}: {
  ticketId: string;
  alreadySent: boolean;
  fourEyesPending?: boolean;
  className?: string;
}) {
  const [markFinal, setMarkFinal] = useState(false);
  const [pending, startTransition] = useTransition();

  if (alreadySent) {
    return (
      <div className={cn("text-2xs text-muted-foreground", className)}>
        Reply already sent · view in Conversation tab.
      </div>
    );
  }

  return (
    <div className={cn("flex flex-wrap items-center gap-3", className)}>
      <button
        type="button"
        disabled={pending}
        onClick={() =>
          startTransition(async () => {
            const res = await sendDraftWithToast(ticketId, markFinal && !fourEyesPending);
            if (res.ok) {
              toast.success(res.message);
            } else {
              toast.error(res.message);
            }
          })
        }
        className="inline-flex items-center gap-2 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground transition-colors hover:opacity-90 disabled:opacity-60"
      >
        {pending ? (
          <>
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            Sending…
          </>
        ) : (
          <>
            <Send className="h-3.5 w-3.5" />
            Send reply
          </>
        )}
      </button>
      <label
        className={cn(
          "inline-flex items-center gap-1.5 text-2xs text-muted-foreground",
          fourEyesPending && "opacity-50",
        )}
      >
        <input
          type="checkbox"
          checked={markFinal && !fourEyesPending}
          onChange={(e) => setMarkFinal(e.target.checked)}
          disabled={pending || fourEyesPending}
          className="h-3 w-3 rounded border-input"
        />
        {fourEyesPending
          ? "Mark final blocked — 4-eyes co-sign pending"
          : "Mark final (resolves ticket)"}
      </label>
    </div>
  );
}
