// Server-side proxy for analytics CSV export.
//
// The browser cannot reach the gateway directly (docker-internal host) and we
// must not leak the Dex JWT into a client-side fetch. This route handler runs
// server-side, forwards the current filter query string to the gateway with the
// session token, and streams the CSV back as a same-origin download.

import { downloadAnalyticsCSV } from "@/lib/api";

import type { NextRequest } from "next/server";

export async function GET(req: NextRequest) {
  const query = req.nextUrl.searchParams.toString();
  try {
    const { bytes, filename } = await downloadAnalyticsCSV(query);
    return new Response(bytes, {
      status: 200,
      headers: {
        "content-type": "text/csv; charset=utf-8",
        "content-disposition": `attachment; filename="${filename}"`,
      },
    });
  } catch (e) {
    return new Response(`export failed: ${(e as Error).message}`, { status: 502 });
  }
}
