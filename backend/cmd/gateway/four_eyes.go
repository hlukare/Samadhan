package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// Allowed 4-eyes action types (mirror the four_eyes_requests CHECK).
var fourEyesActions = map[string]bool{
	"manual_merge_override":        true,
	"close_without_reply":          true,
	"audit_redaction_edit":         true,
	"large_refund":                 true,
	"class_b_auto_send_borderline": true,
	"bulk_group_reply":             true, // group-scoped (incident_id, not ticket_id)
}

type fourEyesCreateRequest struct {
	ActionType string         `json:"action_type"`
	Detail     string         `json:"detail,omitempty"`
	Amount     *float64       `json:"amount,omitempty"`
	Payload    map[string]any `json:"payload,omitempty"`
}

// handleCreateFourEyes — the MAKER raises a co-sign request (Ops Spec §8
// 4-eyes). Auth: agent / supervisor / compliance.
func handleCreateFourEyes(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if !user.HasAnyRole(pii.RoleAgent, pii.RoleSupervisor, pii.RoleCompliance) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		ticketID := r.PathValue("id")
		var body fourEyesCreateRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		if !fourEyesActions[body.ActionType] {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_action_type",
				"action_type must be one of: manual_merge_override, close_without_reply, audit_redaction_edit, large_refund, class_b_auto_send_borderline")
			return
		}
		makerID := resolveActorUserID(ctx, pool, user)
		if makerID == "" {
			httpx.WriteError(w, http.StatusInternalServerError, "no_actor_user", "")
			return
		}
		payload := body.Payload
		if payload == nil {
			payload = map[string]any{}
		}
		if body.Detail != "" {
			payload["detail"] = body.Detail
		}
		if body.Amount != nil {
			payload["amount"] = *body.Amount
		}
		payloadJSON, _ := json.Marshal(payload)

		var id string
		if err := pool.QueryRow(ctx, `
			INSERT INTO four_eyes_requests (ticket_id, action_type, action_payload, requested_by)
			VALUES ($1, $2, $3::jsonb, $4)
			RETURNING id::text`,
			ticketID, body.ActionType, string(payloadJSON), makerID,
		).Scan(&id); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("create four-eyes")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		tid, _ := parseUUID(ticketID)
		auditFour(ctx, pool, tid, pii.HighestRole(user.Roles), makerID,
			"four_eyes_requested", payloadJSON, "maker raised "+body.ActionType)
		log.FromContext(ctx).Info().Str("ticket_id", ticketID).Str("action", body.ActionType).
			Str("by", user.Username).Msg("four-eyes requested")
		httpx.WriteJSON(w, http.StatusCreated, map[string]any{"id": id, "status": "pending"})
	}
}

type fourEyesRow struct {
	ID          string          `json:"id"`
	TicketID    string          `json:"ticket_id"`
	TicketNo    string          `json:"ticket_no"`
	IncidentID  string          `json:"incident_id"`
	ActionType  string          `json:"action_type"`
	Payload     json.RawMessage `json:"action_payload"`
	RequestedBy string          `json:"requested_by"`
	Status      string          `json:"status"`
	RequestedAt string          `json:"requested_at"`
}

// handleListFourEyes — the CHECKER queue. Auth: supervisor / compliance.
func handleListFourEyes(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil || !user.HasAnyRole(pii.RoleSupervisor, pii.RoleCompliance) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		status := strings.TrimSpace(r.URL.Query().Get("status"))
		if status == "" {
			status = "pending"
		}
		// LEFT JOIN tickets so group-scoped (bulk_group_reply) requests, which
		// carry incident_id and a NULL ticket_id, still appear in the queue.
		rows, err := pool.Query(ctx, `
			SELECT f.id::text, COALESCE(f.ticket_id::text,''), COALESCE(t.ticket_no,''),
			       COALESCE(f.incident_id::text,''), f.action_type,
			       f.action_payload, COALESCE(u.username, f.requested_by::text),
			       f.status, f.requested_at::text
			  FROM four_eyes_requests f
			  LEFT JOIN tickets t ON t.id = f.ticket_id
			  LEFT JOIN users u ON u.id = f.requested_by
			 WHERE f.status = $1
			 ORDER BY f.requested_at DESC
			 LIMIT 100`, status)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("list four-eyes")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		out := make([]fourEyesRow, 0)
		for rows.Next() {
			var f fourEyesRow
			if err := rows.Scan(&f.ID, &f.TicketID, &f.TicketNo, &f.IncidentID, &f.ActionType,
				&f.Payload, &f.RequestedBy, &f.Status, &f.RequestedAt); err != nil {
				continue
			}
			out = append(out, f)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"requests": out, "count": len(out)})
	}
}

type fourEyesDecisionRequest struct {
	Decision string `json:"decision"` // approve | deny
	Note     string `json:"note,omitempty"`
}

// handleDecideFourEyes — the CHECKER approves/denies. Enforces the 4-eyes
// principle: the approver must differ from the requester. Auth: supervisor /
// compliance.
func handleDecideFourEyes(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil || !user.HasAnyRole(pii.RoleSupervisor, pii.RoleCompliance) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		reqID := r.PathValue("id")
		var body fourEyesDecisionRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		next := strings.TrimSpace(body.Decision)
		if next != "approve" && next != "deny" {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_decision", "decision must be approve or deny")
			return
		}
		approverID := resolveActorUserID(ctx, pool, user)
		newStatus := "approved"
		if next == "deny" {
			newStatus = "denied"
		}

		// 4-eyes: approver must not be the requester; only pending may decide.
		tag, err := pool.Exec(ctx, `
			UPDATE four_eyes_requests
			   SET status = $2, approver_id = $3, approved_at = NOW(), note = $4
			 WHERE id = $1 AND status = 'pending' AND requested_by <> $3`,
			reqID, newStatus, approverID, strings.TrimSpace(body.Note))
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("decide four-eyes")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if tag.RowsAffected() == 0 {
			httpx.WriteError(w, http.StatusConflict, "not_decidable",
				"request is not pending, or you are the maker (4-eyes requires a different approver)")
			return
		}

		var ticketID, actionType string
		_ = pool.QueryRow(ctx, `SELECT COALESCE(ticket_id::text,''), action_type FROM four_eyes_requests WHERE id=$1`, reqID).
			Scan(&ticketID, &actionType)
		tid, _ := parseUUID(ticketID) // nil for a group-scoped request
		after, _ := json.Marshal(map[string]any{"decision": newStatus, "action_type": actionType})
		auditFour(ctx, pool, tid, pii.HighestRole(user.Roles), approverID,
			"four_eyes_"+newStatus, after, "checker "+next+"d "+actionType)
		log.FromContext(ctx).Info().Str("request_id", reqID).Str("decision", newStatus).
			Str("by", user.Username).Msg("four-eyes decided")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": reqID, "status": newStatus})
	}
}

// hasPendingFourEyes reports whether an unresolved co-sign request exists for
// the ticket. While one is pending the ticket must not be resolved or closed
// (Ops Spec §8 maker-checker — a gated action cannot commit before a second
// pair of eyes approves or denies the request).
func hasPendingFourEyes(ctx context.Context, pool *pgxpool.Pool, ticketID string) (bool, error) {
	var pending bool
	err := pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM four_eyes_requests WHERE ticket_id = $1 AND status = 'pending')`,
		ticketID).Scan(&pending)
	return pending, err
}

// blockIfFourEyesPending writes the standard response and returns true when the
// ticket has a pending co-sign — every resolve path calls this before
// committing a resolution. ponytail: any pending request blocks resolution; we
// don't match the request's action_type to the specific resolve path (a single
// concurrent co-sign is the norm).
func blockIfFourEyesPending(ctx context.Context, pool *pgxpool.Pool, w http.ResponseWriter, ticketID string) bool {
	pending, err := hasPendingFourEyes(ctx, pool, ticketID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
		return true
	}
	if pending {
		httpx.WriteError(w, http.StatusConflict, "four_eyes_pending",
			"a 4-eyes co-sign is pending on this ticket — it cannot be resolved or closed until a supervisor approves or denies the request")
		return true
	}
	return false
}

func auditFour(ctx context.Context, pool *pgxpool.Pool, tid *uuid.UUID, role, actorID, action string, after json.RawMessage, reason string) {
	// audit_events requires a ticket_id for scope='ticket'; a group-scoped
	// (bulk_group_reply) request has none, so it is logged under scope 'system'.
	scope := "ticket"
	if tid == nil {
		scope = "system"
	}
	if _, err := audit.Append(ctx, pool, audit.Event{
		Scope: scope, TicketID: tid, ActorType: role, ActorID: actorID,
		Action: action, AfterState: after, Reason: reason,
	}); err != nil {
		log.FromContext(ctx).Warn().Err(err).Msg("audit four-eyes (non-fatal)")
	}
}

// hasPendingGroupFourEyes reports whether an unresolved bulk_group_reply co-sign
// exists for an incident (group). The group bulk-resolve must not dispatch while
// one is pending (and requires an approved one — see incident_resolve.go).
func hasPendingGroupFourEyes(ctx context.Context, pool *pgxpool.Pool, incidentID uuid.UUID) (bool, error) {
	var pending bool
	err := pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM four_eyes_requests
		   WHERE incident_id = $1 AND action_type = 'bulk_group_reply' AND status = 'pending')`,
		incidentID).Scan(&pending)
	return pending, err
}

type groupFourEyesRequest struct {
	Detail     string   `json:"detail,omitempty"`
	TicketIDs  []string `json:"ticket_ids,omitempty"`
	TemplateID string   `json:"template_id,omitempty"`
	// Approve self-co-signs in one step (supervisor/compliance only) so a single
	// operator can authorise a group bulk-send in a single-user setting; the
	// maker == checker is recorded honestly in the audit trail.
	Approve bool `json:"approve,omitempty"`
}

// handleCreateGroupFourEyes — the MAKER raises a bulk_group_reply co-sign for an
// incident (a group bulk-resolve). The CHECKER approves via the shared
// POST /v1/four-eyes/{id}/decision. Auth: agent / supervisor / compliance.
func handleCreateGroupFourEyes(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := auth.FromContext(ctx)
		if user == nil || !user.HasAnyRole(pii.RoleAgent, pii.RoleSupervisor, pii.RoleCompliance) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		incidentID := r.PathValue("id")
		if _, err := parseUUID(incidentID); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_incident_id", "")
			return
		}
		var body groupFourEyesRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		makerID := resolveActorUserID(ctx, pool, user)
		if makerID == "" {
			httpx.WriteError(w, http.StatusInternalServerError, "no_actor_user", "")
			return
		}
		payload := map[string]any{"incident_id": incidentID}
		if body.Detail != "" {
			payload["detail"] = body.Detail
		}
		if len(body.TicketIDs) > 0 {
			payload["ticket_ids"] = body.TicketIDs
		}
		if body.TemplateID != "" {
			payload["template_id"] = body.TemplateID
		}
		payloadJSON, _ := json.Marshal(payload)

		// Self-co-sign: a supervisor/compliance maker may approve their own group
		// co-sign in one step. The row is inserted already 'approved' (approver ==
		// requester) so no pending request is left to block the resolve gate.
		selfApprove := body.Approve && user.HasAnyRole(pii.RoleSupervisor, pii.RoleCompliance)
		status := "pending"
		insertSQL := `
			INSERT INTO four_eyes_requests (incident_id, action_type, action_payload, requested_by)
			VALUES ($1, 'bulk_group_reply', $2::jsonb, $3)
			RETURNING id::text`
		if selfApprove {
			status = "approved"
			insertSQL = `
				INSERT INTO four_eyes_requests (incident_id, action_type, action_payload, requested_by, status, approver_id, approved_at)
				VALUES ($1, 'bulk_group_reply', $2::jsonb, $3, 'approved', $3, NOW())
				RETURNING id::text`
		}

		var id string
		if err := pool.QueryRow(ctx, insertSQL, incidentID, string(payloadJSON), makerID).Scan(&id); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("create group four-eyes")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		auditFour(ctx, pool, nil, pii.HighestRole(user.Roles), makerID,
			"four_eyes_requested", payloadJSON, "maker raised bulk_group_reply for incident "+incidentID)
		if selfApprove {
			after, _ := json.Marshal(map[string]any{"decision": "approved", "action_type": "bulk_group_reply", "self_cosign": true})
			auditFour(ctx, pool, nil, pii.HighestRole(user.Roles), makerID,
				"four_eyes_approved", after, "self co-signed bulk_group_reply for incident "+incidentID)
		}
		log.FromContext(ctx).Info().Str("incident_id", incidentID).Str("by", user.Username).
			Str("status", status).Msg("group four-eyes requested")
		httpx.WriteJSON(w, http.StatusCreated, map[string]any{"id": id, "status": status})
	}
}
