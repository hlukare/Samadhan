// NextAuth options. Single source of truth for auth config.
//
// Dex (dev) → swap to UBI AD / Entra ID by changing only the provider
// `issuer` / `clientId` / `clientSecret` env vars. NextAuth handles the
// OIDC dance the same way for both.

import type { NextAuthOptions } from "next-auth";

// Env vars are read at request time by NextAuth, not at module load — this
// keeps `next build` working without runtime secrets. The provider will fail
// loud at runtime if DEX_ISSUER_URL is unset.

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
      if (account?.id_token) {
        token.idToken = account.id_token;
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
  pages: { signIn: "/login" },
};
