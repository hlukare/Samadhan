import { Skeleton } from "@/components/ui/skeleton";

export default function IncidentDetailLoading() {
  return (
    <div className="grid grid-cols-12 gap-4">
      <div className="col-span-12 space-y-4 lg:col-span-9">
        <header className="space-y-2">
          <Skeleton className="h-3 w-32" />
          <div className="flex items-baseline gap-3">
            <Skeleton className="h-6 w-48" />
            <Skeleton className="h-5 w-12" />
            <Skeleton className="h-5 w-20" />
          </div>
          <Skeleton className="h-3 w-72" />
        </header>
        <div className="rounded-lg border border-border bg-card p-6 shadow-xs">
          <Skeleton className="h-4 w-32" />
          <div className="mt-4 space-y-2">
            {Array.from({ length: 5 }).map((_, i) => (
              <Skeleton key={i} className="h-10 w-full" />
            ))}
          </div>
        </div>
      </div>
      <aside className="col-span-12 space-y-3 lg:col-span-3">
        {Array.from({ length: 2 }).map((_, i) => (
          <div
            key={i}
            className="rounded-lg border border-border bg-card p-5 shadow-xs"
          >
            <Skeleton className="h-4 w-20" />
            <div className="mt-3 space-y-2">
              {Array.from({ length: 5 }).map((__, j) => (
                <Skeleton key={j} className="h-3 w-full" />
              ))}
            </div>
          </div>
        ))}
      </aside>
    </div>
  );
}
