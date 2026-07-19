// Same-origin proxy for the customer typeahead. The browser can't reach the
// gateway directly and must not hold the Dex JWT; this runs server-side with
// the session token and returns the matches.

import { searchCustomers } from "@/lib/api";

import type { NextRequest } from "next/server";

export async function GET(req: NextRequest) {
  const q = req.nextUrl.searchParams.get("q") ?? "";
  try {
    return Response.json(await searchCustomers(q));
  } catch (e) {
    return new Response(`search failed: ${(e as Error).message}`, { status: 502 });
  }
}
