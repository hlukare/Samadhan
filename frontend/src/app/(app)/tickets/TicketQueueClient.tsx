"use client";

// M14 — interactive ticket queue.
//
// Server-side filter + sort + pagination: the URL is the source of truth.
// Every filter/sort/page control navigates (router.push), the server re-queries
// the gateway, and this component renders the returned page. Density, saved
// views, and row selection stay client-side (localStorage / ephemeral).

import Link from "next/link";
import { useCallback, useEffect, useState, useTransition } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import {
  ArrowDownUp,
  ChevronDown,
  ChevronUp,
  Eye,
  Save,
  Trash2,
  X,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { ResolutionClass, TicketQuery, TicketRow } from "@/lib/api";
import { cn } from "@/lib/utils";

import { bulkStatusAction } from "./actions";

// Statuses an agent can bulk-apply (mirrors the per-ticket manual set).
const BULK_STATUSES = [
  "triaged", "assigned", "in_review", "awaiting_customer",
  "awaiting_third_party", "escalated", "resolved", "closed",
];

// Filter dropdown options. Static enums (schema.sql) rather than values
// derived from the current page — a single page can't enumerate the whole set.
const STATUS_OPTIONS = [
  "open", "triaged", "assigned", "in_review", "awaiting_customer",
  "awaiting_third_party", "escalated", "resolved", "closed",
  "withdrawn", "rejected",
];
const SEVERITY_OPTIONS = ["P0", "P1", "P2", "P3", "P4"];
const QUEUE_SCOPE_OPTIONS = ["central", "branch", "regional", "zonal", "ho"];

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

// FilterState ⇄ URL query keys. The gateway reads these param names.
function filterToParams(f: FilterState): Record<string, string | undefined> {
  return {
    search: f.search || undefined,
    status: f.status || undefined,
    class: f.klass || undefined,
    severity: f.severity || undefined,
    queue_scope: f.queueScope || undefined,
    rbi: f.rbiOnly ? "true" : undefined,
    incident: f.incidentOnly ? "true" : undefined,
  };
}

export function TicketQueueClient({
  tickets,
  total,
  page,
  pageSize,
  query,
}: {
  tickets: TicketRow[];
  total: number;
  page: number;
  pageSize: number;
  query: TicketQuery;
}) {
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();

  // Live filter/sort state reflects the URL (re-derived every render).
  const filter: FilterState = {
    search: query.search ?? "",
    status: query.status ?? "",
    klass: query.class ?? "",
    severity: query.severity ?? "",
    queueScope: query.queue_scope ?? "",
    rbiOnly: Boolean(query.rbi),
    incidentOnly: Boolean(query.incident),
  };
  const sortKey = (query.sort as SortKey) ?? "opened_at";
  const sortDir: SortDir = query.dir === "asc" ? "asc" : "desc";

  const [density, setDensity] = useState<Density>("comfortable");
  const [savedViews, setSavedViews] = useState<SavedView[]>([]);
  const [hydrated, setHydrated] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [bulkStatus, setBulkStatus] = useState("");
  const [bulkPending, startBulk] = useTransition();

  // Apply a query-param patch and navigate. Undefined/empty values clear the
  // key. Most filter/sort changes also reset to page 1 (pass page: undefined).
  const navigate = useCallback(
    (patch: Record<string, string | undefined>) => {
      const next = new URLSearchParams(searchParams.toString());
      for (const [k, v] of Object.entries(patch)) {
        if (v == null || v === "") next.delete(k);
        else next.set(k, v);
      }
      const qs = next.toString();
      router.push(qs ? `${pathname}?${qs}` : pathname);
    },
    [router, pathname, searchParams],
  );

  // Debounced search: type freely, push to the URL after a pause.
  const [searchText, setSearchText] = useState(filter.search);
  useEffect(() => setSearchText(query.search ?? ""), [query.search]);
  useEffect(() => {
    const current = query.search ?? "";
    if (searchText === current) return;
    const id = setTimeout(
      () => navigate({ search: searchText || undefined, page: undefined }),
      350,
    );
    return () => clearTimeout(id);
  }, [searchText, query.search, navigate]);

  // Hydrate density + saved views from localStorage.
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

  const patchFilter = (patch: Partial<FilterState>) =>
    navigate({ ...filterToParams({ ...filter, ...patch }), page: undefined });

  function toggleSort(key: SortKey) {
    const dir =
      key === sortKey
        ? sortDir === "asc"
          ? "desc"
          : "asc"
        : key === "opened_at"
          ? "desc"
          : "asc";
    navigate({ sort: key, dir, page: undefined });
  }

  function applyView(v: SavedView) {
    navigate({
      ...filterToParams(v.filter),
      sort: v.sort.key,
      dir: v.sort.dir,
      page: undefined,
    });
  }

  function saveCurrentView() {
    const name = window.prompt("Name this view (e.g. P0 only, My branch)");
    if (!name) return;
    const next: SavedView = {
      name: name.trim().slice(0, 32),
      filter,
      sort: { key: sortKey, dir: sortDir },
    };
    setSavedViews((prev) => [...prev.filter((v) => v.name !== next.name), next]);
  }

  function deleteView(name: string) {
    setSavedViews((prev) => prev.filter((v) => v.name !== name));
  }

  function resetAll() {
    router.push(pathname);
  }

  function toggleSelect(id: string) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  // Select-all scopes to the current page (the rows actually on screen).
  function toggleAll() {
    setSelected((prev) => {
      const allSel = tickets.length > 0 && tickets.every((t) => prev.has(t.id));
      const next = new Set(prev);
      tickets.forEach((t) => (allSel ? next.delete(t.id) : next.add(t.id)));
      return next;
    });
  }

  function applyBulk() {
    if (!bulkStatus || selected.size === 0) return;
    startBulk(async () => {
      const res = await bulkStatusAction(Array.from(selected), bulkStatus);
      if (res.ok) {
        toast.success(res.message);
        setSelected(new Set());
        setBulkStatus("");
        router.refresh();
      } else {
        toast.error(res.message);
      }
    });
  }

  const filtersActive =
    filter.search !== "" ||
    filter.status !== "" ||
    filter.klass !== "" ||
    filter.severity !== "" ||
    filter.queueScope !== "" ||
    filter.rbiOnly ||
    filter.incidentOnly ||
    (query.customer_id ?? "") !== "";

  const pageCount = Math.max(1, Math.ceil(total / pageSize));

  return (
    <div className="space-y-4">
      <FilterBar
        filter={filter}
        searchValue={searchText}
        onSearch={setSearchText}
        onPatch={patchFilter}
        density={density}
        onDensityChange={setDensity}
        onSaveView={saveCurrentView}
        onReset={resetAll}
        filtersActive={filtersActive}
        total={total}
      />

      {query.customer_id ? (
        <div className="flex flex-wrap items-center gap-2 rounded-md border border-border bg-surface-muted/60 px-3 py-2 text-xs">
          <span className="font-medium text-foreground">
            Customer:{" "}
            {tickets[0]?.customer_phone ?? `${query.customer_id.slice(0, 8)}…`}
          </span>
          <Button
            size="sm"
            variant="ghost"
            onClick={() => navigate({ customer_id: undefined, page: undefined })}
          >
            Clear
          </Button>
        </div>
      ) : null}

      {savedViews.length > 0 ? (
        <SavedViewsBar
          views={savedViews}
          onApply={applyView}
          onDelete={deleteView}
          activeFilter={filter}
        />
      ) : null}

      {selected.size > 0 ? (
        <div className="flex flex-wrap items-center gap-2 rounded-md border border-border bg-surface-muted/60 px-3 py-2 text-xs">
          <span className="font-medium text-foreground">{selected.size} selected</span>
          <select
            value={bulkStatus}
            onChange={(e) => setBulkStatus(e.target.value)}
            className="rounded-md border border-input bg-background px-2 py-1"
          >
            <option value="">Set status…</option>
            {BULK_STATUSES.map((s) => (
              <option key={s} value={s}>{s.replace(/_/g, " ")}</option>
            ))}
          </select>
          <Button size="sm" onClick={applyBulk} disabled={!bulkStatus || bulkPending}>
            Apply
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setSelected(new Set())}>
            Clear
          </Button>
        </div>
      ) : null}

      <section className="overflow-hidden rounded-lg border border-border bg-card shadow-xs">
        {tickets.length === 0 ? (
          <EmptyState filtersActive={filtersActive} />
        ) : (
          <TicketTable
            tickets={tickets}
            density={density}
            sortKey={sortKey}
            sortDir={sortDir}
            onSort={toggleSort}
            selected={selected}
            onToggle={toggleSelect}
            onToggleAll={toggleAll}
            allSelected={tickets.length > 0 && tickets.every((t) => selected.has(t.id))}
            onFilterCustomer={(id) => navigate({ customer_id: id, page: undefined })}
          />
        )}
      </section>

      {total > pageSize ? (
        <Pagination
          page={page}
          pageCount={pageCount}
          total={total}
          pageSize={pageSize}
          onPage={(p) => navigate({ page: p > 1 ? String(p) : undefined })}
        />
      ) : null}
    </div>
  );
}

// ----- Filter bar ---------------------------------------------------------

function FilterBar({
  filter,
  searchValue,
  onSearch,
  onPatch,
  density,
  onDensityChange,
  onSaveView,
  onReset,
  filtersActive,
  total,
}: {
  filter: FilterState;
  searchValue: string;
  onSearch: (v: string) => void;
  onPatch: (patch: Partial<FilterState>) => void;
  density: Density;
  onDensityChange: (d: Density) => void;
  onSaveView: () => void;
  onReset: () => void;
  filtersActive: boolean;
  total: number;
}) {
  return (
    <div className="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-card p-3 shadow-xs">
      <input
        type="search"
        value={searchValue}
        onChange={(e) => onSearch(e.target.value)}
        placeholder="Search ticket no / name / category…"
        className="h-8 min-w-[14rem] flex-1 rounded-md border border-input bg-background px-3 text-xs text-foreground placeholder:text-muted-foreground/70 focus:outline-none focus:ring-2 focus:ring-ring"
      />
      <Select
        value={filter.status}
        onChange={(v) => onPatch({ status: v })}
        placeholder="Status"
        options={STATUS_OPTIONS}
        labelFor={(v) => v.replace(/_/g, " ")}
      />
      <Select
        value={filter.klass}
        onChange={(v) => onPatch({ klass: v })}
        placeholder="Class"
        options={["A", "B", "C"]}
        labelFor={(v) =>
          v === "A" ? "A · auto" : v === "B" ? "B · ops" : v === "C" ? "C · HITL" : v
        }
      />
      <Select
        value={filter.severity}
        onChange={(v) => onPatch({ severity: v })}
        placeholder="Severity"
        options={SEVERITY_OPTIONS}
      />
      <Select
        value={filter.queueScope}
        onChange={(v) => onPatch({ queueScope: v })}
        placeholder="Queue scope"
        options={QUEUE_SCOPE_OPTIONS}
      />
      <ToggleChip
        active={filter.rbiOnly}
        onClick={() => onPatch({ rbiOnly: !filter.rbiOnly })}
      >
        RBI reportable
      </ToggleChip>
      <ToggleChip
        active={filter.incidentOnly}
        onClick={() => onPatch({ incidentOnly: !filter.incidentOnly })}
      >
        In surge
      </ToggleChip>

      <span className="ml-auto inline-flex items-center text-xs text-muted-foreground">
        <span className="tabular-nums">
          {total} {total === 1 ? "ticket" : "tickets"}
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

// ----- Pagination ---------------------------------------------------------

function Pagination({
  page,
  pageCount,
  total,
  pageSize,
  onPage,
}: {
  page: number;
  pageCount: number;
  total: number;
  pageSize: number;
  onPage: (p: number) => void;
}) {
  const from = (page - 1) * pageSize + 1;
  const to = Math.min(page * pageSize, total);
  return (
    <div className="flex items-center justify-between px-1 text-xs text-muted-foreground">
      <span className="tabular-nums">
        {from}–{to} of {total}
      </span>
      <div className="flex items-center gap-2">
        <Button
          variant="outline"
          size="sm"
          onClick={() => onPage(page - 1)}
          disabled={page <= 1}
        >
          Prev
        </Button>
        <span className="tabular-nums">
          Page {page} of {pageCount}
        </span>
        <Button
          variant="outline"
          size="sm"
          onClick={() => onPage(page + 1)}
          disabled={page >= pageCount}
        >
          Next
        </Button>
      </div>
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
  selected,
  onToggle,
  onToggleAll,
  allSelected,
  onFilterCustomer,
}: {
  tickets: TicketRow[];
  density: Density;
  sortKey: SortKey;
  sortDir: SortDir;
  onSort: (k: SortKey) => void;
  selected: Set<string>;
  onToggle: (id: string) => void;
  onToggleAll: () => void;
  allSelected: boolean;
  onFilterCustomer: (customerID: string) => void;
}) {
  const cellPad = density === "compact" ? "px-4 py-1.5" : "px-5 py-2.5";
  return (
    <table className="min-w-full divide-y divide-border">
      <thead className="bg-surface-muted text-left text-2xs font-medium uppercase tracking-wider text-muted-foreground">
        <tr>
          <th className={cn(cellPad, "w-8")}>
            <input
              type="checkbox"
              checked={allSelected}
              onChange={onToggleAll}
              aria-label="Select all"
            />
          </th>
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
            <td className={cn(cellPad, "w-8")}>
              <input
                type="checkbox"
                checked={selected.has(t.id)}
                onChange={() => onToggle(t.id)}
                aria-label={`Select ${t.ticket_no}`}
              />
            </td>
            <td className={cn(cellPad, "font-mono text-xs")}>
              <Link
                href={`/tickets/${t.id}`}
                className="text-primary hover:underline"
              >
                {t.ticket_no}
              </Link>
            </td>
            <td className={cn(cellPad, "text-muted-foreground")}>
              {t.customer_id ? (
                <button
                  type="button"
                  onClick={() => onFilterCustomer(t.customer_id!)}
                  className="hover:text-primary hover:underline"
                  title="Show only this customer's tickets"
                >
                  {t.customer_phone ?? "(customer)"}
                </button>
              ) : (
                (t.customer_phone ?? "—")
              )}
            </td>
            <td className={cellPad}>
              <TierBadge tier={t.customer_tier} />
            </td>
            <td className={cellPad}>
              {t.category_label ?? t.category ?? "—"}
              {t.kind === "request" ? (
                <Badge variant="muted" className="ml-2">query</Badge>
              ) : null}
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
