import * as React from "react";
import { cva, type VariantProps } from "class-variance-authority";

import { cn } from "@/lib/utils";

const badgeVariants = cva(
  "inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-2xs font-medium uppercase tracking-wide transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2",
  {
    variants: {
      variant: {
        default:     "border-transparent bg-secondary text-secondary-foreground",
        outline:     "border-border bg-transparent text-foreground",
        brand:       "border-transparent bg-brand-soft text-brand-soft-foreground",
        primary:     "border-transparent bg-info-soft text-primary",
        success:     "border-transparent bg-success-soft text-success",
        warning:     "border-transparent bg-warning-soft text-warning",
        destructive: "border-transparent bg-brand-soft text-destructive",
        muted:       "border-transparent bg-muted text-muted-foreground",
      },
    },
    defaultVariants: { variant: "default" },
  },
);

export interface BadgeProps
  extends React.HTMLAttributes<HTMLSpanElement>,
    VariantProps<typeof badgeVariants> {}

export function Badge({ className, variant, ...props }: BadgeProps) {
  return <span className={cn(badgeVariants({ variant }), className)} {...props} />;
}

export { badgeVariants };
