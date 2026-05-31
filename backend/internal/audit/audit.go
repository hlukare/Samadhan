// Package audit appends events to the SHA-256 hash-chained audit_events
// table. The table itself is append-only (UPDATE/DELETE blocked by trigger);
// this package owns the small piece of business logic that makes the chain
// useful: serialise appends, compute the next hash, link to the previous one.
//
// Append flow (Ops Spec §11.4):
//
//  1. Acquire a transaction-scoped advisory lock so only one writer extends
//     the chain at a time.
//  2. SELECT the previous this_hash (64 zeros if the chain is empty).
//  3. Compute this_hash = SHA-256 over a canonical byte representation of
//     (prev_hash || scope || actor_type || actor_id || action || ticket_id
//      || before_state || after_state || at).
//  4. INSERT the row and return its id + the computed hash.
//
// Callers may pass either a *pgxpool.Pool (auto-opens a tx) or an existing
// pgx.Tx (when the audit append is part of a larger atomic operation such
// as the M6 redaction-job sweep).
package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// chainLockKey is a fixed advisory-lock key that serialises chain appends.
// The value is arbitrary but must match across every writer — pick a digit
// unlikely to clash with anything else in the codebase.
const chainLockKey int64 = 0x534D44_4E_41554454 // "SMDNAUDT"

// GenesisPrevHash is the 64-character all-zero string used as prev_hash of
// the first event in the chain.
const GenesisPrevHash = "0000000000000000000000000000000000000000000000000000000000000000"

// Event is the input to Append. Mirrors the audit_events table; this_hash
// and id are computed and returned, not provided.
type Event struct {
	Scope       string          // 'ticket' | 'system' | 'auth' | 'config' | 'ai_decision'
	TicketID    *uuid.UUID      // required when scope='ticket'
	ActorType   string          // 'ai' | 'agent' | 'supervisor' | 'compliance' | 'admin' | 'system' | 'customer'
	ActorID     string          // user_id UUID, service name, or empty
	Action      string          // documented action verb, e.g. 'pii_redaction'
	BeforeState json.RawMessage // nullable — pass nil to omit
	AfterState  json.RawMessage // nullable — pass nil to omit
	IPAddress   string          // optional, INET-parseable
	UserAgent   string          // optional
	Reason      string          // required for override-style actions
}

// AppendResult is what callers get back: the new row's id and computed hash.
type AppendResult struct {
	ID       uuid.UUID
	ThisHash string
}

// AppendInTx writes a single event using an already-open transaction. The
// caller is responsible for committing or rolling back. Use this when the
// append must be atomic with surrounding work (e.g. the redaction sweep).
func AppendInTx(ctx context.Context, tx pgx.Tx, ev Event) (AppendResult, error) {
	if err := validate(ev); err != nil {
		return AppendResult{}, err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, chainLockKey); err != nil {
		return AppendResult{}, fmt.Errorf("acquire chain lock: %w", err)
	}

	prevHash := GenesisPrevHash
	err := tx.QueryRow(ctx,
		`SELECT this_hash FROM audit_events ORDER BY at DESC, id DESC LIMIT 1`,
	).Scan(&prevHash)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return AppendResult{}, fmt.Errorf("read prev_hash: %w", err)
	}

	now := time.Now().UTC()
	thisHash := computeHash(prevHash, ev, now)

	var id uuid.UUID
	insertErr := tx.QueryRow(ctx, `
		INSERT INTO audit_events (
		    ticket_id, scope, actor_type, actor_id, action,
		    before_state, after_state, ip_address, user_agent, reason,
		    this_hash, prev_hash, at
		) VALUES ($1, $2, $3, NULLIF($4, ''), $5,
		          $6, $7, NULLIF($8, '')::inet, NULLIF($9, ''), NULLIF($10, ''),
		          $11, $12, $13)
		RETURNING id`,
		ev.TicketID, ev.Scope, ev.ActorType, ev.ActorID, ev.Action,
		ev.BeforeState, ev.AfterState, ev.IPAddress, ev.UserAgent, ev.Reason,
		thisHash, prevHash, now,
	).Scan(&id)
	if insertErr != nil {
		return AppendResult{}, fmt.Errorf("insert audit_event: %w", insertErr)
	}
	return AppendResult{ID: id, ThisHash: thisHash}, nil
}

// Append opens its own transaction, writes one event, commits. Use this when
// the audit append stands alone (e.g. the gateway erasure-request endpoint).
func Append(ctx context.Context, pool *pgxpool.Pool, ev Event) (AppendResult, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return AppendResult{}, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	res, err := AppendInTx(ctx, tx, ev)
	if err != nil {
		return AppendResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AppendResult{}, fmt.Errorf("commit: %w", err)
	}
	return res, nil
}

// validate rejects events that the audit_events check constraints would
// reject anyway — better to surface the error from this package than from
// pgx with a generic constraint name.
func validate(ev Event) error {
	switch ev.Scope {
	case "ticket", "system", "auth", "config", "ai_decision":
	default:
		return fmt.Errorf("audit: invalid scope %q", ev.Scope)
	}
	if ev.Scope == "ticket" && ev.TicketID == nil {
		return errors.New("audit: ticket-scoped event requires TicketID")
	}
	if ev.Action == "" {
		return errors.New("audit: action is required")
	}
	switch ev.ActorType {
	case "ai", "agent", "supervisor", "compliance", "admin", "system", "customer":
	default:
		return fmt.Errorf("audit: invalid actor_type %q", ev.ActorType)
	}
	return nil
}

// computeHash builds a canonical hash input from the event. Field order is
// fixed; a single null separator (0x1F, the Unit Separator) delimits fields
// so different (concatenated) inputs can't collide.
func computeHash(prevHash string, ev Event, at time.Time) string {
	const sep = "\x1f"
	ticketIDStr := ""
	if ev.TicketID != nil {
		ticketIDStr = ev.TicketID.String()
	}
	buf := prevHash + sep +
		ev.Scope + sep +
		ev.ActorType + sep +
		ev.ActorID + sep +
		ev.Action + sep +
		ticketIDStr + sep +
		string(ev.BeforeState) + sep +
		string(ev.AfterState) + sep +
		at.Format(time.RFC3339Nano)
	sum := sha256.Sum256([]byte(buf))
	return hex.EncodeToString(sum[:])
}
