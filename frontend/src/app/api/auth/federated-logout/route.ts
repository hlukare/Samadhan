import { NextResponse } from "next/server";

// Must run per-request: this reads AUTH0_* at runtime. Without this, Next
// statically prerenders the GET at build time (when AUTH0_* are unset) and
// caches a 307 → /login, so the Auth0 logout is never hit and the upstream
// SSO session survives a logout (next sign-in skips straight to MFA).
export const dynamic = "force-dynamic";

// RP-initiated (federated) logout. NextAuth's signOut clears the local session
// cookie and then redirects here; we bounce to Auth0's logout endpoint so the
// upstream SSO session — the one holding the MFA'd identity — is also cleared.
// Without this, the next "Sign in with MFA" silently reuses the live Auth0
// session. When Auth0 isn't configured (pure-Dex dev) we just return to /login.
//
// returnTo must be listed in the Auth0 app's "Allowed Logout URLs".
export async function GET() {
  const issuer = process.env.AUTH0_ISSUER?.trim();
  const clientId = process.env.AUTH0_CLIENT_ID;
  const base = process.env.NEXTAUTH_URL ?? "http://localhost:3000";
  const returnTo = `${base}/login`;

  if (!issuer || !clientId) {
    return NextResponse.redirect(returnTo);
  }
  const root = issuer.replace(/\/$/, "");
  const url = `${root}/v2/logout?client_id=${encodeURIComponent(clientId)}&returnTo=${encodeURIComponent(returnTo)}`;
  return NextResponse.redirect(url);
}
