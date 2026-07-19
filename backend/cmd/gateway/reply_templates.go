package main

import (
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
)

type replyTemplateRow struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Category *string `json:"category"`
	Language string  `json:"language"`
	Body     string  `json:"body"`
}

// handleListReplyTemplates returns active resolution templates an agent can
// insert into a reply (PS: "suggest resolution templates"). Optional
// ?category= narrows to that category plus the category-agnostic (NULL) ones,
// most-specific first. Any staff role.
func handleListReplyTemplates(pool *pgxpool.Pool) http.HandlerFunc {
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
		category := strings.TrimSpace(r.URL.Query().Get("category"))
		rows, err := pool.Query(ctx, `
			SELECT id::text, title, category, language, body
			  FROM reply_templates
			 WHERE active = TRUE
			   AND ($1 = '' OR category IS NULL OR category = $1)
			 ORDER BY (category IS NULL), title`, category)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("list reply templates")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		out := make([]replyTemplateRow, 0, 16)
		for rows.Next() {
			var t replyTemplateRow
			if err := rows.Scan(&t.ID, &t.Title, &t.Category, &t.Language, &t.Body); err != nil {
				continue
			}
			out = append(out, t)
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"templates": out})
	}
}
