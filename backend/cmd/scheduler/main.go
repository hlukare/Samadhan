// scheduler: the background clock the rest of the platform was missing.
//
// Several Ops Spec behaviours are time-based and therefore impossible to
// drive from the event pipeline alone (which only reacts to messages):
//
//   - SLA clocks (Ops Spec §4): start a clock on each open ticket, warn at
//     75% consumed, breach at 100% — writing sla_events and escalating. The
//     response/resolution windows are consumed in *business time* (a 9-6,
//     Mon-Fri, holiday-aware calendar), not a naive 24x7 wall clock, and pause
//     while the customer is the blocker (status awaiting_customer), resuming
//     with the lost business minutes added back onto every deadline.
//   - Class-C unpicked > N min (Ops Spec §8): a fraud/KYC/legal ticket left
//     unassigned must escalate to a senior agent.
//   - Auto-close (Ops Spec §10): a resolved ticket with no further customer
//     message for the close window transitions to 'closed'.
//
// Stateless and idempotent: every job guards its writes with NOT EXISTS /
// IS NULL so re-running a tick (or a crash-restart) never double-fires.
// SLA deadlines are derived from severity in-code so the service has no
// dependency on a seeded sla_policies table. The scheduler is the single owner
// of the SLA deadline columns (sla_response_deadline / sla_resolution_deadline
// / sla_warn_at / sla_paused_at) that the rest of the stack reads.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/bizcal"
	"samadhan/backend/internal/db"
	"samadhan/backend/internal/log"
)

const serviceName = "scheduler"

// Non-terminal statuses an SLA clock applies to.
const activeStatuses = `('open','triaged','assigned','in_review','awaiting_third_party','escalated')`

type config struct {
	tickInterval         time.Duration
	classCUnpickedAfter  time.Duration
	autoCloseAfter       time.Duration
	ioReviewOverdueAfter time.Duration
	breachWarnFraction   float64

	// Business-hours calendar (SLA windows are consumed in business time).
	loc          *time.Location
	bizStartHour int
	bizEndHour   int
	businessDays []time.Weekday
	regulatoryDL time.Duration // RB-IOS regulatory deadline (calendar, 24x7)
}

// severitySLA maps a ticket severity to (response, resolution) minutes. Used
// when no sla_policies row is consulted; deliberately conservative so the
// demo shows warnings/breaches without waiting days.
var severitySLA = map[string]struct{ response, resolution int }{
	"P0": {30, 240},
	"P1": {60, 480},
	"P2": {120, 1440},
	"P3": {240, 2880},
	"P4": {480, 4320},
}

func slaForSeverity(sev string) (response, resolution int) {
	if v, ok := severitySLA[sev]; ok {
		return v.response, v.resolution
	}
	return severitySLA["P3"].response, severitySLA["P3"].resolution
}

// categorySLA overrides the severity default for regulator-time-critical
// categories: failed money-movement disputes follow NPCI/RBI-stipulated
// turnaround times, not the generic severity matrix (Ops Spec §7, RBI TAT
// harmonisation). Demo-compressed to minutes — real NPCI auto-reversal TAT is
// T+5 working days with ₹100/day compensation beyond.
var categorySLA = map[string]struct{ response, resolution int }{
	"upi_dispute":       {30, 720},
	"neft_imps_dispute": {30, 720},
	"atm_dispute":       {30, 720},
	"card_dispute":      {30, 720},
}

// slaFor returns the TAT for a ticket: a category-specific regulatory TAT when
// one applies, else the severity default.
func slaFor(category, severity string) (response, resolution int) {
	if v, ok := categorySLA[category]; ok {
		return v.response, v.resolution
	}
	return slaForSeverity(severity)
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New(serviceName)
	cfg, err := loadConfig()
	if err != nil {
		logger.Fatal().Err(err).Msg("config")
	}
	logger.Info().
		Dur("tick_interval", cfg.tickInterval).
		Dur("class_c_unpicked_after", cfg.classCUnpickedAfter).
		Dur("auto_close_after", cfg.autoCloseAfter).
		Float64("breach_warn_fraction", cfg.breachWarnFraction).
		Msg("scheduler starting")

	pool, err := db.NewPool(ctx)
	if err != nil {
		logger.Fatal().Err(err).Msg("postgres pool")
	}
	defer pool.Close()

	s := &scheduler{pool: pool, logger: &logger, cfg: cfg}
	s.cal = bizcal.New(cfg.loc, cfg.bizStartHour, cfg.bizEndHour, cfg.businessDays, nil)
	logger.Info().
		Str("timezone", cfg.loc.String()).
		Int("business_start_hour", cfg.bizStartHour).
		Int("business_end_hour", cfg.bizEndHour).
		Msg("SLA business-hours calendar configured")

	// Fire once immediately so a fresh stack settles without a full interval.
	s.runAll(ctx)

	ticker := time.NewTicker(cfg.tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			logger.Info().Msg("shutdown signal received")
			return
		case <-ticker.C:
			s.runAll(ctx)
		}
	}
}

func loadConfig() (config, error) {
	cfg := config{
		tickInterval:         30 * time.Second,
		classCUnpickedAfter:  15 * time.Minute,
		autoCloseAfter:       7 * 24 * time.Hour,
		ioReviewOverdueAfter: 30 * 24 * time.Hour, // RBI IO decision window; override low for demos
		breachWarnFraction:   0.75,
		bizStartHour:         9,
		bizEndHour:           18,
		businessDays:         []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday},
		regulatoryDL:         30 * 24 * time.Hour,
	}
	tz := os.Getenv("SLA_TIMEZONE")
	if tz == "" {
		tz = "Asia/Kolkata"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return cfg, fmt.Errorf("SLA_TIMEZONE %q is not a valid IANA timezone: %w", tz, err)
	}
	cfg.loc = loc
	if v := os.Getenv("SLA_BUSINESS_START_HOUR"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 23 {
			return cfg, fmt.Errorf("SLA_BUSINESS_START_HOUR must be 0-23, got %q", v)
		}
		cfg.bizStartHour = n
	}
	if v := os.Getenv("SLA_BUSINESS_END_HOUR"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= cfg.bizStartHour || n > 24 {
			return cfg, fmt.Errorf("SLA_BUSINESS_END_HOUR must be > start hour and <= 24, got %q", v)
		}
		cfg.bizEndHour = n
	}
	if v := os.Getenv("SCHED_TICK_INTERVAL_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("SCHED_TICK_INTERVAL_SECONDS must be a positive integer, got %q", v)
		}
		cfg.tickInterval = time.Duration(n) * time.Second
	}
	if v := os.Getenv("CLASS_C_UNPICKED_MINUTES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("CLASS_C_UNPICKED_MINUTES must be a positive integer, got %q", v)
		}
		cfg.classCUnpickedAfter = time.Duration(n) * time.Minute
	}
	if v := os.Getenv("IO_REVIEW_OVERDUE_MINUTES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("IO_REVIEW_OVERDUE_MINUTES must be a positive integer, got %q", v)
		}
		cfg.ioReviewOverdueAfter = time.Duration(n) * time.Minute
	}
	if v := os.Getenv("AUTOCLOSE_AFTER_MINUTES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("AUTOCLOSE_AFTER_MINUTES must be a positive integer, got %q", v)
		}
		cfg.autoCloseAfter = time.Duration(n) * time.Minute
	}
	return cfg, nil
}

type scheduler struct {
	pool   *pgxpool.Pool
	logger *zerolog.Logger
	cfg    config
	cal    *bizcal.Calendar // refreshed (holidays reloaded) at the top of every tick
}

// refreshCalendar rebuilds the business calendar from config plus the current
// business_holidays rows. On a query error it keeps the previous calendar so a
// transient DB blip never collapses SLA timing to 24x7.
func (s *scheduler) refreshCalendar(ctx context.Context) {
	holidays, err := s.loadHolidays(ctx)
	if err != nil {
		s.logger.Warn().Err(err).Msg("holiday reload failed; keeping previous calendar")
		return
	}
	s.cal = bizcal.New(s.cfg.loc, s.cfg.bizStartHour, s.cfg.bizEndHour, s.cfg.businessDays, holidays)
}

func (s *scheduler) loadHolidays(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT to_char(holiday_date, 'YYYY-MM-DD') FROM business_holidays`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *scheduler) runAll(ctx context.Context) {
	// Reload the holiday calendar first so deadline math this tick is current.
	s.refreshCalendar(ctx)
	for _, job := range []struct {
		name string
		fn   func(context.Context) (int, error)
	}{
		{"sla_start", s.startSLAClocks},
		{"sla_pause", s.pauseClocks},
		{"sla_resume", s.resumeClocks},
		{"sla_warn", s.slaBreachWarnings},
		{"sla_breach", s.slaBreaches},
		{"class_c_unpicked", s.classCUnpicked},
		{"io_review_overdue", s.ioReviewOverdue},
		{"auto_close", s.autoClose},
	} {
		n, err := job.fn(ctx)
		if err != nil && !errors.Is(err, context.Canceled) {
			s.logger.Error().Err(err).Str("job", job.name).Msg("scheduler job failed")
			continue
		}
		if n > 0 {
			s.logger.Info().Str("job", job.name).Int("affected", n).Msg("scheduler job ran")
		}
	}
}

// startSLAClocks sets the SLA deadline columns on any active ticket that
// doesn't have one yet. The response/resolution/warn points are consumed in
// business time (holiday- and weekend-aware); sla_deadline is the regulatory
// RB-IOS deadline, a plain 24x7 calendar clock. Records sla_events('started').
func (s *scheduler) startSLAClocks(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, COALESCE(severity,'P3'), COALESCE(category,''), opened_at
		  FROM tickets
		 WHERE deleted_at IS NULL
		   AND sla_resolution_deadline IS NULL
		   AND status IN `+activeStatuses+`
		 LIMIT 500`)
	if err != nil {
		return 0, err
	}
	type cand struct {
		id       uuid.UUID
		severity string
		category string
		opened   time.Time
	}
	var cands []cand
	for rows.Next() {
		var c cand
		if err := rows.Scan(&c.id, &c.severity, &c.category, &c.opened); err != nil {
			rows.Close()
			return 0, err
		}
		cands = append(cands, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	n := 0
	for _, c := range cands {
		respMin, resMin := slaFor(c.category, c.severity)
		warnMin := int(float64(resMin) * s.cfg.breachWarnFraction)
		respDL := s.cal.AddBusinessMinutes(c.opened, respMin)
		resDL := s.cal.AddBusinessMinutes(c.opened, resMin)
		warnAt := s.cal.AddBusinessMinutes(c.opened, warnMin)
		regDL := c.opened.Add(s.cfg.regulatoryDL)
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return n, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE tickets
			   SET sla_response_deadline   = $2,
			       sla_resolution_deadline = $3,
			       sla_warn_at             = $4,
			       sla_deadline            = $5
			 WHERE id = $1 AND sla_resolution_deadline IS NULL`,
			c.id, respDL, resDL, warnAt, regDL); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO sla_events (ticket_id, event_type, reason)
			VALUES ($1, 'started', $2)`,
			c.id, fmt.Sprintf("category=%s severity=%s: resolution due %s (business time)", c.category, c.severity, resDL.UTC().Format(time.RFC3339))); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if err := tx.Commit(ctx); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// pauseClocks stops the SLA clock on tickets sitting in awaiting_customer — the
// customer is the blocker (Ops Spec §4), so the time should not count against
// us. Idempotent via the sla_paused_at IS NULL guard.
func (s *scheduler) pauseClocks(ctx context.Context) (int, error) {
	ids, err := s.selectTickets(ctx, `
		SELECT id FROM tickets
		 WHERE deleted_at IS NULL
		   AND status = 'awaiting_customer'
		   AND sla_resolution_deadline IS NOT NULL
		   AND sla_paused_at IS NULL
		 LIMIT 500`)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return n, err
		}
		ct, err := tx.Exec(ctx, `
			UPDATE tickets SET sla_paused_at = NOW()
			 WHERE id = $1 AND sla_paused_at IS NULL`, id)
		if err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if ct.RowsAffected() == 0 { // raced with another tick; skip
			_ = tx.Rollback(ctx)
			continue
		}
		const detail = "awaiting customer — SLA clock paused"
		if _, err := tx.Exec(ctx, `
			INSERT INTO sla_events (ticket_id, event_type, reason)
			VALUES ($1, 'paused', $2)`, id, detail); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		after, _ := json.Marshal(map[string]any{"sla_event": "paused"})
		tid := id
		if _, err := audit.AppendInTx(ctx, tx, audit.Event{
			Scope: "ticket", TicketID: &tid, ActorType: "system",
			ActorID: "scheduler", Action: "sla_paused", AfterState: after, Reason: detail,
		}); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if err := tx.Commit(ctx); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// resumeClocks restarts a paused clock once the ticket leaves awaiting_customer,
// pushing every deadline forward by the business minutes that elapsed while
// paused — so blocker time is never charged against the SLA.
func (s *scheduler) resumeClocks(ctx context.Context) (int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, sla_paused_at, sla_response_deadline, sla_resolution_deadline, sla_warn_at
		  FROM tickets
		 WHERE deleted_at IS NULL
		   AND sla_paused_at IS NOT NULL
		   AND status <> 'awaiting_customer'
		 LIMIT 500`)
	if err != nil {
		return 0, err
	}
	type cand struct {
		id       uuid.UUID
		pausedAt time.Time
		resp     *time.Time
		res      *time.Time
		warn     *time.Time
	}
	var cands []cand
	for rows.Next() {
		var c cand
		if err := rows.Scan(&c.id, &c.pausedAt, &c.resp, &c.res, &c.warn); err != nil {
			rows.Close()
			return 0, err
		}
		cands = append(cands, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	n := 0
	for _, c := range cands {
		now := time.Now()
		lost := s.cal.BusinessMinutesBetween(c.pausedAt, now)
		push := func(t *time.Time) *time.Time {
			if t == nil {
				return nil
			}
			v := s.cal.AddBusinessMinutes(*t, lost)
			return &v
		}
		newResp, newRes, newWarn := push(c.resp), push(c.res), push(c.warn)
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return n, err
		}
		ct, err := tx.Exec(ctx, `
			UPDATE tickets
			   SET sla_paused_at           = NULL,
			       sla_response_deadline   = $2,
			       sla_resolution_deadline = $3,
			       sla_warn_at             = $4
			 WHERE id = $1 AND sla_paused_at IS NOT NULL`,
			c.id, newResp, newRes, newWarn)
		if err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if ct.RowsAffected() == 0 { // raced with another tick; skip
			_ = tx.Rollback(ctx)
			continue
		}
		detail := fmt.Sprintf("customer responded — SLA clock resumed (+%d business min)", lost)
		if _, err := tx.Exec(ctx, `
			INSERT INTO sla_events (ticket_id, event_type, reason)
			VALUES ($1, 'resumed', $2)`, c.id, detail); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		after, _ := json.Marshal(map[string]any{"sla_event": "resumed", "business_minutes_added": lost})
		tid := c.id
		if _, err := audit.AppendInTx(ctx, tx, audit.Event{
			Scope: "ticket", TicketID: &tid, ActorType: "system",
			ActorID: "scheduler", Action: "sla_resumed", AfterState: after, Reason: detail,
		}); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if err := tx.Commit(ctx); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// slaBreachWarnings fires once when a ticket crosses breachWarnFraction of
// its resolution window: sla_events('breach_warning') + an escalation to
// supervisor. Guarded so it only fires once per ticket.
func (s *scheduler) slaBreachWarnings(ctx context.Context) (int, error) {
	ids, err := s.selectTickets(ctx, `
		SELECT t.id
		  FROM tickets t
		 WHERE t.deleted_at IS NULL
		   AND t.sla_warn_at IS NOT NULL
		   AND t.sla_paused_at IS NULL
		   AND t.status IN `+activeStatuses+`
		   AND NOW() >= t.sla_warn_at
		   AND NOW() < t.sla_resolution_deadline
		   AND NOT EXISTS (
		         SELECT 1 FROM sla_events e
		          WHERE e.ticket_id = t.id AND e.event_type = 'breach_warning')
		 LIMIT 500`)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if err := s.fireSLA(ctx, id, "breach_warning", "sla_breach_imminent",
			"supervisor", 3, "SLA 75% consumed — approaching resolution deadline"); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// slaBreaches fires when the resolution deadline passes: sla_events('breached')
// + escalation to ops_manager + status -> 'escalated'.
func (s *scheduler) slaBreaches(ctx context.Context) (int, error) {
	ids, err := s.selectTickets(ctx, `
		SELECT t.id
		  FROM tickets t
		 WHERE t.deleted_at IS NULL
		   AND t.sla_resolution_deadline IS NOT NULL
		   AND t.sla_paused_at IS NULL
		   AND NOW() >= t.sla_resolution_deadline
		   AND t.status IN `+activeStatuses+`
		   AND NOT EXISTS (
		         SELECT 1 FROM sla_events e
		          WHERE e.ticket_id = t.id AND e.event_type = 'breached')
		 LIMIT 500`)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if err := s.fireSLA(ctx, id, "breached", "sla_breach",
			"ops_manager", 4, "SLA resolution deadline breached"); err != nil {
			return n, err
		}
		// Count the breach and escalate the ticket status (status only moves
		// from a pre-escalated state; the count always increments — guarded
		// once per ticket by the NOT EXISTS('breached') filter above).
		if _, err := s.pool.Exec(ctx, `
			UPDATE tickets
			   SET sla_breach_count = sla_breach_count + 1,
			       status = CASE
			           WHEN status IN ('open','triaged','assigned','in_review','awaiting_third_party')
			           THEN 'escalated' ELSE status END
			 WHERE id = $1`, id); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// fireSLA writes the sla_events row, an escalation row, and an audit event
// in one tx. classFor* role/level/reason are passed in by the caller.
func (s *scheduler) fireSLA(
	ctx context.Context, ticketID uuid.UUID,
	slaEvent, reason, toRole string, level int, detail string,
) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO sla_events (ticket_id, event_type, reason)
		VALUES ($1, $2, $3)`, ticketID, slaEvent, detail); err != nil {
		return err
	}
	// Escalation guarded against duplicates by reason. Done as a pre-check
	// plus a plain INSERT (an INSERT...SELECT...WHERE NOT EXISTS reuses a
	// param in two positions and trips Postgres type deduction).
	var exists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM escalations WHERE ticket_id = $1 AND reason = $2)`,
		ticketID, reason).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := tx.Exec(ctx, `
			INSERT INTO escalations (ticket_id, escalation_to_role, reason, reason_detail, escalation_level)
			VALUES ($1, $2, $3, $4, $5)`,
			ticketID, toRole, reason, detail, level); err != nil {
			return err
		}
	}
	after, _ := json.Marshal(map[string]any{
		"sla_event": slaEvent, "reason": reason, "to_role": toRole, "level": level,
	})
	tid := ticketID
	if _, err := audit.AppendInTx(ctx, tx, audit.Event{
		Scope: "ticket", TicketID: &tid, ActorType: "system",
		ActorID: "scheduler", Action: "sla_" + slaEvent, AfterState: after, Reason: detail,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// classCUnpicked escalates Class-C tickets left unassigned past the window.
func (s *scheduler) classCUnpicked(ctx context.Context) (int, error) {
	cutoff := time.Now().Add(-s.cfg.classCUnpickedAfter)
	ids, err := s.selectTickets(ctx, `
		SELECT t.id
		  FROM tickets t
		  JOIN complaint_categories cc ON cc.id = t.category_id
		 WHERE t.deleted_at IS NULL
		   AND cc.resolution_class = 'C'
		   AND t.assigned_to IS NULL
		   AND t.status IN ('open','triaged','assigned','escalated')
		   AND t.opened_at < $1
		   AND NOT EXISTS (
		         SELECT 1 FROM escalations e
		          WHERE e.ticket_id = t.id AND e.reason = 'class_c_unpicked')
		 LIMIT 500`, cutoff)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return n, err
		}
		detail := fmt.Sprintf("Class-C ticket unassigned for over %s", s.cfg.classCUnpickedAfter)
		if _, err := tx.Exec(ctx, `
			INSERT INTO escalations (ticket_id, escalation_to_role, reason, reason_detail, escalation_level)
			VALUES ($1, 'senior_agent', 'class_c_unpicked', $2, 2)`, id, detail); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		after, _ := json.Marshal(map[string]any{"reason": "class_c_unpicked", "to_role": "senior_agent", "level": 2})
		tid := id
		if _, err := audit.AppendInTx(ctx, tx, audit.Event{
			Scope: "ticket", TicketID: &tid, ActorType: "system",
			ActorID: "scheduler", Action: "escalation_triggered", AfterState: after, Reason: detail,
		}); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if err := tx.Commit(ctx); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ioReviewOverdue escalates Internal Ombudsman reviews left undecided past the
// mandated decision window (RBI IO Directions). Fires automatically — no human
// trigger — once per review, dedup-guarded by (ticket_id, 'io_review_overdue').
func (s *scheduler) ioReviewOverdue(ctx context.Context) (int, error) {
	cutoff := time.Now().Add(-s.cfg.ioReviewOverdueAfter)
	rows, err := s.pool.Query(ctx, `
		SELECT ior.ticket_id, ior.requested_at
		  FROM internal_ombudsman_reviews ior
		 WHERE (ior.decision IS NULL OR ior.decision = 'pending')
		   AND ior.requested_at < $1
		   AND NOT EXISTS (
		         SELECT 1 FROM escalations e
		          WHERE e.ticket_id = ior.ticket_id AND e.reason = 'io_review_overdue')
		 LIMIT 500`, cutoff)
	if err != nil {
		return 0, err
	}
	type cand struct {
		id  uuid.UUID
		req time.Time
	}
	var cands []cand
	for rows.Next() {
		var c cand
		if err := rows.Scan(&c.id, &c.req); err != nil {
			rows.Close()
			return 0, err
		}
		cands = append(cands, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, c := range cands {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return n, err
		}
		detail := fmt.Sprintf(
			"Internal Ombudsman review pending since %s, past the %s decision window",
			c.req.UTC().Format(time.RFC3339), s.cfg.ioReviewOverdueAfter)
		if _, err := tx.Exec(ctx, `
			INSERT INTO escalations (ticket_id, escalation_to_role, reason, reason_detail, escalation_level)
			VALUES ($1, 'compliance', 'io_review_overdue', $2, 5)`, c.id, detail); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		after, _ := json.Marshal(map[string]any{"reason": "io_review_overdue", "to_role": "compliance", "level": 5})
		tid := c.id
		if _, err := audit.AppendInTx(ctx, tx, audit.Event{
			Scope: "ticket", TicketID: &tid, ActorType: "system",
			ActorID: "scheduler", Action: "escalation_triggered", AfterState: after, Reason: detail,
		}); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if err := tx.Commit(ctx); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// autoClose transitions resolved tickets to 'closed' once the close window
// elapses with no further inbound customer message (Ops Spec §10).
func (s *scheduler) autoClose(ctx context.Context) (int, error) {
	cutoff := time.Now().Add(-s.cfg.autoCloseAfter)
	ids, err := s.selectTickets(ctx, `
		SELECT t.id
		  FROM tickets t
		 WHERE t.deleted_at IS NULL
		   AND t.status = 'resolved'
		   AND t.resolved_at IS NOT NULL
		   AND t.resolved_at < $1
		   AND NOT EXISTS (
		         SELECT 1 FROM channel_touches ct
		          WHERE ct.ticket_id = t.id
		            AND ct.direction = 'in'
		            AND ct.received_at > t.resolved_at)
		 LIMIT 500`, cutoff)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return n, err
		}
		// Four-eyes gate: a pending co-sign (e.g. close_without_reply) holds the
		// auto-close, same as the manual/dispatch resolve paths. RowsAffected==0
		// means either already closed or held — skip without emitting a close.
		ct, err := tx.Exec(ctx, `
			UPDATE tickets SET status = 'closed', closed_at = NOW()
			 WHERE id = $1 AND status = 'resolved'
			   AND NOT EXISTS (SELECT 1 FROM four_eyes_requests f
			                    WHERE f.ticket_id = $1 AND f.status = 'pending')`, id)
		if err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if ct.RowsAffected() == 0 {
			_ = tx.Rollback(ctx)
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO sla_events (ticket_id, event_type, reason)
			VALUES ($1, 'closed', 'auto-closed after resolution window')`, id); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		detail := fmt.Sprintf("auto-closed: resolved with no customer reply for %s", s.cfg.autoCloseAfter)
		after, _ := json.Marshal(map[string]any{"status": "closed"})
		tid := id
		if _, err := audit.AppendInTx(ctx, tx, audit.Event{
			Scope: "ticket", TicketID: &tid, ActorType: "system",
			ActorID: "scheduler", Action: "ticket_auto_closed", AfterState: after, Reason: detail,
		}); err != nil {
			_ = tx.Rollback(ctx)
			return n, err
		}
		if err := tx.Commit(ctx); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// selectTickets runs a query returning a single uuid column and collects ids.
func (s *scheduler) selectTickets(ctx context.Context, query string, args ...any) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if errors.Is(rows.Err(), pgx.ErrNoRows) {
		return ids, nil
	}
	return ids, rows.Err()
}
