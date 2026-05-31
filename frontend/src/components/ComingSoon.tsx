// Placeholder used by sidebar destinations that ship in later milestones.
// Keeps the navigation consistent so judges don't hit 404s while we
// flesh out each surface.

export function ComingSoon({
  title,
  milestone,
  description,
}: {
  title: string;
  milestone: string;
  description: string;
}) {
  return (
    <div className="space-y-3">
      <header>
        <h1 className="text-xl font-semibold tracking-tight text-foreground">
          {title}
        </h1>
        <p className="text-sm text-muted-foreground">{description}</p>
      </header>
      <div className="rounded-lg border border-dashed border-border bg-card p-10 text-center shadow-xs">
        <p className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
          Coming in {milestone}
        </p>
        <p className="mt-2 text-sm text-foreground">
          This surface is part of the M13–M17 frontend rebuild track.
        </p>
      </div>
    </div>
  );
}
