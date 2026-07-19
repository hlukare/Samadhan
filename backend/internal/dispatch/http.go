package dispatch

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
)

// HITLRequest is the body accepted by POST /v1/internal/dispatch. Only the
// gateway speaks this endpoint — the dispatcher is on an internal network.
//
// Auth: the gateway has already verified the caller's role and queue scope
// before forwarding here. The dispatcher trusts the SentBy field as-supplied.
type HITLRequest struct {
	DraftID   string `json:"draft_id"`
	SentBy    string `json:"sent_by"`              // user_id UUID; never "system"
	MarkFinal bool   `json:"mark_final,omitempty"` // when true, ticket -> resolved
	Recipient string `json:"recipient,omitempty"`  // override; usually empty
	TraceID   string `json:"trace_id,omitempty"`
	TenantID  string `json:"tenant_id,omitempty"`
}

// HITLResponse is what gateway gets back. Identical shape regardless of
// whether the dispatch was a fresh send or an idempotent no-op.
type HITLResponse struct {
	OutboundMessageID string `json:"outbound_message_id"`
	IdempotencyKey    string `json:"idempotency_key"`
	Status            string `json:"status"` // sent | failed | already_sent
	ExternalMessageID string `json:"external_message_id,omitempty"`
	AlreadySent       bool   `json:"already_sent"`
	ErrorCode         string `json:"error_code,omitempty"`
	ErrorMessage      string `json:"error_message,omitempty"`
}

// NewHTTPHandler returns the POST /v1/internal/dispatch handler.
func NewHTTPHandler(svc *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		logger := log.FromContext(ctx)

		var body HITLRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		draftID, err := uuid.Parse(body.DraftID)
		if err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_draft_id", "")
			return
		}
		if body.SentBy == "" || body.SentBy == "system" {
			// HITL must identify the human; "system" is reserved for auto-send.
			httpx.WriteError(w, http.StatusBadRequest, "missing_sent_by", "")
			return
		}

		req := Request{
			DraftID:   draftID,
			SentBy:    body.SentBy,
			AutoSent:  false,
			MarkFinal: body.MarkFinal,
			Recipient: body.Recipient,
			TraceID:   firstNonEmpty(body.TraceID, httpx.TraceIDFromContext(ctx)),
			TenantID:  body.TenantID,
		}
		res, err := svc.Dispatch(ctx, req)
		if err != nil {
			if errors.Is(err, ErrDraftNotFound) {
				httpx.WriteError(w, http.StatusNotFound, "draft_not_found", "")
				return
			}
			logger.Error().Err(err).Msg("dispatch failed")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		status := http.StatusCreated
		if res.AlreadySent {
			status = http.StatusOK
		} else if res.Status == "failed" {
			// 200 with status=failed in body; the row IS persisted so this
			// is a successful API call about a failed delivery. Gateway
			// surfaces the error_code to the user.
			status = http.StatusOK
		} else if res.Status == "blocked" {
			// Nothing was sent — a 4-eyes co-sign is pending. 409 so the
			// caller (incident bulk-resolve / gateway) treats it as not-resolved.
			status = http.StatusConflict
		}
		httpx.WriteJSON(w, status, HITLResponse{
			OutboundMessageID: res.OutboundMessageID.String(),
			IdempotencyKey:    res.IdempotencyKey,
			Status:            res.Status,
			ExternalMessageID: res.ExternalMessageID,
			AlreadySent:       res.AlreadySent,
			ErrorCode:         res.ErrorCode,
			ErrorMessage:      res.ErrorMessage,
		})
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
