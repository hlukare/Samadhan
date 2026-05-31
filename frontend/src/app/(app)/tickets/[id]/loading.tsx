import { Skeleton } from "@/components/ui/skeleton";

export default function TicketDetailLoading() {
  return (
    <div className="grid grid-cols-12 gap-4">
      <div className="col-span-12 space-y-4 lg:col-span-9">
        <header className="space-y-2">
          <Skeleton className="h-3 w-24" />
          <div className="flex items-baseline gap-3">
            <Skeleton className="h-6 w-40" />
            <Skeleton className="h-5 w-16" />
            <Skeleton className="h-5 w-24" />
          </div>
          <Skeleton className="h-3 w-64" />
        </header>

        <div className="flex gap-1 rounded-lg border border-border bg-card p-1 shadow-xs">
          {Array.from({ length: 5 }).map((_, i) => (
            <Skeleton key={i} className="h-7 w-24" />
          ))}
        </div>

        <div className="space-y-4">
          <div className="rounded-lg border border-border bg-card p-6 shadow-xs">
            <Skeleton className="h-4 w-24" />
            <div className="mt-4 grid grid-cols-2 gap-4 md:grid-cols-3 xl:grid-cols-4">
              {Array.from({ length: 8 }).map((_, i) => (
                <div key={i} className="space-y-1">
                  <Skeleton className="h-3 w-16" />
                  <Skeleton className="h-4 w-24" />
                </div>
              ))}
            </div>
          </div>
          <div className="rounded-lg border border-border bg-card p-6 shadow-xs">
            <Skeleton className="h-4 w-32" />
            <div className="mt-4 grid grid-cols-2 gap-4 md:grid-cols-4">
              {Array.from({ length: 4 }).map((_, i) => (
                <div key={i} className="space-y-1">
                  <Skeleton className="h-3 w-16" />
                  <Skeleton className="h-4 w-24" />
                </div>
              ))}
            </div>
          </div>
        </div>
      </div>

      <aside className="col-span-12 space-y-3 lg:col-span-3">
        {Array.from({ length: 3 }).map((_, i) => (
          <div
            key={i}
            className="rounded-lg border border-border bg-card p-5 shadow-xs"
          >
            <Skeleton className="h-4 w-20" />
            <div className="mt-3 space-y-2">
              <Skeleton className="h-3 w-full" />
              <Skeleton className="h-3 w-3/4" />
              <Skeleton className="h-3 w-5/6" />
            </div>
          </div>
        ))}
      </aside>
    </div>
  );
}
