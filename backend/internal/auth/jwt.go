// Package auth validates OIDC-issued JWTs from Dex.
//
// Production behaviour:
//   - fetches JWKS from <issuer>/keys at startup; cache + auto-refresh.
//   - validates signature, issuer, audience, expiry on every request.
//
// On startup, NewVerifier discovers the OIDC config; if the issuer is
// unreachable, the service refuses to start (fail-closed).
package auth

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
)

// User is the validated subject of a JWT, attached to the request context
// by Middleware. Roles is populated when the Verifier has a role lookup
// configured (see WithRoleLookup) — empty otherwise.
type User struct {
	Subject  string
	Username string
	Email    string
	Roles    []string
}

// HasRole reports whether the user holds the named role.
func (u *User) HasRole(role string) bool {
	return slices.Contains(u.Roles, role)
}

// HasAnyRole reports whether the user holds at least one of the named roles.
func (u *User) HasAnyRole(roles ...string) bool {
	return slices.ContainsFunc(roles, u.HasRole)
}

type userKey struct{}

// FromContext returns the authenticated user, or nil if the request
// hasn't passed through Middleware.
func FromContext(ctx context.Context) *User {
	if u, ok := ctx.Value(userKey{}).(*User); ok {
		return u
	}
	return nil
}

// Verifier validates JWTs against a Dex (or any OIDC) issuer. When a pool
// is attached via WithRoleLookup, every request also enriches the context
// User with their roles (queried from user_roles ⨝ roles by username).
type Verifier struct {
	verifier *oidc.IDTokenVerifier
	pool     *pgxpool.Pool
}

// NewVerifier discovers the OIDC config at `issuer` and returns a Verifier
// that validates tokens whose `aud` claim equals `audience`.
func NewVerifier(ctx context.Context, issuer, audience string) (*Verifier, error) {
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc discovery for %q: %w", issuer, err)
	}
	return &Verifier{
		verifier: provider.Verifier(&oidc.Config{ClientID: audience}),
	}, nil
}

// WithRoleLookup enables per-request role resolution against the users +
// user_roles + roles tables. Call once at startup; the same pool is reused
// for every request. Returns the receiver for chaining.
func (v *Verifier) WithRoleLookup(pool *pgxpool.Pool) *Verifier {
	v.pool = pool
	return v
}

// Middleware enforces a valid JWT on every wrapped request.
// Failures return 401 with the canonical error body.
func (v *Verifier) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if raw == "" || raw == r.Header.Get("Authorization") {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}

		idToken, err := v.verifier.Verify(r.Context(), raw)
		if err != nil {
			log.FromContext(r.Context()).Warn().Err(err).Msg("jwt verification failed")
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}

		var claims struct {
			Email             string `json:"email"`
			PreferredUsername string `json:"preferred_username"`
			Name              string `json:"name"`
		}
		if err := idToken.Claims(&claims); err != nil {
			log.FromContext(r.Context()).Warn().Err(err).Msg("jwt claims parse failed")
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}

		// Dex's password grant (dev) does not emit preferred_username;
		// it ships `name` instead. The authorization-code flow used by
		// the dashboard ships both. Use whichever is present.
		username := claims.PreferredUsername
		if username == "" {
			username = claims.Name
		}
		if username == "" {
			username = emailLocalPart(claims.Email)
		}
		user := &User{
			Subject:  idToken.Subject,
			Username: username,
			Email:    claims.Email,
		}
		if v.pool != nil {
			roles, err := v.lookupRoles(r.Context(), user.Email, user.Username)
			if err != nil {
				// Role lookup failure is fail-closed: better to refuse the
				// request than to silently grant fewer permissions than the
				// user has, which could leak PII.
				log.FromContext(r.Context()).Warn().Err(err).Str("username", user.Username).Msg("role lookup failed")
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
				return
			}
			user.Roles = roles
			// Authenticated but unprovisioned (e.g. a self-service Auth0
			// account) holds no roles. Reject here rather than serve an
			// empty shell — access requires a users+user_roles row.
			if len(roles) == 0 {
				httpx.WriteError(w, http.StatusForbidden, "no_role", "")
				return
			}
		}
		ctx := context.WithValue(r.Context(), userKey{}, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// emailLocalPart returns the substring before the "@" in addr; "" if no @.
func emailLocalPart(addr string) string {
	if at := strings.Index(addr, "@"); at > 0 {
		return addr[:at]
	}
	return ""
}

// lookupRoles returns the set of role names granted to a caller. The real key
// is the email (unique, always present for Auth0/AD logins); the username is a
// fallback for the dev password-grant path, whose token ships a short handle
// (e.g. "agent") and no email. Empty slice is valid (user holds no roles).
func (v *Verifier) lookupRoles(ctx context.Context, email, username string) ([]string, error) {
	rows, err := v.pool.Query(ctx, `
		SELECT r.name
		  FROM users u
		  JOIN user_roles ur ON ur.user_id = u.id
		  JOIN roles r       ON r.id      = ur.role_id
		 WHERE (($1 <> '' AND lower(u.email) = lower($1)) OR u.username = $2)
		   AND u.status = 'active' AND u.deleted_at IS NULL`, email, username)
	if err != nil {
		return nil, fmt.Errorf("query user_roles: %w", err)
	}
	defer rows.Close()

	roles := make([]string, 0, 4)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan role: %w", err)
		}
		roles = append(roles, name)
	}
	return roles, rows.Err()
}

// RequireRole wraps next with a 403 gate that fires when the request's User
// does not hold any of the allowed roles. Order: caller is expected to have
// already wrapped next with (*Verifier).Middleware so the User is populated.
func RequireRole(allowed ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user := FromContext(r.Context())
			if user == nil {
				httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
				return
			}
			if !user.HasAnyRole(allowed...) {
				log.FromContext(r.Context()).Info().
					Str("username", user.Username).
					Strs("required", allowed).
					Strs("held", user.Roles).
					Msg("forbidden")
				httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
