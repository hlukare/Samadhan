package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// sendDraftRequest is the body posted by the dashboard. Both fields are
// optional: draft_id falls back to the ticket's most recent draft, and
// mark_final defaults to false (no ticket status transition).
type sendDraftRequest struct {
	DraftID   string `json:"draft_id,omitempty"`
	MarkFinal bool   `json:"mark_final,omitempty"`
}

// sendDraftResponse mirrors dispatch.HITLResponse plus a redundant ticket_id
// so the dashboard can refresh the right row without a second round-trip.
type sendDraftResponse struct {
	TicketID          string `json:"ticket_id"`
	DraftID           string `json:"draft_id"`
	OutboundMessageID string `json:"outbound_message_id"`
	Status            string `json:"status"`
	ExternalMessageID string `json:"external_message_id,omitempty"`
	AlreadySent       bool   `json:"already_sent"`
	ErrorCode         string `json:"error_code,omitempty"`
	ErrorMessage      string `json:"error_message,omitempty"`
}

// handleSendDraft is the HITL companion to the auto-send Kafka path. It
// looks up the latest draft for the ticket (unless an explicit draft_id is
// supplied), proxies to the dispatcher's internal endpoint, and returns the
// idempotent result. Auth: any of agent / supervisor / compliance.
//
// The endpoint is intentionally thin — every state transition (outbound row,
// channel touch, audit chain, replies.sent.v1 emit, ticket resolved) is
// owned by the dispatcher core. The gateway only fronts the auth gate and
// the draft-id lookup so the UI doesn't have to know about either.
func handleSendDraft(pool *pgxpool.Pool, dispatcherURL string) http.HandlerFunc {
	httpClient := &http.Client{Timeout: 15 * time.Second}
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

		var body sendDraftRequest
		if r.ContentLength > 0 {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
				return
			}
		}

		// Maker-checker: marking the draft final resolves the ticket — block it
		// while a co-sign is pending (Ops Spec §8).
		if body.MarkFinal && blockIfFourEyesPending(ctx, pool, w, ticketID) {
			return
		}

		draftID := strings.TrimSpace(body.DraftID)
		if draftID == "" {
			// Fall back to latest draft for this ticket.
			err := pool.QueryRow(ctx, `
				SELECT id::text
				  FROM draft_replies
				 WHERE ticket_id = $1
				 ORDER BY created_at DESC
				 LIMIT 1`,
				ticketID,
			).Scan(&draftID)
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					httpx.WriteError(w, http.StatusNotFound, "no_draft", "")
					return
				}
				log.FromContext(ctx).Error().Err(err).Msg("lookup latest draft")
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
		}

		// Proxy to dispatcher. sent_by must be a user UUID (the dispatcher casts
		// it ::uuid for draft_replies.sent_by_agent and stores it in
		// outbound_messages.sent_by VARCHAR(40)) — NOT the raw JWT subject, which
		// can exceed 40 chars and isn't a UUID. Resolve to the user's id like the
		// four-eyes / incident-resolve handlers; fall back to 'system' (→ NULL
		// agent) when the caller isn't a seeded user.
		sentBy := resolveActorUserID(ctx, pool, user)
		if sentBy == "" {
			sentBy = "system"
		}
		traceID := httpx.TraceIDFromContext(ctx)
		dispatchReq := map[string]any{
			"draft_id":   draftID,
			"sent_by":    sentBy,
			"mark_final": body.MarkFinal,
			"trace_id":   traceID,
			"tenant_id":  os.Getenv("TENANT_ID"),
		}
		payload, err := json.Marshal(dispatchReq)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("marshal dispatch req")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, dispatcherURL, bytes.NewReader(payload))
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("build dispatcher request")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		hreq.Header.Set("Content-Type", "application/json")
		if traceID != "" {
			hreq.Header.Set("X-Request-Id", traceID)
		}
		if tok := os.Getenv("INTERNAL_DISPATCH_TOKEN"); tok != "" {
			hreq.Header.Set("X-Internal-Token", tok)
		}

		hres, err := httpClient.Do(hreq)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("dispatcher unreachable")
			httpx.WriteError(w, http.StatusBadGateway, "dispatcher_unreachable", "")
			return
		}
		defer hres.Body.Close()
		respBody, _ := io.ReadAll(hres.Body)

		if hres.StatusCode != http.StatusOK && hres.StatusCode != http.StatusCreated {
			log.FromContext(ctx).Error().
				Int("status", hres.StatusCode).
				Str("body", string(respBody)).
				Msg("dispatcher error")
			// Pass the dispatcher's status through; the body is the canonical
			// error shape produced by httpx.WriteError.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(hres.StatusCode)
			_, _ = w.Write(respBody)
			return
		}

		var dispatcherRes struct {
			OutboundMessageID string `json:"outbound_message_id"`
			Status            string `json:"status"`
			ExternalMessageID string `json:"external_message_id"`
			AlreadySent       bool   `json:"already_sent"`
			ErrorCode         string `json:"error_code"`
			ErrorMessage      string `json:"error_message"`
		}
		if err := json.Unmarshal(respBody, &dispatcherRes); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("decode dispatcher response")
			httpx.WriteError(w, http.StatusBadGateway, "dispatcher_bad_response", "")
			return
		}

		log.FromContext(ctx).Info().
			Str("ticket_id", ticketID).
			Str("draft_id", draftID).
			Str("status", dispatcherRes.Status).
			Bool("already_sent", dispatcherRes.AlreadySent).
			Str("by", user.Username).
			Msg("dispatch HITL")

		httpx.WriteJSON(w, hres.StatusCode, sendDraftResponse{
			TicketID:          ticketID,
			DraftID:           draftID,
			OutboundMessageID: dispatcherRes.OutboundMessageID,
			Status:            dispatcherRes.Status,
			ExternalMessageID: dispatcherRes.ExternalMessageID,
			AlreadySent:       dispatcherRes.AlreadySent,
			ErrorCode:         dispatcherRes.ErrorCode,
			ErrorMessage:      dispatcherRes.ErrorMessage,
		})
	}
}
