package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// nullIfEmpty returns nil for an empty string so a SQL COALESCE/param treats
// it as NULL rather than the empty literal.
func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

// nullUUID returns nil for an empty/invalid uuid string so the column stays
// NULL instead of erroring on cast.
func nullUUID(s string) any {
	if _, err := uuid.Parse(strings.TrimSpace(s)); err != nil {
		return nil
	}
	return strings.TrimSpace(s)
}

// parseUUID returns a *uuid.UUID (nil on parse failure) for audit TicketID.
func parseUUID(s string) (*uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(s))
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// resolveActorUserID maps the authenticated caller to a seeded users.id by
// role name (the dispatcher needs a real UUID for sent_by_agent). Returns ""
// when no match — callers decide how to handle that.
func resolveActorUserID(ctx context.Context, pool *pgxpool.Pool, u *auth.User) string {
	var id string
	if err := pool.QueryRow(ctx,
		`SELECT id::text FROM users WHERE username = $1 AND status = 'active' LIMIT 1`,
		pii.HighestRole(u.Roles)).Scan(&id); err != nil {
		return ""
	}
	return id
}

// ----- POST /v1/tickets/{id}/reply -----------------------------------------

type replyRequest struct {
	Body        string `json:"body"`
	Channel     string `json:"channel,omitempty"`       // default: ticket's last inbound channel
	MarkFinal   bool   `json:"mark_final,omitempty"`    // true → resolve the ticket
	BaseDraftID string `json:"base_draft_id,omitempty"` // set when editing an AI draft
}

// handleReply lets an agent send a manual reply — either edited from the AI
// draft or written fresh. It persists a draft_replies row (capturing an
// edit in draft_edits when based on an existing draft) and dispatches it.
// Auth: agent / supervisor / compliance.
func handleReply(pool *pgxpool.Pool, dispatcherURL string) http.HandlerFunc {
	client := &http.Client{Timeout: 15 * time.Second}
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
		if ticketID == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_id", "")
			return
		}
		var body replyRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		text := strings.TrimSpace(body.Body)
		if text == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_body", "reply body is required")
			return
		}

		agentID := resolveActorUserID(ctx, pool, user)
		if agentID == "" {
			httpx.WriteError(w, http.StatusInternalServerError, "no_actor_user", "")
			return
		}

		// Channel + language: honour overrides, else derive from the ticket.
		channel := strings.TrimSpace(body.Channel)
		var language string
		if err := pool.QueryRow(ctx, `
			SELECT COALESCE($2, (SELECT ct.channel FROM channel_touches ct
			                      WHERE ct.ticket_id = $1 AND ct.direction='in'
			                      ORDER BY ct.received_at DESC LIMIT 1), 'email'),
			       COALESCE(primary_language, 'en-IN')
			  FROM tickets WHERE id = $1`,
			ticketID, nullIfEmpty(channel)).Scan(&channel, &language); err != nil {
			httpx.WriteError(w, http.StatusNotFound, "ticket_not_found", "")
			return
		}

		// Persist the manual draft (edited_from_draft links the AI draft when
		// the agent edited one).
		var draftID string
		if err := pool.QueryRow(ctx, `
			INSERT INTO draft_replies (
			    ticket_id, body, language, channel, confidence, auto_send,
			    edited_from_draft, sent_by_agent,
			    model_name, model_version, prompt_version, provider)
			VALUES ($1, $2, $3, $4, 1.0, false, $5, $6,
			        'manual-agent', 'v1', 'manual', 'agent')
			RETURNING id::text`,
			ticketID, text, language, channel,
			nullUUID(body.BaseDraftID), agentID,
		).Scan(&draftID); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("insert manual draft")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		// Learn loop: record the edit when based on an AI draft.
		if strings.TrimSpace(body.BaseDraftID) != "" {
			_, _ = pool.Exec(ctx, `
				INSERT INTO draft_edits (draft_id, before_text, after_text, edited_by)
				SELECT $1::uuid, d.body, $2, $3::uuid
				  FROM draft_replies d WHERE d.id = $4::uuid`,
				draftID, text, agentID, body.BaseDraftID)
		}

		traceID := httpx.TraceIDFromContext(ctx)
		if err := dispatchFinal(ctx, client, dispatcherURL, draftID, agentID,
			body.MarkFinal, traceID, os.Getenv("TENANT_ID")); err != nil {
			log.FromContext(ctx).Error().Err(err).Str("ticket", ticketID).Msg("dispatch manual reply")
			httpx.WriteError(w, http.StatusBadGateway, "dispatch_failed", "")
			return
		}

		log.FromContext(ctx).Info().
			Str("ticket_id", ticketID).Str("draft_id", draftID).
			Bool("mark_final", body.MarkFinal).Str("by", user.Username).
			Msg("manual reply sent")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"ticket_id": ticketID, "draft_id": draftID, "mark_final": body.MarkFinal,
		})
	}
}

// ----- POST /v1/tickets/{id}/notes -----------------------------------------

type noteRequest struct {
	Body string `json:"body"`
}

func handleAddNote(pool *pgxpool.Pool) http.HandlerFunc {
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
		var body noteRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		text := strings.TrimSpace(body.Body)
		if text == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_body", "note body is required")
			return
		}
		agentID := resolveActorUserID(ctx, pool, user)
		var noteID, createdAt string
		if err := pool.QueryRow(ctx, `
			INSERT INTO internal_notes (ticket_id, author_user_id, author_role, body)
			VALUES ($1, $2, $3, $4)
			RETURNING id::text, created_at::text`,
			ticketID, nullUUID(agentID), pii.HighestRole(user.Roles), text,
		).Scan(&noteID, &createdAt); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("insert note")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		httpx.WriteJSON(w, http.StatusCreated, map[string]any{
			"id": noteID, "ticket_id": ticketID, "body": text,
			"author_role": pii.HighestRole(user.Roles), "created_at": createdAt,
		})
	}
}

// ----- POST /v1/tickets/{id}/status ----------------------------------------

type statusRequest struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// manualStatuses are the transitions an agent may drive by hand. merged /
// withdrawn / rejected are excluded (system- or supervisor-only flows).
var manualStatuses = map[string]bool{
	"triaged": true, "assigned": true, "in_review": true,
	"awaiting_customer": true, "awaiting_third_party": true,
	"escalated": true, "resolved": true, "closed": true,
}

func handleChangeStatus(pool *pgxpool.Pool) http.HandlerFunc {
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
		var body statusRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		next := strings.TrimSpace(body.Status)
		if !manualStatuses[next] {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_status",
				"status must be one of: triaged, assigned, in_review, awaiting_customer, awaiting_third_party, escalated, resolved, closed")
			return
		}

		var prev string
		if err := pool.QueryRow(ctx, `SELECT status FROM tickets WHERE id=$1 AND deleted_at IS NULL`,
			ticketID).Scan(&prev); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.WriteError(w, http.StatusNotFound, "ticket_not_found", "")
				return
			}
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		// Stamp resolved_at/closed_at appropriately; clear them on reopen.
		setClause := "status = $2, updated_at = NOW()"
		switch next {
		case "resolved":
			setClause += ", resolved_at = COALESCE(resolved_at, NOW())"
		case "closed":
			setClause += ", closed_at = COALESCE(closed_at, NOW())"
		default:
			// reopen / move back to an active state — clear terminal stamps.
			setClause += ", resolved_at = NULL, closed_at = NULL"
		}
		if _, err := pool.Exec(ctx,
			`UPDATE tickets SET `+setClause+` WHERE id = $1`, ticketID, next); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("status update")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		before, _ := json.Marshal(map[string]any{"status": prev})
		after, _ := json.Marshal(map[string]any{"status": next})
		tid, _ := parseUUID(ticketID)
		reason := strings.TrimSpace(body.Reason)
		if reason == "" {
			reason = "manual status change by " + user.Username
		}
		if _, err := audit.Append(ctx, pool, audit.Event{
			Scope: "ticket", TicketID: tid, ActorType: pii.HighestRole(user.Roles),
			ActorID: resolveActorUserID(ctx, pool, user),
			Action:  "status_changed", BeforeState: before, AfterState: after, Reason: reason,
		}); err != nil {
			log.FromContext(ctx).Warn().Err(err).Msg("audit status change (non-fatal)")
		}

		log.FromContext(ctx).Info().
			Str("ticket_id", ticketID).Str("from", prev).Str("to", next).
			Str("by", user.Username).Msg("manual status change")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"ticket_id": ticketID, "from": prev, "to": next,
		})
	}
}
