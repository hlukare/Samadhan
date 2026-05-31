import { redirect } from "next/navigation";

import { fetchMe } from "@/lib/api";

import { MockChannelsTabs } from "./MockChannelsTabs";

export const dynamic = "force-dynamic";

// /mock — fake customer-channel UIs that drive the live ingestion adapters.
// Lets us demo the unified-ticket story (WhatsApp + email + RBI CMS + Twitter
// DM funnel into one canonical ticket) without depending on a real WhatsApp
// Business account, an inbound SMTP gateway, or Twitter's paid Activity API.
// Same gate as /walk-in: any staff role can use this; customers get bounced
// to the dashboard.
export default async function MockChannelsPage() {
  let canUse = false;
  try {
    const me = await fetchMe();
    canUse = me.roles.some((r) =>
      ["agent", "supervisor", "compliance", "admin"].includes(r),
    );
  } catch {
    canUse = false;
  }
  if (!canUse) {
    redirect("/dashboard");
  }

  return (
    <div className="mx-auto max-w-4xl space-y-4">
      <header className="space-y-1">
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          Mock customer channels
        </h1>
        <p className="text-xs text-muted-foreground">
          Fire a complaint into the live pipeline as if a real customer had
          messaged us. Each tab posts the canonical payload Meta / Gmail /
          RBI CMS / Twitter would deliver — same code path, no external
          accounts needed. Tickets show up on{" "}
          <code className="rounded bg-surface-muted px-1 py-0.5 text-2xs">
            /tickets
          </code>{" "}
          within ~10 s.
        </p>
      </header>

      <MockChannelsTabs />
    </div>
  );
}
