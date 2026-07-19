// Server-side proxy for complaint-attachment downloads.
//
// Same rationale as the Annexure-A route: the browser can't reach the gateway
// with the session's id token, so this handler runs server-side, fetches the
// bytes with the bearer, and re-streams them. The gateway enforces that the
// URI is a genuine channel_touches attachment.

import { downloadAttachment } from "@/lib/api";

import type { NextRequest } from "next/server";

export async function GET(req: NextRequest) {
  const uri = req.nextUrl.searchParams.get("uri");
  if (!uri) {
    return new Response("missing uri", { status: 400 });
  }
  try {
    const { bytes, contentType, filename } = await downloadAttachment(uri);
    return new Response(bytes, {
      status: 200,
      headers: {
        "content-type": contentType,
        "content-disposition": `inline; filename="${filename}"`,
      },
    });
  } catch (e) {
    const message = (e as Error).message;
    return new Response(`download failed: ${message}`, { status: 502 });
  }
}
