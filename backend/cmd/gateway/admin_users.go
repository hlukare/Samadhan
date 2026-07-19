package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/audit"
	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
)

// Admin user management. The superadmin (admin role = ["*"], "user management")
// creates staff from the dashboard: one action mints the Auth0 login AND the
// Postgres users + user_roles row. Roles resolve at request time by username
// (jwt.go), and for Auth0 logins username = the email local-part — so the row
// we write here is what later grants the new user their role on sign-in.
//
// Admin-gated. Self-service Auth0 sign-up is disabled at the IdP; this screen
// is the only provisioning path in the demo (UBI AD/Entra in prod).

var validRoles = map[string]bool{
	"agent": true, "supervisor": true, "compliance": true, "admin": true, "ops": true,
}

var validPresence = map[string]bool{
	"available": true, "busy": true, "away": true, "offline": true,
}

// emailLocalPart returns the substring before "@" (lowercased input expected);
// "" if no "@". Must match auth.emailLocalPart so the username we store equals
// the one the JWT middleware derives at login.
func emailLocalPart(addr string) string {
	if at := strings.Index(addr, "@"); at > 0 {
		return addr[:at]
	}
	return ""
}

// ----- Auth0 Management API client -----------------------------------------

// auth0Client provisions logins in the Auth0 tenant via the Management API.
// Enabled only when AUTH0_ISSUER + AUTH0_MGMT_CLIENT_ID/SECRET are set;
// otherwise nil and POST /v1/admin/users returns 503 (list still works).
type auth0Client struct {
	domain     string // dev-xxx.us.auth0.com (no scheme, no trailing slash)
	clientID   string
	clientSec  string
	connection string // database connection name
	http       *http.Client

	mu     sync.Mutex
	token  string
	expiry time.Time
}

func auth0FromEnv() *auth0Client {
	issuer := strings.TrimSpace(os.Getenv("AUTH0_ISSUER"))
	cid := os.Getenv("AUTH0_MGMT_CLIENT_ID")
	sec := os.Getenv("AUTH0_MGMT_CLIENT_SECRET")
	if issuer == "" || cid == "" || sec == "" {
		return nil
	}
	domain := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(issuer, "https://"), "http://"), "/")
	conn := os.Getenv("AUTH0_DB_CONNECTION")
	if conn == "" {
		conn = "Username-Password-Authentication"
	}
	return &auth0Client{
		domain:     domain,
		clientID:   cid,
		clientSec:  sec,
		connection: conn,
		http:       &http.Client{Timeout: 10 * time.Second},
	}
}

// accessToken returns a cached Management API token, fetching a fresh one via
// client_credentials when expired. Mutex-guarded; tokens live ~24h so the lock
// is uncontended in practice. ponytail: single shared token, fine for one gateway.
func (a *auth0Client) accessToken(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token != "" && time.Now().Before(a.expiry) {
		return a.token, nil
	}
	reqBody, _ := json.Marshal(map[string]string{
		"client_id":     a.clientID,
		"client_secret": a.clientSec,
		"audience":      "https://" + a.domain + "/api/v2/",
		"grant_type":    "client_credentials",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://"+a.domain+"/oauth/token", bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := a.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(res.Body)
		return "", fmt.Errorf("auth0 token: status %d: %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(res.Body).Decode(&tok); err != nil {
		return "", err
	}
	a.token = tok.AccessToken
	// Refresh a minute early to dodge clock skew at the boundary.
	a.expiry = time.Now().Add(time.Duration(tok.ExpiresIn-60) * time.Second)
	return a.token, nil
}

var errAuth0UserExists = errors.New("auth0 user exists")

// createLogin creates an email/password user on the configured database
// connection. Returns errAuth0UserExists on a 409.
func (a *auth0Client) createLogin(ctx context.Context, email, password, name string) error {
	token, err := a.accessToken(ctx)
	if err != nil {
		return err
	}
	reqBody, _ := json.Marshal(map[string]any{
		"email":          email,
		"password":       password,
		"name":           name,
		"connection":     a.connection,
		"email_verified": true,
		"verify_email":   false,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://"+a.domain+"/api/v2/users", bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusConflict {
		return errAuth0UserExists
	}
	if res.StatusCode != http.StatusCreated {
		msg, _ := io.ReadAll(res.Body)
		return fmt.Errorf("auth0 create user: status %d: %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

var errAuth0NotFound = errors.New("auth0 user not found")

// userIDByEmail resolves the Auth0 user_id for an email on any connection.
// We store the email (not the Auth0 id) as external_id, so delete/disable/
// password ops look the id up here. errAuth0NotFound when no match.
func (a *auth0Client) userIDByEmail(ctx context.Context, email string) (string, error) {
	token, err := a.accessToken(ctx)
	if err != nil {
		return "", err
	}
	u := "https://" + a.domain + "/api/v2/users-by-email?email=" + url.QueryEscape(email)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := a.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(res.Body)
		return "", fmt.Errorf("auth0 users-by-email: status %d: %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	var users []struct {
		UserID string `json:"user_id"`
	}
	if err := json.NewDecoder(res.Body).Decode(&users); err != nil {
		return "", err
	}
	if len(users) == 0 {
		return "", errAuth0NotFound
	}
	return users[0].UserID, nil
}

// deleteLogin removes the Auth0 user. A 404 is treated as success (already gone).
func (a *auth0Client) deleteLogin(ctx context.Context, userID string) error {
	token, err := a.accessToken(ctx)
	if err != nil {
		return err
	}
	u := "https://" + a.domain + "/api/v2/users/" + url.PathEscape(userID)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent && res.StatusCode != http.StatusNotFound {
		msg, _ := io.ReadAll(res.Body)
		return fmt.Errorf("auth0 delete user: status %d: %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// patchUser PATCHes the Auth0 user with the given fields (blocked, password, …).
// Password changes must carry the connection per the Management API.
func (a *auth0Client) patchUser(ctx context.Context, userID string, fields map[string]any) error {
	token, err := a.accessToken(ctx)
	if err != nil {
		return err
	}
	reqBody, _ := json.Marshal(fields)
	u := "https://" + a.domain + "/api/v2/users/" + url.PathEscape(userID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, u, bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(res.Body)
		return fmt.Errorf("auth0 patch user: status %d: %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// loginByEmail composes lookup + a single mutation (delete handled separately).
func (a *auth0Client) setBlocked(ctx context.Context, email string, blocked bool) error {
	id, err := a.userIDByEmail(ctx, email)
	if err != nil {
		return err
	}
	return a.patchUser(ctx, id, map[string]any{"blocked": blocked})
}

func (a *auth0Client) setPassword(ctx context.Context, email, password string) error {
	id, err := a.userIDByEmail(ctx, email)
	if err != nil {
		return err
	}
	return a.patchUser(ctx, id, map[string]any{"password": password, "connection": a.connection})
}

// ----- GET /v1/admin/users -------------------------------------------------

type adminUserRow struct {
	ID          string     `json:"id"`
	Username    string     `json:"username"`
	DisplayName string     `json:"display_name"`
	Email       string     `json:"email"`
	Status      string     `json:"status"`
	LastLoginAt *time.Time `json:"last_login_at"`
	Roles       []string   `json:"roles"`
}

// handleListUsers returns provisioned staff (newest first) with their roles.
func handleListUsers(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		rows, err := pool.Query(ctx, `
			SELECT u.id::text, u.username, u.display_name, u.email, u.status, u.last_login_at,
			       COALESCE(array_remove(array_agg(rr.name), NULL), '{}') AS roles
			  FROM users u
			  LEFT JOIN user_roles ur ON ur.user_id = u.id
			  LEFT JOIN roles rr      ON rr.id = ur.role_id
			 WHERE u.deleted_at IS NULL
			 GROUP BY u.id
			 ORDER BY u.created_at DESC`)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("list users")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		users := make([]adminUserRow, 0)
		for rows.Next() {
			var u adminUserRow
			if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.Status, &u.LastLoginAt, &u.Roles); err != nil {
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			users = append(users, u)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"users": users})
	}
}

// ----- POST /v1/admin/users ------------------------------------------------

type createUserRequest struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	Password    string `json:"password"`
	// Agent-only operational placement (ignored for other roles). Without a
	// queue membership + presence the auto-assignment engine never routes a
	// ticket to the agent. Server defaults: skill 3, presence 'available',
	// capacity 5 — so the form can ship them pre-filled.
	Queues   []string `json:"queues"`          // agent_queues.id list
	Skill    int      `json:"skill_level"`     // 1..5
	Presence string   `json:"presence_status"` // available|busy|away|offline
	Capacity int      `json:"capacity"`
}

// handleCreateUser provisions a new staff member: it writes the DB users +
// user_roles row first (so a bad input or duplicate rolls back cleanly), then
// creates the Auth0 login, and only commits once Auth0 confirms. If Auth0
// rejects (weak password, duplicate), the DB transaction rolls back so no
// half-provisioned user is left behind.
func handleCreateUser(pool *pgxpool.Pool, a *auth0Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if a == nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "auth0_unconfigured",
				"AUTH0_MGMT_CLIENT_ID/SECRET not set on the gateway")
			return
		}
		var body createUserRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		email := strings.ToLower(strings.TrimSpace(body.Email))
		username := emailLocalPart(email)
		if username == "" {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_email", "a valid email is required")
			return
		}
		role := strings.ToLower(strings.TrimSpace(body.Role))
		if !validRoles[role] {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_role",
				"role must be agent, supervisor, compliance, admin or ops")
			return
		}
		if len(body.Password) < 8 {
			httpx.WriteError(w, http.StatusBadRequest, "weak_password",
				"password must be at least 8 characters")
			return
		}
		name := strings.TrimSpace(body.DisplayName)
		if name == "" {
			name = username
		}

		actor := auth.FromContext(ctx)
		acting := ""
		if actor != nil {
			acting = actor.Username
		}

		tx, err := pool.Begin(ctx)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		// external_id is just a unique, non-null label here — the runtime role
		// lookup keys on username, not this. Use the email.
		var userID string
		err = tx.QueryRow(ctx, `
			INSERT INTO users (external_id, username, display_name, email, status)
			VALUES ($1, $2, $3, $1, 'active')
			RETURNING id::text`, email, username, name).Scan(&userID)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			httpx.WriteError(w, http.StatusConflict, "user_exists",
				"a user with that email or username already exists")
			return
		}
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("insert user")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO user_roles (user_id, role_id, granted_by)
			SELECT $1, r.id, (SELECT id FROM users WHERE username = $3)
			  FROM roles r WHERE r.name = $2`, userID, role, acting); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("grant role")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		// Agent placement: queue membership(s) + presence make the agent a real
		// auto-assignment target. Other roles don't receive routed tickets, so
		// these are skipped for them even if sent.
		if role == "agent" && len(body.Queues) > 0 {
			skill := body.Skill
			if skill == 0 {
				skill = 3
			}
			if skill < 1 || skill > 5 {
				httpx.WriteError(w, http.StatusBadRequest, "invalid_skill", "skill_level must be 1..5")
				return
			}
			presence := strings.ToLower(strings.TrimSpace(body.Presence))
			if presence == "" {
				presence = "available"
			}
			if !validPresence[presence] {
				httpx.WriteError(w, http.StatusBadRequest, "invalid_presence", "presence_status must be available, busy, away or offline")
				return
			}
			capacity := body.Capacity
			if capacity == 0 {
				capacity = 5
			}
			if capacity < 0 {
				httpx.WriteError(w, http.StatusBadRequest, "invalid_capacity", "capacity must be >= 0")
				return
			}
			for _, qid := range body.Queues {
				if _, err := parseUUID(qid); err != nil {
					httpx.WriteError(w, http.StatusBadRequest, "invalid_queue", "queue id is not a valid uuid")
					return
				}
				_, err := tx.Exec(ctx, `
					INSERT INTO queue_memberships (user_id, queue_id, skill_level, active)
					VALUES ($1, $2, $3, TRUE)
					ON CONFLICT (user_id, queue_id) DO UPDATE
					   SET skill_level = EXCLUDED.skill_level, active = TRUE`, userID, qid, skill)
				var fkErr *pgconn.PgError
				if errors.As(err, &fkErr) && fkErr.Code == "23503" {
					httpx.WriteError(w, http.StatusBadRequest, "invalid_queue", "unknown queue id")
					return
				}
				if err != nil {
					log.FromContext(ctx).Error().Err(err).Msg("insert queue membership")
					httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
					return
				}
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO agent_presence (user_id, status, capacity)
				VALUES ($1, $2, $3)
				ON CONFLICT (user_id) DO UPDATE
				   SET status = EXCLUDED.status, capacity = EXCLUDED.capacity, updated_at = NOW()`,
				userID, presence, capacity); err != nil {
				log.FromContext(ctx).Error().Err(err).Msg("insert agent presence")
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
		}

		// Create the login last: this is the only step we cannot roll back, so
		// it goes after every DB write that can fail.
		if err := a.createLogin(ctx, email, body.Password, name); err != nil {
			switch {
			case errors.Is(err, errAuth0UserExists):
				httpx.WriteError(w, http.StatusConflict, "login_exists",
					"an Auth0 login already exists for that email")
			default:
				log.FromContext(ctx).Error().Err(err).Msg("auth0 create login")
				httpx.WriteError(w, http.StatusBadGateway, "auth0_error", err.Error())
			}
			return
		}

		after, _ := json.Marshal(map[string]any{
			"user_id": userID, "username": username, "email": email,
			"role": role, "created_by": acting,
		})
		if _, err := audit.AppendInTx(ctx, tx, audit.Event{
			Scope:      "system",
			ActorType:  "admin",
			ActorID:    resolveActor(ctx, pool, actor),
			Action:     "user_created",
			AfterState: after,
			Reason:     fmt.Sprintf("staff account created: %s (%s)", username, role),
		}); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("audit user_created")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}

		if err := tx.Commit(ctx); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"id": userID, "username": username, "role": role,
		})
	}
}

// loadUserContact returns the email + username of a live (non-deleted) user by
// id, plus whether they are the caller (self-modification guard).
func loadUserContact(ctx context.Context, pool *pgxpool.Pool, id string) (email, username string, err error) {
	err = pool.QueryRow(ctx,
		`SELECT email, username FROM users WHERE id = $1 AND deleted_at IS NULL`, id).
		Scan(&email, &username)
	return
}

func isSelf(ctx context.Context, username string) bool {
	u := auth.FromContext(ctx)
	return u != nil && u.Username == username
}

// resolveActor is a nil-safe wrapper over resolveActorUserID: returns the
// caller's users.id for the audit ActorID, or "" when unauthenticated
// (audit_events allows an empty actor_id).
func resolveActor(ctx context.Context, pool *pgxpool.Pool, u *auth.User) string {
	if u == nil {
		return ""
	}
	return resolveActorUserID(ctx, pool, u)
}

// ----- DELETE /v1/admin/users/{id} -----------------------------------------

// handleDeleteUser removes the Auth0 login and soft-deletes the DB row
// (status='disabled', deleted_at set). Soft, not hard: ticket_assignments
// references users ON DELETE RESTRICT, so historical assignees can't be hard
// deleted — and soft-delete + lookupRoles' status filter already revokes access.
func handleDeleteUser(pool *pgxpool.Pool, a *auth0Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if a == nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "auth0_unconfigured", "")
			return
		}
		id := r.PathValue("id")
		if _, err := parseUUID(id); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "")
			return
		}
		email, username, err := loadUserContact(ctx, pool, id)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "not_found", "")
			return
		}
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if isSelf(ctx, username) {
			httpx.WriteError(w, http.StatusBadRequest, "cannot_modify_self", "you cannot delete your own account")
			return
		}
		// Remove the Auth0 login (best-effort: 'not found' is fine).
		if authID, lerr := a.userIDByEmail(ctx, email); lerr == nil {
			if derr := a.deleteLogin(ctx, authID); derr != nil {
				log.FromContext(ctx).Error().Err(derr).Msg("auth0 delete login")
				httpx.WriteError(w, http.StatusBadGateway, "auth0_error", derr.Error())
				return
			}
		} else if !errors.Is(lerr, errAuth0NotFound) {
			log.FromContext(ctx).Error().Err(lerr).Msg("auth0 lookup by email")
			httpx.WriteError(w, http.StatusBadGateway, "auth0_error", lerr.Error())
			return
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		if _, err := tx.Exec(ctx, `
			UPDATE users SET status = 'disabled', deleted_at = NOW(), updated_at = NOW()
			 WHERE id = $1`, id); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("soft-delete user")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		before, _ := json.Marshal(map[string]any{"user_id": id, "username": username, "email": email})
		if _, err := audit.AppendInTx(ctx, tx, audit.Event{
			Scope:       "system",
			ActorType:   "admin",
			ActorID:     resolveActor(ctx, pool, auth.FromContext(ctx)),
			Action:      "user_deleted",
			BeforeState: before,
			AfterState:  json.RawMessage(`{"status":"disabled","deleted":true}`),
			Reason:      fmt.Sprintf("staff account deleted: %s", username),
		}); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("audit user_deleted")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
	}
}

// ----- POST /v1/admin/users/{id}/status ------------------------------------

type userStatusRequest struct {
	Status string `json:"status"` // active | disabled
}

// handleSetUserStatus enables/disables a user: blocks the Auth0 login (stops
// sign-in) and sets the DB status (lookupRoles revokes roles for non-active).
func handleSetUserStatus(pool *pgxpool.Pool, a *auth0Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id := r.PathValue("id")
		if _, err := parseUUID(id); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "")
			return
		}
		var body userStatusRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		status := strings.ToLower(strings.TrimSpace(body.Status))
		if status != "active" && status != "disabled" {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_status", "status must be active or disabled")
			return
		}
		email, username, err := loadUserContact(ctx, pool, id)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "not_found", "")
			return
		}
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if status == "disabled" && isSelf(ctx, username) {
			httpx.WriteError(w, http.StatusBadRequest, "cannot_modify_self", "you cannot disable your own account")
			return
		}
		// Block/unblock the Auth0 login when the Management API is configured.
		if a != nil {
			if err := a.setBlocked(ctx, email, status == "disabled"); err != nil && !errors.Is(err, errAuth0NotFound) {
				log.FromContext(ctx).Error().Err(err).Msg("auth0 set blocked")
				httpx.WriteError(w, http.StatusBadGateway, "auth0_error", err.Error())
				return
			}
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		if _, err := tx.Exec(ctx,
			`UPDATE users SET status = $2, updated_at = NOW() WHERE id = $1`, id, status); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("update user status")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		after, _ := json.Marshal(map[string]any{
			"user_id": id, "username": username, "email": email, "status": status,
		})
		if _, err := audit.AppendInTx(ctx, tx, audit.Event{
			Scope:      "system",
			ActorType:  "admin",
			ActorID:    resolveActor(ctx, pool, auth.FromContext(ctx)),
			Action:     "user_status_changed",
			AfterState: after,
			Reason:     fmt.Sprintf("staff account %s: %s", status, username),
		}); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("audit user_status_changed")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if err := tx.Commit(ctx); err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "status": status})
	}
}

// ----- POST /v1/admin/users/{id}/password ----------------------------------

type passwordRequest struct {
	Password string `json:"password"`
}

// handleSetUserPassword resets the Auth0 login password.
func handleSetUserPassword(pool *pgxpool.Pool, a *auth0Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if a == nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "auth0_unconfigured", "")
			return
		}
		id := r.PathValue("id")
		if _, err := parseUUID(id); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_id", "")
			return
		}
		var body passwordRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		if len(body.Password) < 8 {
			httpx.WriteError(w, http.StatusBadRequest, "weak_password", "password must be at least 8 characters")
			return
		}
		email, username, err := loadUserContact(ctx, pool, id)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.WriteError(w, http.StatusNotFound, "not_found", "")
			return
		}
		if err != nil {
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		if err := a.setPassword(ctx, email, body.Password); err != nil {
			if errors.Is(err, errAuth0NotFound) {
				httpx.WriteError(w, http.StatusNotFound, "login_not_found", "no Auth0 login for that user")
				return
			}
			log.FromContext(ctx).Error().Err(err).Msg("auth0 set password")
			httpx.WriteError(w, http.StatusBadGateway, "auth0_error", err.Error())
			return
		}
		// Password never lands in the audit trail — only that a reset happened.
		after, _ := json.Marshal(map[string]any{"user_id": id, "username": username, "email": email})
		if _, err := audit.Append(ctx, pool, audit.Event{
			Scope:      "system",
			ActorType:  "admin",
			ActorID:    resolveActor(ctx, pool, auth.FromContext(ctx)),
			Action:     "user_password_reset",
			AfterState: after,
			Reason:     fmt.Sprintf("staff password reset: %s", username),
		}); err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("audit user_password_reset")
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "updated": true})
	}
}
