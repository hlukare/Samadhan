"use client";

import { useTransition } from "react";
import { Loader2 } from "lucide-react";
import { toast } from "sonner";

import { cn } from "@/lib/utils";

import { generateAnnexureWithToast } from "./actions";

export function AnnexureButton({
  ticketId,
  alreadyGenerated,
  className,
}: {
  ticketId: string;
  alreadyGenerated: boolean;
  className?: string;
}) {
  const [pending, startTransition] = useTransition();
  const label = alreadyGenerated ? "Regenerate Annexure-A" : "Generate Annexure-A";
  return (
    <button
      type="button"
      disabled={pending}
      onClick={() =>
        startTransition(async () => {
          const res = await generateAnnexureWithToast(ticketId);
          if (res.ok) {
            toast.success(res.message);
          } else {
            toast.error(res.message);
          }
        })
      }
      className={cn(
        "inline-flex w-full items-center justify-center gap-2 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground transition-colors hover:opacity-90 disabled:opacity-60",
        className,
      )}
    >
      {pending ? (
        <>
          <Loader2 className="h-3.5 w-3.5 animate-spin" />
          Generating…
        </>
      ) : (
        label
      )}
    </button>
  );
}
