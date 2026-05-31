import Link from "next/link";

import { Card, CardContent } from "@/components/ui/card";

export default function IncidentNotFound() {
  return (
    <Card>
      <CardContent className="space-y-3 p-8 text-sm">
        <p className="font-medium text-foreground">Incident not found.</p>
        <p className="text-muted-foreground">
          The incident may have been resolved and archived, or the ID in the URL
          may be wrong.
        </p>
        <Link
          href="/incidents"
          className="inline-flex items-center text-xs text-primary hover:underline"
        >
          ← Back to incidents
        </Link>
      </CardContent>
    </Card>
  );
}
