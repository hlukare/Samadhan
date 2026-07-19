"use client";

// Customer-level lens: there are thousands of customers, so this is a debounced
// typeahead (name or CIF) rather than a dropdown. Picking a customer scopes
// every analytics view to that one customer (KPIs, breakdown, export). The
// other path to customer-level data is the breakdown's "Group by → Customer".

import { User, X } from "lucide-react";
import { useEffect, useState } from "react";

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

export function CustomerSearch({
  value,
  onChange,
}: {
  value?: string;
  onChange: (id: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState("");
  const [opts, setOpts] = useState<DimOption[]>([]);
  const [loading, setLoading] = useState(false);
  const [label, setLabel] = useState<string | undefined>(undefined);

  useEffect(() => {
    if (q.trim().length < 2) {
      setOpts([]);
      return;
    }
    const t = setTimeout(async () => {
      setLoading(true);
      try {
        const r = await fetch(`/api/analytics/customers?q=${encodeURIComponent(q)}`);
        setOpts(r.ok ? ((await r.json()) as DimOption[]) : []);
      } catch {
        setOpts([]);
      } finally {
        setLoading(false);
      }
    }, 250);
    return () => clearTimeout(t);
  }, [q]);

  return (
    <div className="flex items-center">
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <button
            type="button"
            className={cn(
              "flex h-7 items-center gap-1.5 rounded-md border bg-background px-2 text-xs focus:outline-none focus:ring-1 focus:ring-ring",
              value
                ? "border-primary/50 text-foreground"
                : "border-border text-muted-foreground hover:text-foreground",
            )}
          >
            <User className="h-3.5 w-3.5 opacity-70" />
            <span className="max-w-[10rem] truncate">
              {value ? (label ?? "Customer selected") : "Customer"}
            </span>
          </button>
        </PopoverTrigger>
        <PopoverContent className="w-72">
          <Command shouldFilter={false}>
            <CommandInput
              value={q}
              onValueChange={setQ}
              placeholder="Search name or CIF…"
              className="text-xs"
            />
            <CommandList>
              {q.trim().length < 2 ? (
                <div className="px-3 py-4 text-2xs text-muted-foreground">
                  Type at least 2 characters…
                </div>
              ) : loading ? (
                <div className="px-3 py-4 text-2xs text-muted-foreground">Searching…</div>
              ) : opts.length === 0 ? (
                <CommandEmpty>No customer found.</CommandEmpty>
              ) : (
                <CommandGroup>
                  {opts.map((o) => (
                    <CommandItem
                      key={o.value}
                      value={o.value}
                      onSelect={() => {
                        onChange(o.value);
                        setLabel(o.label);
                        setOpen(false);
                      }}
                      className="text-xs"
                    >
                      <span className="truncate">{o.label}</span>
                      {o.group ? (
                        <span className="ml-auto pl-2 text-2xs text-muted-foreground">
                          {o.group}
                        </span>
                      ) : null}
                    </CommandItem>
                  ))}
                </CommandGroup>
              )}
            </CommandList>
          </Command>
        </PopoverContent>
      </Popover>
      {value ? (
        <button
          type="button"
          aria-label="Clear customer"
          onClick={() => {
            onChange("");
            setLabel(undefined);
          }}
          className="ml-1 rounded p-0.5 text-muted-foreground hover:text-foreground"
        >
          <X className="h-3.5 w-3.5" />
        </button>
      ) : null}
    </div>
  );
}
