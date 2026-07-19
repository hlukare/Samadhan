# Analytics demo seed — guide

The analytics BI layer (filters, drill-down, scoped export on the dashboard /
trends / reports / heatmap pages) needs a rich, well-spread complaint dataset to
demo. The base seed only creates a handful of complaints with **no geo/branch**,
so drilling `city → branch → agent → customer` or segmenting by tier shows
nothing. `seed/analytics_demo_seed.sql` fixes that.

## What it does

1. **Backfills geo** (`geo_city`, `geo_state`) on existing real tickets from
   each ticket's customer's home branch.
2. **Generates ~2,000 synthetic complaints** spread realistically across:
   - **5 cities / branches / states** (Mumbai, New Delhi, Bangalore, Chennai, Kolkata)
   - **15 categories** (UPI, card, fraud, NEFT/IMPS, ATM, KYC, …), weighted
   - **7 channels** (WhatsApp, email, telegram, IVR, twitter, net/mobile banking)
   - **severities P0–P4** (weighted to P2/P3), **sentiment correlated to severity**
   - **all 19 agents**, **all customer tiers** (STANDARD / WEALTH / VIP)
   - the **last 90 days**, recent-skewed, plus a **UPI surge in Mumbai** in the
     last 7 days (for the root-cause / incident story)
3. Creates a **conversation + one inbound `channel_touch`** per synthetic ticket
   so the channel-mix chart and channel filter have data.

## How to run

```bash
make up          # stack must be running
make seed        # base data (customers with home branches, categories, …)
make analytics-seed
```

## Key design choices (why it's not hacky)

- **Synthetic tickets are terminal (`resolved`/`closed`).** The live `scheduler`
  service scans *non-terminal* tickets and would otherwise escalate them and
  reassign them all to one supervisor, destroying the agent/status spread.
  Completed history is also the realistic shape for analytics; the live
  operational widgets (SLA-at-risk, open incidents) are driven by the real
  seeded/injected tickets.
- **Idempotent & re-runnable.** Re-running soft-deletes the previous synthetic
  batch (the platform never hard-deletes tickets — `audit_events` is append-only
  with a RESTRICT FK), best-effort hard-deletes the never-processed remainder,
  and inserts a fresh batch. A per-run tag on `ticket_no` (`SAM-AN-<MMDDHHMM>-…`)
  avoids any unique collision.
- **Deterministic.** `setseed(0.42)` makes the random distributions repeatable.

## Identifying / removing the synthetic data

All synthetic rows are tagged `ticket_no LIKE 'SAM-AN-%'` (conversations:
`external_thread_id LIKE 'AN-%'`). To retire them without re-seeding:

```sql
UPDATE tickets SET deleted_at = NOW() WHERE ticket_no LIKE 'SAM-AN-%' AND deleted_at IS NULL;
```

This instantly removes them from every analytics view (all queries filter
`deleted_at IS NULL`).
