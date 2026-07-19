"use client";

// Searchable single-select filter pill (Popover + cmdk Command). Replaces the
// native <select> for analytics filters — the search box appears automatically
// once a dimension has more than a handful of options (agents, branches,
// categories), so long lists stay usable.

import { Check, ChevronDown } from "lucide-react";
import { useState } from "react";

import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from "@/components/ui/command";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import type { DimOption } from "@/lib/api";
import { cn } from "@/lib/utils";

export function FilterCombobox({
  label,
  value,
  options,
  onChange,
  searchThreshold = 8,
}: {
  label: string;
  value: string;
  options: DimOption[];
  onChange: (value: string) => void;
  searchThreshold?: number;
}) {
  const [open, setOpen] = useState(false);
  const selected = options.find((o) => o.value === value);
  const searchable = options.length > searchThreshold;

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          type="button"
          className={cn(
            "flex h-7 items-center gap-1 rounded-md border bg-background px-2 text-xs focus:outline-none focus:ring-1 focus:ring-ring",
            value
              ? "border-primary/50 text-foreground"
              : "border-border text-muted-foreground hover:text-foreground",
          )}
        >
          <span className="max-w-[10rem] truncate">
            {selected ? (
              <>
                <span className="text-muted-foreground">{label}:</span>{" "}
                {selected.label}
              </>
            ) : (
              `${label}: All`
            )}
          </span>
          <ChevronDown className="h-3.5 w-3.5 shrink-0 opacity-60" />
        </button>
      </PopoverTrigger>
      <PopoverContent className="w-60">
        <Command>
          {searchable ? (
            <CommandInput placeholder={`Search ${label.toLowerCase()}…`} className="text-xs" />
          ) : null}
          <CommandList>
            <CommandEmpty>No {label.toLowerCase()} found.</CommandEmpty>
            <CommandGroup>
              <CommandItem
                value="__all__"
                onSelect={() => {
                  onChange("");
                  setOpen(false);
                }}
                className="text-xs"
              >
                <Check className={cn("mr-2 h-3.5 w-3.5", value ? "opacity-0" : "opacity-100")} />
                All
              </CommandItem>
              {options.map((o) => (
                <CommandItem
                  key={o.value}
                  // cmdk filters on this string — include the group (e.g. city)
                  // so "pune" matches a branch in Pune.
                  value={`${o.label} ${o.group ?? ""}`}
                  onSelect={() => {
                    onChange(o.value);
                    setOpen(false);
                  }}
                  className="text-xs"
                >
                  <Check
                    className={cn(
                      "mr-2 h-3.5 w-3.5",
                      value === o.value ? "opacity-100" : "opacity-0",
                    )}
                  />
                  <span className="truncate">{o.label}</span>
                  {o.group ? (
                    <span className="ml-auto pl-2 text-2xs text-muted-foreground">
                      {o.group}
                    </span>
                  ) : null}
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  );
}
