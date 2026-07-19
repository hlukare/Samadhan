package main

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
)

// Session auth logging. Login/logout happen at the IdP (Dex/Auth0) + NextAuth,
// so the gateway never sees the OIDC dance itself — instead the frontend calls
// these endpoints (Bearer = the freshly minted id_token) at the login/logout
// moment. We record an auth_events row and, on login, stamp users.last_login_at.
//
// login_failed / MFA events live inside the IdP and are NOT visible here; those
// require an Auth0 Log Stream → ingest, tracked separately.

// clientIP returns the caller's address: the first X-Forwarded-For hop when the
// frontend forwards the browser's IP, else the direct peer. auth_events.ip is
// INET NOT NULL, so callers must ensure this is non-empty (recordAuthEvent does).
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if first := strings.TrimSpace(strings.Split(xff, ",")[0]); first != "" {
			return first
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}

// recordAuthEvent inserts one auth_events row for the authenticated caller and,
// on login_success, updates users.last_login_at — atomically. ip and user_agent
// are NOT NULL in the schema, so we always supply a non-empty fallback.
func recordAuthEvent(ctx context.Context, pool *pgxpool.Pool, r *http.Request, u *auth.User, eventType string) error {
	ip := clientIP(r)
	if ip == "" {
		ip = "0.0.0.0" // schema requires NOT NULL, INET-parseable
	}
	ua := r.Header.Get("X-Original-User-Agent") // real browser UA forwarded by the frontend
	if ua == "" {
		ua = r.UserAgent()
	}
	if ua == "" {
		ua = "unknown"
	}
	userID := resolveActor(ctx, pool, u) // "" → NULL user_id (schema allows)

	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO auth_events (user_id, username_attempted, auth_event_type, success, ip, user_agent)
		VALUES (NULLIF($1, '')::uuid, $2, $3, TRUE, $4::inet, $5)`,
		userID, u.Username, eventType, ip, ua); err != nil {
		return err
	}
	if eventType == "login_success" && userID != "" {
		if _, err := tx.Exec(ctx,
			`UPDATE users SET last_login_at = NOW() WHERE id = $1`, userID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// handleAuthSessionEvent records a fixed auth event type for the authenticated
// caller. Mounted behind verifier.Middleware, so a valid token proves the
// login/logout actually happened.
func handleAuthSessionEvent(pool *pgxpool.Pool, eventType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		u := auth.FromContext(ctx)
		if u == nil {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		if err := recordAuthEvent(ctx, pool, r, u, eventType); err != nil {
			log.FromContext(ctx).Error().Err(err).Str("event", eventType).Msg("record auth event")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"recorded": eventType})
	}
}

// ----- GET /v1/auth-events -------------------------------------------------
// Recent auth activity (login/logout, newest first) for the supervisor/admin
// "Auth activity" view. Optional ?user_id= filters to one person; ?limit= caps
// the page (default 100, max 500).

type authEventRow struct {
	ID            string    `json:"id"`
	At            time.Time `json:"at"`
	Type          string    `json:"type"`
	Success       bool      `json:"success"`
	Username      string    `json:"username"`
	DisplayName   string    `json:"display_name"`
	IP            string    `json:"ip"`
	UserAgent     string    `json:"user_agent"`
	FailureReason string    `json:"failure_reason"`
}

func handleListAuthEvents(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		limit := 100
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 500 {
				limit = n
			}
		}
		userID := strings.TrimSpace(r.URL.Query().Get("user_id"))
		if userID != "" {
			if _, err := parseUUID(userID); err != nil {
				httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "user_id must be a uuid")
				return
			}
		}
		rows, err := pool.Query(ctx, `
			SELECT ae.id::text, ae.at, ae.auth_event_type, ae.success,
			       COALESCE(u.username, ae.username_attempted, '') AS username,
			       COALESCE(u.display_name, '') AS display_name,
			       host(ae.ip) AS ip, ae.user_agent, COALESCE(ae.failure_reason, '')
			  FROM auth_events ae
			  LEFT JOIN users u ON u.id = ae.user_id
			 WHERE ($1 = '' OR ae.user_id = NULLIF($1, '')::uuid)
			 ORDER BY ae.at DESC
			 LIMIT $2`, userID, limit)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("list auth_events")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		out := make([]authEventRow, 0, limit)
		for rows.Next() {
			var e authEventRow
			if err := rows.Scan(&e.ID, &e.At, &e.Type, &e.Success,
				&e.Username, &e.DisplayName, &e.IP, &e.UserAgent, &e.FailureReason); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("scan auth_event")
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			out = append(out, e)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"auth_events": out})
	}
}
