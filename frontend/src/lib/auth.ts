// NextAuth options. Single source of truth for auth config.
//
// Dex (dev) → swap to UBI AD / Entra ID by changing only the provider
// `issuer` / `clientId` / `clientSecret` env vars. NextAuth handles the
// OIDC dance the same way for both.

import type { NextAuthOptions } from "next-auth";
import { headers } from "next/headers";

// Env vars are read at request time by NextAuth, not at module load — this
// keeps `next build` working without runtime secrets. The provider will fail
// loud at runtime if DEX_ISSUER_URL is unset.

// recordSessionEvent tells the gateway about a login/logout so it can write an
// auth_events row + stamp users.last_login_at. Best-effort and time-boxed: auth
// must never hang or fail because this logging call did.
async function recordSessionEvent(
  path: string,
  idToken: string,
  fwd?: { ip?: string; ua?: string },
): Promise<void> {
  const base = process.env.API_BASE_URL ?? "http://gateway:8080";
  try {
    await fetch(`${base}${path}`, {
      method: "POST",
      headers: {
        Authorization: `Bearer ${idToken}`,
        ...(fwd?.ip ? { "X-Forwarded-For": fwd.ip } : {}),
        ...(fwd?.ua ? { "X-Original-User-Agent": fwd.ua } : {}),
      },
      signal: AbortSignal.timeout(2000),
    });
  } catch {
    /* auth logging is best-effort — swallow */
  }
}

export const authOptions: NextAuthOptions = {
  providers: [
    {
      id: "dex",
      name: "Dex",
      type: "oauth",
      wellKnown: `${process.env.DEX_ISSUER_URL ?? ""}/.well-known/openid-configuration`,
      authorization: { params: { scope: "openid email profile" } },
      idToken: true,
      checks: ["pkce", "state"],
      clientId: process.env.DEX_CLIENT_ID ?? "samadhan-dashboard",
      clientSecret:
        process.env.DEX_CLIENT_SECRET ?? "samadhan-dashboard-secret-change-in-prod",
      profile(profile) {
        return {
          id: profile.sub as string,
          name: (profile.preferred_username as string) ?? (profile.email as string),
          email: profile.email as string,
        };
      },
    },
  ],
  session: { strategy: "jwt", maxAge: 8 * 60 * 60 },
  callbacks: {
    async jwt({ token, account }) {
      // Persist the ID token so we can forward it to the Go gateway as a Bearer.
      // `account` is set only on the initial sign-in — that's the login moment.
      if (account?.id_token) {
        token.idToken = account.id_token;
        let ip: string | undefined;
        let ua: string | undefined;
        try {
          const h = headers(); // the browser's OAuth-callback request
          ip = h.get("x-forwarded-for") ?? undefined;
          ua = h.get("user-agent") ?? undefined;
        } catch {
          /* headers() unavailable outside request scope — fall back to peer */
        }
        await recordSessionEvent("/v1/auth/login", account.id_token, { ip, ua });
      }
      return token;
    },
    async session({ session, token }) {
      return {
        ...session,
        idToken: token.idToken as string | undefined,
      };
    },
  },
  events: {
    async signOut({ token }) {
      const idToken = token?.idToken as string | undefined;
      if (idToken) await recordSessionEvent("/v1/auth/logout", idToken);
    },
  },
  pages: { signIn: "/login" },
};
