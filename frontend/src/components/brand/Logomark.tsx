// SAMADHAN logomark — a stylised "S" formed from two flowing arcs that
// evoke a resolved complaint thread. Stroke uses the brand HSL token so
// it adapts to light/dark without per-mode SVGs.

import { cn } from "@/lib/utils";

type LogomarkProps = {
  className?: string;
  /**
   * Use `brand` for the red mark (login, marketing), `current` for header /
   * sidebar usage where it should inherit the surrounding text color.
   */
  tone?: "brand" | "current";
};

export function Logomark({ className, tone = "brand" }: LogomarkProps) {
  const stroke =
    tone === "brand" ? "hsl(var(--brand))" : "currentColor";
  return (
    <svg
      viewBox="0 0 32 32"
      aria-hidden="true"
      className={cn("h-7 w-7", className)}
    >
      <path
        d="M24 9.5C22 6.5 18.5 5 14.5 6.5 10 8 8 12 9.5 15.5c1.2 2.8 4.5 3.5 7.5 4.5 3 1 6 2 6.5 5 .4 2.5-1.7 4.7-5 5-3 .3-6-1-7.5-3.5"
        fill="none"
        stroke={stroke}
        strokeWidth="2.4"
        strokeLinecap="round"
      />
      <circle cx="25.5" cy="7.5" r="1.6" fill={stroke} />
    </svg>
  );
}

export function Wordmark({ className }: { className?: string }) {
  return (
    <span
      className={cn(
        "select-none font-semibold tracking-tight text-foreground",
        className,
      )}
    >
      <span className="text-brand">SAMA</span>DHAN
    </span>
  );
}
