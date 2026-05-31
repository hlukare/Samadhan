import { Skeleton } from "@/components/ui/skeleton";

export default function IOReviewsLoading() {
  return (
    <div className="space-y-4">
      <div className="flex items-baseline justify-between">
        <div>
          <Skeleton className="h-6 w-56" />
          <Skeleton className="mt-2 h-4 w-96" />
        </div>
        <Skeleton className="h-8 w-72" />
      </div>
      <div className="overflow-hidden rounded-lg border border-border bg-card shadow-xs">
        <Skeleton className="h-10 w-full rounded-none" />
        <div className="divide-y divide-border">
          {Array.from({ length: 6 }).map((_, i) => (
            <Skeleton key={i} className="h-12 w-full rounded-none" />
          ))}
        </div>
      </div>
    </div>
  );
}
