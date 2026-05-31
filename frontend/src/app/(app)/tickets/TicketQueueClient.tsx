"use client";

// M14 — interactive ticket queue.
//
// Server fetches once (cache: "no-store") and hands the rows to this
// component. All sort + filter + density + saved-view state is local; saved
// views persist in localStorage under SAVED_VIEWS_KEY so the user can keep
// "P0 only", "My branch", etc. between sessions.

import Link from "next/link";
import { useEffect, useMemo, useState } from "react";
import {
  ArrowDownUp,
  ChevronDown,
  ChevronUp,
  Eye,
  Save,
  Trash2,
  X,
} from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { ResolutionClass, TicketRow } from "@/lib/api";
import { cn } from "@/lib/utils";

const SAVED_VIEWS_KEY = "samadhan:tickets:savedViews:v1";
const DENSITY_KEY = "samadhan:tickets:density:v1";

type SortKey =
  | "opened_at"
  | "ticket_no"
  | "severity"
  | "status"
  | "category"
  | "resolution_class";

type SortDir = "asc" | "desc";

type FilterState = {
  search: string;
  status: string;
  klass: string; // A | B | C | ""
  severity: string;
  queueScope: string;
  rbiOnly: boolean;
  incidentOnly: boolean;
};

type Density = "comfortable" | "compact";

type SavedView = {
  name: string;
  filter: FilterState;
  sort: { key: SortKey; dir: SortDir };
};

const DEFAULT_FILTER: FilterState = {
  search: "",
  status: "",
  klass: "",
  severity: "",
  queueScope: "",
  rbiOnly: false,
  incidentOnly: false,
};

const SEVERITY_ORDER: Record<string, number> = { P0: 0, P1: 1, P2: 2, P3: 3, P4: 4 };

export function TicketQueueClient({ tickets }: { tickets: TicketRow[] }) {
  const [filter, setFilter] = useState<FilterState>(DEFAULT_FILTER);
  const [sortKey, setSortKey] = useState<SortKey>("opened_at");
  const [sortDir, setSortDir] = useState<SortDir>("desc");
  const [density, setDensity] = useState<Density>("comfortable");
  const [savedViews, setSavedViews] = useState<SavedView[]>([]);
  const [hydrated, setHydrated] = useState(false);

  // Hydrate from localStorage.
  useEffect(() => {
    try {
      const raw = localStorage.getItem(SAVED_VIEWS_KEY);
      if (raw) setSavedViews(JSON.parse(raw) as SavedView[]);
      const d = localStorage.getItem(DENSITY_KEY);
      if (d === "comfortable" || d === "compact") setDensity(d);
    } catch {
      // ignore corrupted state
    }
    setHydrated(true);
  }, []);

  useEffect(() => {
    if (!hydrated) return;
    localStorage.setItem(SAVED_VIEWS_KEY, JSON.stringify(savedViews));
  }, [savedViews, hydrated]);

  useEffect(() => {
    if (!hydrated) return;
    localStorage.setItem(DENSITY_KEY, density);
  }, [density, hydrated]);

  // Distinct dropdown options derived from the current page of tickets.
  const options = useMemo(() => {
    const statuses = new Set<string>();
    const severities = new Set<string>();
    const queueScopes = new Set<string>();
    for (const t of tickets) {
      if (t.status) statuses.add(t.status);
      if (t.severity) severities.add(t.severity);
      if (t.queue_scope) queueScopes.add(t.queue_scope);
    }
    return {
      statuses: Array.from(statuses).sort(),
      severities: Array.from(severities).sort(),
      queueScopes: Array.from(queueScopes).sort(),
    };
  }, [tickets]);

  const filtered = useMemo(() => {
    const q = filter.search.trim().toLowerCase();
    return tickets
      .filter((t) => {
        if (filter.status && t.status !== filter.status) return false;
        if (filter.klass && t.resolution_class !== (filter.klass as ResolutionClass)) return false;
        if (filter.severity && t.severity !== filter.severity) return false;
        if (filter.queueScope && t.queue_scope !== filter.queueScope) return false;
        if (filter.rbiOnly && !t.rbi_reportable) return false;
        if (filter.incidentOnly && !t.incident_id) return false;
        if (q) {
          const hay = `${t.ticket_no} ${t.customer_phone ?? ""} ${t.category_label ?? t.category ?? ""}`.toLowerCase();
          if (!hay.includes(q)) return false;
        }
        return true;
      })
      .sort((a, b) => compareTickets(a, b, sortKey, sortDir));
  }, [tickets, filter, sortKey, sortDir]);

  function toggleSort(key: SortKey) {
    if (key === sortKey) {
      setSortDir((d) => (d === "asc" ? "desc" : "asc"));
    } else {
      setSortKey(key);
      setSortDir(key === "opened_at" ? "desc" : "asc");
    }
  }

  function applyView(v: SavedView) {
    setFilter(v.filter);
    setSortKey(v.sort.key);
    setSortDir(v.sort.dir);
  }

  function saveCurrentView() {
    const name = window.prompt("Name this view (e.g. P0 only, My branch)");
    if (!name) return;
    const next: SavedView = {
      name: name.trim().slice(0, 32),
      filter,
      sort: { key: sortKey, dir: sortDir },
    };
    setSavedViews((prev) => {
      const without = prev.filter((v) => v.name !== next.name);
      return [...without, next];
    });
  }

  function deleteView(name: string) {
    setSavedViews((prev) => prev.filter((v) => v.name !== name));
  }

  function resetAll() {
    setFilter(DEFAULT_FILTER);
    setSortKey("opened_at");
    setSortDir("desc");
  }

  const filtersActive =
    filter.search !== "" ||
    filter.status !== "" ||
    filter.klass !== "" ||
    filter.severity !== "" ||
    filter.queueScope !== "" ||
    filter.rbiOnly ||
    filter.incidentOnly;

  return (
    <div className="space-y-4">
      <FilterBar
        filter={filter}
        onChange={setFilter}
        options={options}
        density={density}
        onDensityChange={setDensity}
        onSaveView={saveCurrentView}
        onReset={resetAll}
        filtersActive={filtersActive}
        resultCount={filtered.length}
        totalCount={tickets.length}
      />

      {savedViews.length > 0 ? (
        <SavedViewsBar
          views={savedViews}
          onApply={applyView}
          onDelete={deleteView}
          activeFilter={filter}
        />
      ) : null}

      <section className="overflow-hidden rounded-lg border border-border bg-card shadow-xs">
        {filtered.length === 0 ? (
          <EmptyState filtersActive={filtersActive} />
        ) : (
          <TicketTable
            tickets={filtered}
            density={density}
            sortKey={sortKey}
            sortDir={sortDir}
            onSort={toggleSort}
          />
        )}
      </section>
    </div>
  );
}

// ----- Filter bar ---------------------------------------------------------

function FilterBar({
  filter,
  onChange,
  options,
  density,
  onDensityChange,
  onSaveView,
  onReset,
  filtersActive,
  resultCount,
  totalCount,
}: {
  filter: FilterState;
  onChange: (f: FilterState) => void;
  options: { statuses: string[]; severities: string[]; queueScopes: string[] };
  density: Density;
  onDensityChange: (d: Density) => void;
  onSaveView: () => void;
  onReset: () => void;
  filtersActive: boolean;
  resultCount: number;
  totalCount: number;
}) {
  const update = (patch: Partial<FilterState>) => onChange({ ...filter, ...patch });
  return (
    <div className="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-card p-3 shadow-xs">
      <input
        type="search"
        value={filter.search}
        onChange={(e) => update({ search: e.target.value })}
        placeholder="Search ticket no / phone / category…"
        className="h-8 min-w-[14rem] flex-1 rounded-md border border-input bg-background px-3 text-xs text-foreground placeholder:text-muted-foreground/70 focus:outline-none focus:ring-2 focus:ring-ring"
      />
      <Select
        value={filter.status}
        onChange={(v) => update({ status: v })}
        placeholder="Status"
        options={options.statuses}
      />
      <Select
        value={filter.klass}
        onChange={(v) => update({ klass: v })}
        placeholder="Class"
        options={["A", "B", "C"]}
        labelFor={(v) =>
          v === "A" ? "A · auto" : v === "B" ? "B · ops" : v === "C" ? "C · HITL" : v
        }
      />
      <Select
        value={filter.severity}
        onChange={(v) => update({ severity: v })}
        placeholder="Severity"
        options={options.severities}
      />
      <Select
        value={filter.queueScope}
        onChange={(v) => update({ queueScope: v })}
        placeholder="Queue scope"
        options={options.queueScopes}
      />
      <ToggleChip
        active={filter.rbiOnly}
        onClick={() => update({ rbiOnly: !filter.rbiOnly })}
      >
        RBI reportable
      </ToggleChip>
      <ToggleChip
        active={filter.incidentOnly}
        onClick={() => update({ incidentOnly: !filter.incidentOnly })}
      >
        In surge
      </ToggleChip>

      <span className="ml-auto inline-flex items-center text-xs text-muted-foreground">
        <span className="tabular-nums">
          {resultCount} of {totalCount}
        </span>
      </span>

      <DensityToggle density={density} onChange={onDensityChange} />

      <Button
        variant="ghost"
        size="sm"
        onClick={onSaveView}
        disabled={!filtersActive}
        title={filtersActive ? "Save current filters as a named view" : "Apply at least one filter to save"}
      >
        <Save className="h-3.5 w-3.5" />
        Save view
      </Button>

      {filtersActive ? (
        <Button variant="ghost" size="sm" onClick={onReset} title="Clear all filters">
          <X className="h-3.5 w-3.5" />
          Reset
        </Button>
      ) : null}
    </div>
  );
}

function Select({
  value,
  onChange,
  placeholder,
  options,
  labelFor,
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder: string;
  options: string[];
  labelFor?: (v: string) => string;
}) {
  return (
    <select
      value={value}
      onChange={(e) => onChange(e.target.value)}
      className={cn(
        "h-8 rounded-md border border-input bg-background px-2 text-xs focus:outline-none focus:ring-2 focus:ring-ring",
        value ? "text-foreground" : "text-muted-foreground",
      )}
    >
      <option value="">{placeholder}</option>
      {options.map((o) => (
        <option key={o} value={o}>
          {labelFor ? labelFor(o) : o}
        </option>
      ))}
    </select>
  );
}

function ToggleChip({
  active,
  onClick,
  children,
}: {
  active: boolean;
  onClick: () => void;
  children: React.ReactNode;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "h-8 rounded-md border px-2.5 text-xs font-medium transition-colors",
        active
          ? "border-primary bg-info-soft text-primary"
          : "border-input bg-background text-muted-foreground hover:text-foreground",
      )}
    >
      {children}
    </button>
  );
}

function DensityToggle({
  density,
  onChange,
}: {
  density: Density;
  onChange: (d: Density) => void;
}) {
  return (
    <div className="inline-flex h-8 overflow-hidden rounded-md border border-input">
      <button
        type="button"
        onClick={() => onChange("comfortable")}
        className={cn(
          "px-2 text-xs",
          density === "comfortable"
            ? "bg-surface-muted text-foreground"
            : "bg-background text-muted-foreground hover:text-foreground",
        )}
        title="Comfortable density"
      >
        ☰
      </button>
      <button
        type="button"
        onClick={() => onChange("compact")}
        className={cn(
          "border-l border-input px-2 text-xs",
          density === "compact"
            ? "bg-surface-muted text-foreground"
            : "bg-background text-muted-foreground hover:text-foreground",
        )}
        title="Compact density"
      >
        ≡
      </button>
    </div>
  );
}

// ----- Saved views bar ----------------------------------------------------

function SavedViewsBar({
  views,
  onApply,
  onDelete,
  activeFilter,
}: {
  views: SavedView[];
  onApply: (v: SavedView) => void;
  onDelete: (name: string) => void;
  activeFilter: FilterState;
}) {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <span className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
        Views
      </span>
      {views.map((v) => {
        const active = JSON.stringify(v.filter) === JSON.stringify(activeFilter);
        return (
          <div key={v.name} className="inline-flex items-center">
            <button
              type="button"
              onClick={() => onApply(v)}
              className={cn(
                "inline-flex h-7 items-center gap-1 rounded-l-md border px-2 text-xs",
                active
                  ? "border-primary bg-info-soft text-primary"
                  : "border-input bg-background text-muted-foreground hover:text-foreground",
              )}
            >
              <Eye className="h-3 w-3" />
              {v.name}
            </button>
            <button
              type="button"
              onClick={() => onDelete(v.name)}
              className="inline-flex h-7 items-center rounded-r-md border border-l-0 border-input bg-background px-1.5 text-muted-foreground hover:text-destructive"
              title={`Delete view "${v.name}"`}
            >
              <Trash2 className="h-3 w-3" />
            </button>
          </div>
        );
      })}
    </div>
  );
}

// ----- Table --------------------------------------------------------------

function TicketTable({
  tickets,
  density,
  sortKey,
  sortDir,
  onSort,
}: {
  tickets: TicketRow[];
  density: Density;
  sortKey: SortKey;
  sortDir: SortDir;
  onSort: (k: SortKey) => void;
}) {
  const cellPad = density === "compact" ? "px-4 py-1.5" : "px-5 py-2.5";
  return (
    <table className="min-w-full divide-y divide-border">
      <thead className="bg-surface-muted text-left text-2xs font-medium uppercase tracking-wider text-muted-foreground">
        <tr>
          <SortableTh
            label="Ticket"
            sortKey="ticket_no"
            currentKey={sortKey}
            dir={sortDir}
            onSort={onSort}
            className={cellPad}
          />
          <th className={cellPad}>Customer</th>
          <th className={cellPad}>Tier</th>
          <SortableTh
            label="Category"
            sortKey="category"
            currentKey={sortKey}
            dir={sortDir}
            onSort={onSort}
            className={cellPad}
          />
          <SortableTh
            label="Class"
            sortKey="resolution_class"
            currentKey={sortKey}
            dir={sortDir}
            onSort={onSort}
            className={cellPad}
          />
          <SortableTh
            label="Severity"
            sortKey="severity"
            currentKey={sortKey}
            dir={sortDir}
            onSort={onSort}
            className={cellPad}
          />
          <th className={cellPad}>Queue</th>
          <th className={cellPad}>RBI</th>
          <SortableTh
            label="Status"
            sortKey="status"
            currentKey={sortKey}
            dir={sortDir}
            onSort={onSort}
            className={cellPad}
          />
          <SortableTh
            label="Opened"
            sortKey="opened_at"
            currentKey={sortKey}
            dir={sortDir}
            onSort={onSort}
            className={cellPad}
          />
        </tr>
      </thead>
      <tbody className="divide-y divide-border text-sm">
        {tickets.map((t) => (
          <tr key={t.id} className="transition-colors hover:bg-surface-muted">
            <td className={cn(cellPad, "font-mono text-xs")}>
              <Link
                href={`/tickets/${t.id}`}
                className="text-primary hover:underline"
              >
                {t.ticket_no}
              </Link>
            </td>
            <td className={cn(cellPad, "text-muted-foreground")}>
              {t.customer_phone ?? "—"}
            </td>
            <td className={cellPad}>
              <TierBadge tier={t.customer_tier} />
            </td>
            <td className={cellPad}>
              {t.category_label ?? t.category ?? "—"}
            </td>
            <td className={cellPad}>
              <ResolutionBadge cls={t.resolution_class} />
            </td>
            <td className={cellPad}>
              <SeverityPill severity={t.severity} />
            </td>
            <td className={cellPad}>
              <QueueCell queue={t.queue_name} branch={t.branch_code} />
            </td>
            <td className={cellPad}>
              {t.rbi_reportable ? (
                <Badge variant="warning">reportable</Badge>
              ) : (
                <span className="text-muted-foreground/40">—</span>
              )}
            </td>
            <td className={cn(cellPad, "capitalize")}>
              <span className="text-foreground">
                {t.status.replace("_", " ")}
              </span>
              {t.incident_id ? (
                <Badge variant="warning" className="ml-2">
                  INC-{t.incident_id.slice(0, 4)}
                </Badge>
              ) : null}
            </td>
            <td className={cn(cellPad, "text-xs text-muted-foreground")}>
              {new Date(t.opened_at).toLocaleString()}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function SortableTh({
  label,
  sortKey,
  currentKey,
  dir,
  onSort,
  className,
}: {
  label: string;
  sortKey: SortKey;
  currentKey: SortKey;
  dir: SortDir;
  onSort: (k: SortKey) => void;
  className?: string;
}) {
  const active = sortKey === currentKey;
  return (
    <th className={className}>
      <button
        type="button"
        onClick={() => onSort(sortKey)}
        className={cn(
          "inline-flex items-center gap-1 transition-colors",
          active ? "text-foreground" : "hover:text-foreground",
        )}
      >
        {label}
        {active ? (
          dir === "asc" ? (
            <ChevronUp className="h-3 w-3" />
          ) : (
            <ChevronDown className="h-3 w-3" />
          )
        ) : (
          <ArrowDownUp className="h-3 w-3 opacity-40" />
        )}
      </button>
    </th>
  );
}

// ----- Cells --------------------------------------------------------------

function TierBadge({ tier }: { tier: string | null }) {
  if (!tier || tier === "STANDARD") return <span className="text-muted-foreground/60">std</span>;
  if (tier === "WEALTH") return <Badge variant="brand">wealth</Badge>;
  if (tier === "VIP") return <Badge variant="warning">vip</Badge>;
  return <Badge variant="muted">{tier.toLowerCase()}</Badge>;
}

function QueueCell({ queue, branch }: { queue: string | null; branch: string | null }) {
  if (!queue) return <span className="text-muted-foreground/40">—</span>;
  return (
    <div className="text-xs">
      <div className="font-mono text-foreground">{queue}</div>
      {branch ? <div className="text-muted-foreground">{branch}</div> : null}
    </div>
  );
}

function ResolutionBadge({ cls }: { cls: ResolutionClass | null }) {
  if (!cls) return <span className="text-muted-foreground/40">—</span>;
  if (cls === "A") return <Badge variant="success">A · auto</Badge>;
  if (cls === "B") return <Badge variant="primary">B · ops</Badge>;
  return <Badge variant="destructive">C · HITL</Badge>;
}

function SeverityPill({ severity }: { severity: string | null }) {
  if (!severity) return <span className="text-muted-foreground/40">—</span>;
  if (severity === "P0") return <Badge variant="destructive">{severity}</Badge>;
  if (severity === "P1") return <Badge variant="warning">{severity}</Badge>;
  return <Badge variant="muted">{severity}</Badge>;
}

function EmptyState({ filtersActive }: { filtersActive: boolean }) {
  return (
    <div className="px-6 py-12 text-center text-sm">
      <p className="font-medium text-foreground">
        {filtersActive ? "No tickets match your filters." : "No tickets yet."}
      </p>
      <p className="mt-1 text-muted-foreground">
        {filtersActive
          ? "Loosen a filter or reset to see the full queue."
          : "Send a complaint via the WhatsApp webhook (see README) to see one appear here."}
      </p>
    </div>
  );
}

// ----- Sort helpers -------------------------------------------------------

function compareTickets(a: TicketRow, b: TicketRow, key: SortKey, dir: SortDir): number {
  const sign = dir === "asc" ? 1 : -1;
  const av = sortValue(a, key);
  const bv = sortValue(b, key);
  if (av === bv) return 0;
  if (av === null || av === undefined) return 1; // nulls last
  if (bv === null || bv === undefined) return -1;
  if (typeof av === "number" && typeof bv === "number") {
    return (av - bv) * sign;
  }
  return String(av).localeCompare(String(bv)) * sign;
}

function sortValue(t: TicketRow, key: SortKey): string | number | null {
  switch (key) {
    case "opened_at":
      return new Date(t.opened_at).getTime();
    case "ticket_no":
      return t.ticket_no;
    case "severity":
      return t.severity ? (SEVERITY_ORDER[t.severity] ?? 99) : null;
    case "status":
      return t.status;
    case "category":
      return t.category_label ?? t.category ?? null;
    case "resolution_class":
      return t.resolution_class ?? null;
  }
}
