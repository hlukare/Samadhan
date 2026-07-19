"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Loader2 } from "lucide-react";
import { toast } from "sonner";

import { decideIOReviewAction } from "./actions";

type Decision = "upheld" | "reversed" | "partially_reversed";

// The maker-side IO decision recorder. Opens inline on the review row so a
// compliance officer can record the Internal Ombudsman's finding + rationale
// and stamp the customer-notification per the IO Directions.
export function IODecisionControl({ reviewID }: { reviewID: string }) {
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const [decision, setDecision] = useState<Decision>("upheld");
  const [rationale, setRationale] = useState("");
  const [notify, setNotify] = useState(true);
  const [pending, start] = useTransition();

  if (!open) {
    return (
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="rounded-md border border-input bg-background px-2.5 py-1 text-xs font-medium hover:bg-surface-muted"
      >
        Record decision
      </button>
    );
  }

  return (
    <div className="flex w-56 flex-col gap-1.5">
      <select
        value={decision}
        onChange={(e) => setDecision(e.target.value as Decision)}
        className="rounded-md border border-input bg-background px-2 py-1 text-xs"
      >
        <option value="upheld">Upheld (bank stance stands)</option>
        <option value="reversed">Reversed</option>
        <option value="partially_reversed">Partially reversed</option>
      </select>
      <input
        value={rationale}
        onChange={(e) => setRationale(e.target.value)}
        placeholder="Rationale (recorded on the review)"
        className="rounded-md border border-input bg-background px-2 py-1 text-xs"
      />
      <label className="inline-flex items-center gap-1.5 text-2xs text-muted-foreground">
        <input
          type="checkbox"
          checked={notify}
          onChange={(e) => setNotify(e.target.checked)}
          className="h-3 w-3"
        />
        Mark customer notified
      </label>
      <div className="flex gap-1.5">
        <button
          type="button"
          disabled={pending}
          onClick={() =>
            start(async () => {
              const res = await decideIOReviewAction(reviewID, decision, rationale, notify);
              if (res.ok) {
                toast.success(res.message);
                setOpen(false);
                router.refresh();
              } else {
                toast.error(res.message);
              }
            })
          }
          className="inline-flex items-center gap-1.5 rounded-md bg-primary px-2.5 py-1 text-xs font-medium text-primary-foreground hover:opacity-90 disabled:opacity-60"
        >
          {pending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
          Save
        </button>
        <button
          type="button"
          onClick={() => setOpen(false)}
          className="rounded-md border border-input px-2 py-1 text-xs hover:bg-surface-muted"
        >
          Cancel
        </button>
      </div>
    </div>
  );
}
