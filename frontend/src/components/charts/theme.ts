// Chart theme tokens + series types. Plain module (no "use client") so server
// pages can import the color strings to pass as props, while the client chart
// leaves in charts.tsx import the same source. Colors are `hsl(var(--token))`
// strings — the browser resolves the variable per theme, so light/dark needs
// no JS.

export const C = {
  primary: "hsl(var(--primary))",
  success: "hsl(var(--success))",
  warning: "hsl(var(--warning))",
  destructive: "hsl(var(--destructive))",
  neutral: "hsl(var(--muted-foreground) / 0.45)",
  grid: "hsl(var(--chart-grid))",
  axis: "hsl(var(--chart-axis))",
  ink: "hsl(var(--muted-foreground))",
  // Categorical ramp + a final muted tone for "Other".
  cat: [
    "hsl(var(--cat-1))",
    "hsl(var(--cat-2))",
    "hsl(var(--cat-3))",
    "hsl(var(--cat-4))",
    "hsl(var(--cat-5))",
    "hsl(var(--muted-foreground) / 0.45)",
  ],
} as const;

export type Series = {
  key: string;
  label: string;
  color: string;
  kind?: "area" | "line";
};
export type RefLine = { y: number; label?: string; color?: string };
