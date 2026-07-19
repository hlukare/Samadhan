package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// Agent-workspace operations: list agents + availability, reassign/transfer a
// ticket, claim-next from a queue, and set one's own presence. All reuse the
// existing ticket_assignments / agent_presence tables and the audit chain.

// callerUserID resolves the authenticated caller to their own users.id.
// Thin alias for resolveActorUserID (matches by email or username) — kept for
// readability at the assignment call sites. Returns "" when no active match.
func callerUserID(ctx context.Context, pool *pgxpool.Pool, u *auth.User) string {
	return resolveActorUserID(ctx, pool, u)
}

// agentCanAccessTicket enforces queue scoping: an agent may act on a ticket
// only when it sits in one of their queues (or is assigned to them, or is not
// yet routed to any queue). Supervisor/compliance are oversight roles and act
// across all queues. Returns true for a ticket that doesn't exist so the
// handler's own lookup produces the right 404 rather than masking it as a 403.
func agentCanAccessTicket(ctx context.Context, pool *pgxpool.Pool, u *auth.User, ticketID string) bool {
	if u.HasAnyRole(pii.RoleSupervisor, pii.RoleCompliance) {
		return true
	}
	uid := resolveActorUserID(ctx, pool, u)
	if uid == "" {
		return false
	}
	var allowed bool
	if err := pool.QueryRow(ctx, `
		SELECT NOT EXISTS (
		    SELECT 1 FROM tickets t
		     WHERE t.id = $1::uuid
		       AND t.assigned_to IS DISTINCT FROM $2::uuid
		       AND t.assigned_queue_id IS NOT NULL
		       AND NOT EXISTS (
		           SELECT 1 FROM queue_memberships m
		            WHERE m.user_id = $2::uuid AND m.queue_id = t.assigned_queue_id))`,
		ticketID, uid).Scan(&allowed); err != nil {
		return false
	}
	return allowed
}

// requireTicketQueueScope wraps a ticket-scoped handler ({id} = ticket id) and
// rejects agents acting outside their queues. Runs after auth middleware, so
// the user is already in context; a nil user falls through to the handler's
// own 401.
func requireTicketQueueScope(pool *pgxpool.Pool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u := auth.FromContext(r.Context()); u != nil &&
			!agentCanAccessTicket(r.Context(), pool, u, r.PathValue("id")) {
			httpx.WriteError(w, http.StatusForbidden, "out_of_queue_scope",
				"ticket is not in one of your queues")
			return
		}
		next(w, r)
	}
}

// ----- GET /v1/agents ------------------------------------------------------

type agentRow struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Presence    string `json:"presence"`
	Capacity    int    `json:"capacity"`
	Workload    int    `json:"workload"`
}

// handleListAgents lists active agents with self-set presence and live
// workload (open assigned tickets). Powers the reassign dropdown + the queues
// availability board. Gated to supervisor / compliance / admin.
func handleListAgents(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if !user.HasAnyRole(pii.RoleSupervisor, pii.RoleCompliance, pii.RoleAdmin) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		rows, err := pool.Query(ctx, `
			SELECT u.id::text,
			       u.username,
			       COALESCE(NULLIF(u.display_name, ''), u.username) AS display_name,
			       COALESCE(p.status, 'offline') AS presence,
			       COALESCE(p.capacity, 5) AS capacity,
			       (SELECT count(*) FROM tickets t
			         WHERE t.assigned_to = u.id
			           AND t.deleted_at IS NULL
			           AND t.status NOT IN ('resolved','closed','withdrawn','rejected','merged')) AS workload
			  FROM users u
			  JOIN user_roles ur ON ur.user_id = u.id
			  JOIN roles r       ON r.id = ur.role_id AND r.name = 'agent'
			  LEFT JOIN agent_presence p ON p.user_id = u.id
			 WHERE u.status = 'active'
			 ORDER BY display_name`)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("list agents")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		agents := make([]agentRow, 0)
		for rows.Next() {
			var a agentRow
			if err := rows.Scan(&a.ID, &a.Username, &a.DisplayName, &a.Presence, &a.Capacity, &a.Workload); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			agents = append(agents, a)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"agents": agents})
	}
}

// ----- GET /v1/queues ------------------------------------------------------

type queueRow struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Scope     string  `json:"scope"`
	Branch    *string `json:"branch_code"`
	Depth     int     `json:"depth"`      // unassigned, claimable
	OpenTotal int     `json:"open_total"` // all non-terminal in the queue
}

// handleListQueues lists active queues with their claimable depth (unassigned
// open tickets) and total open load. Powers the queues board + claim-next.
// Any authenticated staff member.
func handleListQueues(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if auth.FromContext(ctx) == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		rows, err := pool.Query(ctx, `
			SELECT q.id::text, q.name, q.scope, b.code,
			       (SELECT count(*) FROM tickets t
			         WHERE t.assigned_queue_id = q.id
			           AND t.assigned_to IS NULL
			           AND t.deleted_at IS NULL
			           AND t.status IN ('open','triaged','assigned','escalated')) AS depth,
			       (SELECT count(*) FROM tickets t
			         WHERE t.assigned_queue_id = q.id
			           AND t.deleted_at IS NULL
			           AND t.status NOT IN ('resolved','closed','withdrawn','rejected','merged')) AS open_total
			  FROM agent_queues q
			  LEFT JOIN branches b ON b.id = q.branch_id
			 WHERE q.active = TRUE
			 ORDER BY depth DESC, q.name`)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("list queues")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		queues := make([]queueRow, 0)
		for rows.Next() {
			var q queueRow
			if err := rows.Scan(&q.ID, &q.Name, &q.Scope, &q.Branch, &q.Depth, &q.OpenTotal); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			queues = append(queues, q)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"queues": queues})
	}
}

// ----- POST /v1/tickets/{id}/reassign --------------------------------------

type reassignRequest struct {
	AgentID string `json:"agent_id"`
	Reason  string `json:"reason,omitempty"`
}

// handleReassign moves a ticket to another agent: releases the current
// ticket_assignments row, opens a new one (reason reassignment_manual), and
// updates the denormalised tickets.assigned_to. Gated to supervisor /
// compliance / admin. Audit-chained.
func handleReassign(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if !user.HasAnyRole(pii.RoleSupervisor, pii.RoleCompliance, pii.RoleAdmin) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		ticketID := r.PathValue("id")
		var body reassignRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		tid, err := parseUUID(ticketID)
		if err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_ticket_id", "")
			return
		}
		agentID := strings.TrimSpace(body.AgentID)
		if _, err := parseUUID(agentID); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_agent_id", "agent_id must be a uuid")
			return
		}

		// Target must be an active agent.
		var agentName string
		if err := pool.QueryRow(ctx, `
			SELECT COALESCE(NULLIF(u.display_name, ''), u.username)
			  FROM users u
			  JOIN user_roles ur ON ur.user_id = u.id
			  JOIN roles r       ON r.id = ur.role_id AND r.name = 'agent'
			 WHERE u.id = $1 AND u.status = 'active'`, agentID).Scan(&agentName); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.WriteError(w, http.StatusBadRequest, "invalid_agent", "target is not an active agent")
				return
			}
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		var prevAssigned *string
		var queueID *string
		var curStatus string
		if err := pool.QueryRow(ctx,
			`SELECT assigned_to::text, assigned_queue_id::text, status FROM tickets WHERE id = $1 AND deleted_at IS NULL`,
			ticketID).Scan(&prevAssigned, &queueID, &curStatus); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.WriteError(w, http.StatusNotFound, "ticket_not_found", "")
				return
			}
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		// A terminal ticket has no owner to reassign — claim-next filters these
		// out, so reassign must too (was an unguarded asymmetry).
		switch curStatus {
		case "resolved", "closed", "merged", "withdrawn", "rejected":
			httpx.WriteError(w, http.StatusConflict, "ticket_terminal",
				"cannot reassign a "+curStatus+" ticket")
			return
		}

		actor := callerUserID(ctx, pool, user)
		tx, err := pool.Begin(ctx)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		if _, err := tx.Exec(ctx,
			`UPDATE ticket_assignments SET released_at = NOW()
			  WHERE ticket_id = $1 AND released_at IS NULL`, ticketID); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO ticket_assignments (ticket_id, user_id, queue_id, assigned_by, reason)
			VALUES ($1, $2, $3, $4, 'reassignment_manual')`,
			ticketID, agentID, queueID, nullUUID(actor)); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if _, err := tx.Exec(ctx,
			`UPDATE tickets SET assigned_to = $2, assigned_at = NOW(), updated_at = NOW() WHERE id = $1`,
			ticketID, agentID); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		reason := strings.TrimSpace(body.Reason)
		if reason == "" {
			reason = "manual reassignment by " + user.Username
		}
		before, _ := json.Marshal(map[string]any{"assigned_to": prevAssigned})
		after, _ := json.Marshal(map[string]any{"assigned_to": agentID})
		if _, err := audit.AppendInTx(ctx, tx, audit.Event{
			Scope: "ticket", TicketID: tid, ActorType: pii.HighestRole(user.Roles),
			ActorID: actor, Action: "ticket_reassigned",
			BeforeState: before, AfterState: after, Reason: reason,
		}); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		log.FromContext(ctx).Info().
			Str("ticket_id", ticketID).Str("to_agent", agentID).Str("by", user.Username).
			Msg("ticket reassigned")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"ticket_id": ticketID, "assigned_to": agentID, "assigned_to_name": agentName,
		})
	}
}

// ----- POST /v1/queues/{queue_id}/claim-next -------------------------------

// handleClaimNext lets an agent pull the oldest unassigned ticket from a queue
// (FOR UPDATE SKIP LOCKED so concurrent claims never collide). Gated to agent /
// supervisor. Reuses ticket_assignments (reason initial_assignment).
func handleClaimNext(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if !user.HasAnyRole(pii.RoleAgent, pii.RoleSupervisor) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		queueID := r.PathValue("queue_id")
		if _, err := parseUUID(queueID); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_queue_id", "")
			return
		}
		actor := callerUserID(ctx, pool, user)
		if actor == "" {
			httpx.WriteError(w, http.StatusBadRequest, "unknown_user", "caller is not a seeded user")
			return
		}

		tx, err := pool.Begin(ctx)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		var claimedID, ticketNo string
		err = tx.QueryRow(ctx, `
			SELECT id::text, ticket_no FROM tickets
			 WHERE assigned_queue_id = $1
			   AND assigned_to IS NULL
			   AND deleted_at IS NULL
			   AND status IN ('open','triaged','assigned','escalated')
			 ORDER BY severity ASC NULLS LAST, opened_at ASC
			 LIMIT 1
			 FOR UPDATE SKIP LOCKED`, queueID).Scan(&claimedID, &ticketNo)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "queue_empty", "no unassigned tickets in this queue")
			return
		}
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO ticket_assignments (ticket_id, user_id, queue_id, assigned_by, reason)
			VALUES ($1, $2, $3, $2, 'initial_assignment')`,
			claimedID, actor, queueID); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if _, err := tx.Exec(ctx,
			`UPDATE tickets SET assigned_to = $2, assigned_at = NOW(), updated_at = NOW() WHERE id = $1`,
			claimedID, actor); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		ctid, _ := parseUUID(claimedID)
		after, _ := json.Marshal(map[string]any{"assigned_to": actor, "via": "claim_next"})
		if _, err := audit.AppendInTx(ctx, tx, audit.Event{
			Scope: "ticket", TicketID: ctid, ActorType: pii.HighestRole(user.Roles),
			ActorID: actor, Action: "ticket_claimed", AfterState: after,
			Reason: "claimed from queue by " + user.Username,
		}); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		log.FromContext(ctx).Info().
			Str("ticket_id", claimedID).Str("queue_id", queueID).Str("by", user.Username).
			Msg("ticket claimed")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"ticket_id": claimedID, "ticket_no": ticketNo,
		})
	}
}

// ----- POST /v1/me/presence ------------------------------------------------

type presenceRequest struct {
	Status   string `json:"status"`
	Capacity *int   `json:"capacity,omitempty"`
}

var presenceStatuses = map[string]bool{
	"available": true, "busy": true, "away": true, "offline": true,
}

// handleSetPresence upserts the caller's availability. Any staff role.
func handleSetPresence(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		var body presenceRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		status := strings.TrimSpace(body.Status)
		if !presenceStatuses[status] {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_status",
				"status must be one of: available, busy, away, offline")
			return
		}
		capacity := 5
		if body.Capacity != nil {
			if *body.Capacity < 0 {
				httpx.WriteError(w, http.StatusBadRequest, "invalid_capacity", "capacity must be >= 0")
				return
			}
			capacity = *body.Capacity
		}
		actor := callerUserID(ctx, pool, user)
		if actor == "" {
			httpx.WriteError(w, http.StatusBadRequest, "unknown_user", "caller is not a seeded user")
			return
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO agent_presence (user_id, status, capacity, status_changed_at, updated_at)
			VALUES ($1, $2, $3, NOW(), NOW())
			ON CONFLICT (user_id) DO UPDATE
			   SET status = EXCLUDED.status,
			       capacity = EXCLUDED.capacity,
			       status_changed_at = NOW(),
			       updated_at = NOW()`,
			actor, status, capacity); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("set presence")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": status, "capacity": capacity})
	}
}
