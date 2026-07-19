package main

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
)

// AI governance surface — aligns with the RBI FREE-AI framework (Aug 2025):
// a centralized model inventory (Recommendation 23) + evidence of the
// learning loop (drafts corrected by agents feed continuous improvement).
// Compliance-only (wired with complianceOnly in main.go).

type modelInventoryRow struct {
	Component     string `json:"component"` // triage | agent | draft
	ModelName     string `json:"model_name"`
	ModelVersion  string `json:"model_version"`
	PromptVersion string `json:"prompt_version"`
	Provider      string `json:"provider"`
	UsageCount    int    `json:"usage_count"`
}

type editKindRow struct {
	EditKind string `json:"edit_kind"`
	Count    int    `json:"count"`
}

type learningStats struct {
	TotalDrafts  int           `json:"total_drafts"`
	EditedDrafts int           `json:"edited_drafts"`
	EditRate     float64       `json:"edit_rate"`
	ByKind       []editKindRow `json:"by_kind"`
}

func handleAIGovernance(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		// Model inventory: every model fingerprint that has actually touched a
		// complaint, across triage / agent / draft, with usage counts.
		models := make([]modelInventoryRow, 0, 16)
		rows, err := pool.Query(ctx, `
			SELECT component, model_name, model_version, prompt_version, provider, count(*) AS usage_count
			  FROM (
			        SELECT 'triage' AS component, model_name,
			               COALESCE(model_version,'') AS model_version,
			               COALESCE(prompt_version,'') AS prompt_version,
			               COALESCE(provider,'') AS provider
			          FROM triage WHERE model_name IS NOT NULL
			        UNION ALL
			        SELECT 'agent', model_name, COALESCE(model_version,''),
			               COALESCE(prompt_version,''), COALESCE(provider,'')
			          FROM agent_runs WHERE model_name IS NOT NULL
			        UNION ALL
			        SELECT 'draft', model_name, COALESCE(model_version,''),
			               COALESCE(prompt_version,''), COALESCE(provider,'')
			          FROM draft_replies WHERE model_name IS NOT NULL
			       ) m
			 GROUP BY component, model_name, model_version, prompt_version, provider
			 ORDER BY component, usage_count DESC`)
		if err != nil {
			log.FromContext(ctx).Error().Err(err).Msg("model inventory")
			httpx.WriteError(w, http.StatusInternalServerError, "internal", "")
			return
		}
		defer rows.Close()
		for rows.Next() {
			var m modelInventoryRow
			if err := rows.Scan(&m.Component, &m.ModelName, &m.ModelVersion,
				&m.PromptVersion, &m.Provider, &m.UsageCount); err != nil {
				continue
			}
			models = append(models, m)
		}

		// Learning loop: how often agents correct AI drafts before sending —
		// the signal a continuous-improvement loop feeds on.
		var learning learningStats
		_ = pool.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM draft_replies),
			       (SELECT count(DISTINCT draft_id) FROM draft_edits)`).
			Scan(&learning.TotalDrafts, &learning.EditedDrafts)
		if learning.TotalDrafts > 0 {
			learning.EditRate = float64(learning.EditedDrafts) / float64(learning.TotalDrafts)
		}
		learning.ByKind = make([]editKindRow, 0, 8)
		kRows, kErr := pool.Query(ctx, `
			SELECT edit_kind, count(*) FROM draft_edits GROUP BY edit_kind ORDER BY count(*) DESC`)
		if kErr == nil {
			defer kRows.Close()
			for kRows.Next() {
				var k editKindRow
				if err := kRows.Scan(&k.EditKind, &k.Count); err != nil {
					continue
				}
				learning.ByKind = append(learning.ByKind, k)
			}
		}

		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"models":   models,
			"learning": learning,
		})
	}
}
