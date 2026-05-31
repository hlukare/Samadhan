"use client";

import { signIn } from "next-auth/react";
import { ArrowRight } from "lucide-react";

import { Logomark, Wordmark } from "@/components/brand/Logomark";
import { Button } from "@/components/ui/button";
import { ThemeToggle } from "@/components/theme/ThemeToggle";

export default function LoginPage() {
  return (
    <main className="relative min-h-screen bg-background text-foreground">
      <div className="absolute right-4 top-4">
        <ThemeToggle />
      </div>

      <div className="flex min-h-screen flex-col items-center justify-center px-6">
        <div className="w-full max-w-md">
          <div className="mb-10 flex items-center justify-center gap-3">
            <Logomark className="h-10 w-10" />
            <Wordmark className="text-2xl" />
          </div>

          <div className="rounded-xl border border-border bg-card p-8 shadow-sm">
            <h1 className="text-xl font-semibold tracking-tight text-foreground">
              Sign in to SAMADHAN
            </h1>
            <p className="mt-1 text-sm text-muted-foreground">
              The Union Bank of India unified complaint operating system. Access
              is restricted to authorised bank personnel.
            </p>

            <Button
              variant="default"
              size="lg"
              className="mt-8 w-full"
              onClick={() => signIn("dex", { callbackUrl: "/dashboard" })}
            >
              Continue with Single Sign-On
              <ArrowRight className="h-4 w-4" />
            </Button>

            <p className="mt-6 text-2xs uppercase tracking-wider text-muted-foreground">
              Demo accounts
            </p>
            <div className="mt-2 grid grid-cols-2 gap-2 text-xs">
              <DemoUser role="agent" />
              <DemoUser role="supervisor" />
              <DemoUser role="compliance" />
              <DemoUser role="admin" />
            </div>
            <p className="mt-3 text-2xs text-muted-foreground/80">
              Password for all dev users:{" "}
              <code className="font-mono text-foreground">samadhan</code>
            </p>
          </div>

          <p className="mt-6 text-center text-2xs text-muted-foreground">
            Protected by Dex SSO · audit-logged · DPDP-compliant
          </p>
        </div>
      </div>
    </main>
  );
}

function DemoUser({ role }: { role: string }) {
  return (
    <div className="rounded-md border border-border bg-surface-subtle px-2.5 py-1.5">
      <div className="font-mono text-foreground">{role}</div>
    </div>
  );
}
