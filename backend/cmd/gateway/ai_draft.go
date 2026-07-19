package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"

	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

// handleDraftReply is the on-demand "Draft with AI" proxy for the agent's reply
// composer. It forwards to ai-service POST /v1/draft, which runs the real
// RAG-grounded drafter for the ticket and persists a draft_replies row, and
// returns just the text the composer needs to prefill its textarea (the agent
// then edits + sends through the normal manual-reply path).
//
// The caller's bearer token is forwarded verbatim — ai-service validates the
// same Dex JWT (see ai-service app/auth.py), so no separate service credential
// is needed. Gated to agent / supervisor / compliance, mirroring handleReply.
func handleDraftReply(aiServiceURL string) http.HandlerFunc {
	// LLM drafting can take tens of seconds; give it generous headroom.
	client := &http.Client{Timeout: 60 * time.Second}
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
		if _, err := parseUUID(ticketID); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_ticket_id", "")
			return
		}

		// Optional template intent from the composer — steer the drafter to
		// write the reply for a specific resolution template (empty = generic).
		var in struct {
			Instruction string `json:"instruction"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		payload := map[string]string{"ticket_id": ticketID}
		if in.Instruction != "" {
			payload["instruction"] = in.Instruction
		}
		reqBody, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			aiServiceURL+"/v1/draft", bytes.NewReader(reqBody))
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		req.Header.Set("Content-Type", "application/json")
		// Forward the caller's token so ai-service authenticates the request.
		req.Header.Set("Authorization", r.Header.Get("Authorization"))

		resp, err := client.Do(req)
		if err != nil {
			log.FromContext(ctx).Warn().Err(err).Str("ticket_id", ticketID).Msg("ai draft proxy")
			httpx.WriteError(w, http.StatusBadGateway, "ai_unreachable",
				"the AI drafter is not reachable right now")
			return
		}
		defer resp.Body.Close()

		switch resp.StatusCode {
		case http.StatusOK:
			// pass through below
		case http.StatusNotFound:
			httpx.WriteError(w, http.StatusNotFound, "no_ai_context",
				"the AI assistant hasn't gathered context for this ticket yet — try after triage completes")
			return
		case http.StatusServiceUnavailable:
			httpx.WriteError(w, http.StatusServiceUnavailable, "drafter_unavailable",
				"the AI drafter is not configured")
			return
		default:
			httpx.WriteError(w, http.StatusBadGateway, "ai_error", "the AI drafter returned an error")
			return
		}

		var ai struct {
			Body       string  `json:"body"`
			Subject    *string `json:"subject"`
			Language   string  `json:"language"`
			Confidence float64 `json:"confidence"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&ai); err != nil {
			httpx.WriteError(w, http.StatusBadGateway, "ai_bad_response", "")
			return
		}
		log.FromContext(ctx).Info().
			Str("ticket_id", ticketID).Str("by", user.Username).
			Msg("ai draft generated for composer")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"body":       ai.Body,
			"subject":    ai.Subject,
			"language":   ai.Language,
			"confidence": ai.Confidence,
		})
	}
}
