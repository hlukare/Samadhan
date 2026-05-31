import Link from "next/link";

import { Card, CardContent } from "@/components/ui/card";

export default function TicketNotFound() {
  return (
    <Card>
      <CardContent className="space-y-3 p-8 text-sm">
        <p className="font-medium text-foreground">Ticket not found.</p>
        <p className="text-muted-foreground">
          It may have been deleted, redacted under DPDP erasure, or you may not
          have access. The ticket ID in the URL might also be wrong.
        </p>
        <Link
          href="/tickets"
          className="inline-flex items-center text-xs text-primary hover:underline"
        >
          ← Back to queue
        </Link>
      </CardContent>
    </Card>
  );
}
