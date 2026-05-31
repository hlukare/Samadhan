# Frontend Patterns (Next.js 14, App Router)

> Load this when writing or reviewing frontend code. Pairs with `docs/CONVENTIONS.md` (repo-wide rules) — read that first if you haven't.

---

## 1. Layout

```
frontend/
├── src/
│   ├── app/                 # App Router pages
│   │   ├── layout.tsx
│   │   ├── (auth)/login/page.tsx
│   │   └── (dashboard)/
│   │       ├── layout.tsx
│   │       ├── tickets/[id]/page.tsx
│   │       └── queue/page.tsx
│   ├── components/          # PascalCase, one component per file
│   ├── contracts/           # generated; api.d.ts
│   ├── lib/                 # api client, auth helpers
│   └── hooks/               # custom React hooks
```

---

## 2. Data Fetching

- **TanStack Query** for client state. **No** raw `fetch` in components.
- **Server Components** for initial load; client components only where interactivity needed.
- API client typed from generated `contracts/api.d.ts` — never hand-write request/response shapes.

---

## 3. Auth

- **NextAuth.js** with OIDC provider (Dex).
- Cookie strategy: `HttpOnly`, `Secure`, `SameSite=Strict`.
- Access tokens in `httpOnly` cookie; **never** in `localStorage`.

---

## 4. Realtime

- WebSocket connection initiated in a top-level client component (e.g. `<DashboardShell>`).
- Single connection per session; subscriptions multiplexed.
- Reconnect with exponential backoff; show stale-state indicator while disconnected.

---

## 5. Component Discipline

- One component per file. File name matches component name (`TicketDetail.tsx` exports `TicketDetail`).
- Server Components by default; opt into client with `"use client"` only when needed (state, effects, browser APIs).
- Forms: react-hook-form + zod. **No** uncontrolled inputs in production code.
- Styling: Tailwind utility classes + shadcn/ui primitives. **No** inline styles, **no** css-in-js.
