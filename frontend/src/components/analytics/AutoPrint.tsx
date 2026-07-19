"use client";

// Opens the browser print dialog once the report has rendered, and offers a
// manual re-print / close. The page it sits on is print-optimized (the app
// chrome is print:hidden), so "Save as PDF" yields a clean MIS report.

import { Printer } from "lucide-react";
import { useEffect } from "react";

export function AutoPrint() {
  useEffect(() => {
    // let fonts/layout settle before invoking print
    const t = setTimeout(() => window.print(), 400);
    return () => clearTimeout(t);
  }, []);

  return (
    <div className="mb-4 flex gap-2 print:hidden">
      <button
        onClick={() => window.print()}
        className="inline-flex items-center gap-1.5 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground hover:opacity-90"
      >
        <Printer className="h-3.5 w-3.5" /> Print / Save as PDF
      </button>
      <button
        onClick={() => window.close()}
        className="rounded-md border border-border px-3 py-1.5 text-xs text-muted-foreground hover:bg-surface-muted"
      >
        Close
      </button>
    </div>
  );
}
