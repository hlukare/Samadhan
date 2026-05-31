// Server-side proxy for Annexure-A PDF downloads.
//
// The dashboard cannot fetch ai-service directly from the browser:
//   - in Docker, `ai-service:8000` is not resolvable from the host;
//   - we also don't want the user's Dex JWT leaking out of the dashboard's
//     server-side session into a client-side fetch.
//
// This route handler runs server-side, pulls the bytes from ai-service
// with the session's id token, and streams them back to the browser.

import { downloadAnnexure } from "@/lib/api";

import type { NextRequest } from "next/server";

type RouteContext = {
  params: Promise<{ id: string }>;
};

export async function GET(_req: NextRequest, context: RouteContext) {
  const { id } = await context.params;
  try {
    const { bytes, contentType, filename } = await downloadAnnexure(id);
    return new Response(bytes, {
      status: 200,
      headers: {
        "content-type": contentType,
        "content-disposition": `attachment; filename="${filename}"`,
      },
    });
  } catch (e) {
    const message = (e as Error).message;
    return new Response(`download failed: ${message}`, { status: 502 });
  }
}
