"use client";

import { useEffect } from "react";
import { AlertTriangle, RotateCw } from "lucide-react";

import { Card, CardContent } from "@/components/ui/card";

export default function AppGroupError({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  useEffect(() => {
    // eslint-disable-next-line no-console
    console.error("app group error boundary", error);
  }, [error]);

  return (
    <Card className="border-destructive/40">
      <CardContent className="space-y-3 p-6 text-sm">
        <div className="flex items-center gap-2 text-destructive">
          <AlertTriangle className="h-4 w-4" />
          <span className="font-medium">Something broke on this page.</span>
        </div>
        <p className="text-xs text-muted-foreground">
          The error has been logged. You can try again or jump elsewhere via the
          command palette (<kbd className="rounded border border-border bg-surface-muted px-1 py-0.5 font-mono text-2xs">⌘K</kbd>).
        </p>
        {error.message ? (
          <pre className="overflow-auto rounded bg-surface-muted/80 p-2 font-mono text-2xs text-muted-foreground">
            {error.message}
            {error.digest ? `\n\ndigest: ${error.digest}` : ""}
          </pre>
        ) : null}
        <button
          type="button"
          onClick={reset}
          className="inline-flex items-center gap-1.5 rounded-md border border-input bg-background px-3 py-1.5 text-xs font-medium text-foreground hover:bg-surface-muted"
        >
          <RotateCw className="h-3.5 w-3.5" />
          Try again
        </button>
      </CardContent>
    </Card>
  );
}
