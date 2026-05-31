// Class-name composer used by every component built on the shadcn pattern.
// `clsx` resolves the conditional/array/object inputs we pass to className
// props; `twMerge` then drops conflicting Tailwind utilities (e.g. `p-2 p-4`
// becomes `p-4`) so callers can override variants without specificity wars.

import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";

export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}
