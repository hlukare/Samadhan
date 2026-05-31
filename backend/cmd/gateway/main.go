// Gateway: SAMADHAN's single external entry point.
// /health, /ready public; everything under /v1/* is JWT-protected.
// All non-public traffic eventually flows through here for auth,
// rate-limiting, and audit before fanning out to internal services.
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"samadhan/backend/internal/auth"
	"samadhan/backend/internal/db"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
	"samadhan/backend/internal/pii"
	"samadhan/backend/internal/storage"
)

const (
	listenAddr      = ":8080"
	shutdownTimeout = 30 * time.Second
	readHeaderLimit = 5 * time.Second
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(),
		syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New("gateway")

	issuer := os.Getenv("DEX_ISSUER_URL")
	audience := os.Getenv("JWT_AUDIENCE")
	if issuer == "" || audience == "" {
		logger.Fatal().Msg("DEX_ISSUER_URL and JWT_AUDIENCE must be set")
	}

	verifier, err := auth.NewVerifier(ctx, issuer, audience)
	if err != nil {
		// Fail-closed: refuse to start if OIDC discovery fails.
		logger.Fatal().Err(err).Msg("oidc verifier init")
	}

	pool, err := db.NewPool(ctx)
	if err != nil {
		logger.Fatal().Err(err).Msg("postgres pool")
	}
	defer pool.Close()

	// M6: every request resolves the caller's roles from the DB so handlers
	// can apply the §11.1 PII matrix and gate the erasure endpoint.
	verifier.WithRoleLookup(pool)

	// Compliance-only gate composed once and reused on every M6 endpoint.
	complianceOnly := auth.RequireRole(pii.RoleCompliance)

	// Dispatcher URL — gateway proxies HITL "send draft" calls here. Defaults
	// to the in-compose service name; can be overridden in `.env` for local
	// dev when running the dispatcher on the host.
	dispatcherURL := os.Getenv("DISPATCHER_URL")
	if dispatcherURL == "" {
		dispatcherURL = "http://notification-dispatcher:8080/v1/internal/dispatch"
	}

	// M20: walk-in adapter URL. Gateway proxies POST /v1/walk-in/intake here
	// after JWT + role gating.
	branchURL := os.Getenv("BRANCH_INGEST_URL")
	if branchURL == "" {
		branchURL = "http://ingestion-branch:8080/branch/walk-in"
	}

	// RBI CMS two-way: base URL of the (mock) regulator complaint system.
	rbiCMSURL := os.Getenv("RBI_CMS_URL")
	if rbiCMSURL == "" {
		rbiCMSURL = "http://mock-rbi-cms:8080"
	}

	// AI service base URL — the gateway calls it to generate root-cause
	// narratives for the /trends page (precompute/refresh path).
	aiServiceURL := os.Getenv("AI_SERVICE_URL")
	if aiServiceURL == "" {
		aiServiceURL = "http://ai-service:8000"
	}

	// P1b: MinIO client for the staging-upload route. Skipped when env vars
	// aren't set — the route then returns 503 so the dashboard surfaces a
	// clear error rather than silently dropping uploads.
	var attachmentStore *storage.Client
	if scfg, sErr := storage.FromEnv(); sErr == nil {
		if c, cErr := storage.New(scfg); cErr == nil {
			attachmentStore = c
		} else {
			logger.Warn().Err(cErr).Msg("storage client init; /v1/walk-in/attachment disabled")
		}
	} else {
		logger.Warn().Err(sErr).Msg("MINIO_* env vars missing; /v1/walk-in/attachment disabled")
	}
	var attachmentMaxBytes int64 = 10 << 20
	if v := os.Getenv("ATTACHMENT_MAX_BYTES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			attachmentMaxBytes = n
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleHealth)
	mux.HandleFunc("GET /ready", handleReady)
	mux.Handle("GET /v1/me", verifier.Middleware(http.HandlerFunc(handleMe)))
	mux.Handle("GET /v1/dashboard/summary", verifier.Middleware(handleDashboardSummary(pool)))
	mux.Handle("GET /v1/tickets", verifier.Middleware(handleListTickets(pool)))
	mux.Handle("GET /v1/tickets/{id}", verifier.Middleware(handleGetTicket(pool)))
	mux.Handle("POST /v1/tickets/{id}/reject-resolution", verifier.Middleware(handleRejectResolution(pool)))
	// M18 — HITL send: proxies to notification-dispatcher with the caller's
	// identity baked into sent_by. Auth: agent / supervisor / compliance.
	mux.Handle("POST /v1/tickets/{id}/send-draft",
		verifier.Middleware(handleSendDraft(pool, dispatcherURL)))
	// Manual agent workspace: compose/edit reply, internal notes, status change.
	mux.Handle("POST /v1/tickets/{id}/reply",
		verifier.Middleware(handleReply(pool, dispatcherURL)))
	mux.Handle("POST /v1/tickets/{id}/notes",
		verifier.Middleware(handleAddNote(pool)))
	mux.Handle("POST /v1/tickets/{id}/status",
		verifier.Middleware(handleChangeStatus(pool)))
	// Assignment ops: list agents + availability, reassign/transfer, claim-next, presence.
	mux.Handle("GET /v1/agents",
		verifier.Middleware(handleListAgents(pool)))
	mux.Handle("GET /v1/queues",
		verifier.Middleware(handleListQueues(pool)))
	mux.Handle("POST /v1/tickets/{id}/reassign",
		verifier.Middleware(handleReassign(pool)))
	mux.Handle("POST /v1/queues/{queue_id}/claim-next",
		verifier.Middleware(handleClaimNext(pool)))
	mux.Handle("POST /v1/me/presence",
		verifier.Middleware(handleSetPresence(pool)))
	// 4-eyes maker-checker (Ops Spec §8).
	mux.Handle("POST /v1/tickets/{id}/four-eyes",
		verifier.Middleware(handleCreateFourEyes(pool)))
	mux.Handle("GET /v1/four-eyes",
		verifier.Middleware(handleListFourEyes(pool)))
	mux.Handle("POST /v1/four-eyes/{id}/decision",
		verifier.Middleware(handleDecideFourEyes(pool)))
	// Geo×category complaint heatmap.
	mux.Handle("GET /v1/analytics/heatmap",
		verifier.Middleware(handleHeatmap(pool)))
	// Reports / MIS: aging, SLA compliance, FCR, agent productivity.
	mux.Handle("GET /v1/analytics/reports",
		verifier.Middleware(handleReports(pool)))
	// Trends & root-cause: time-series + cross-complaint clustering. Read is
	// supervisor/compliance/admin; refresh (LLM narrate + cache) is
	// compliance/admin — both gated inline in the handlers.
	mux.Handle("GET /v1/analytics/trends",
		verifier.Middleware(handleTrends(pool)))
	mux.Handle("POST /v1/analytics/root-cause/refresh",
		verifier.Middleware(handleRefreshRootCause(pool, aiServiceURL)))
	// RBI CMS two-way + monthly DSB/MIS return. Compliance-only.
	mux.Handle("POST /v1/tickets/{id}/rbi-cms/submit",
		verifier.Middleware(complianceOnly(handleSubmitRBICMS(pool, rbiCMSURL))))
	mux.Handle("POST /v1/rbi-cms/submissions/{id}/sync",
		verifier.Middleware(complianceOnly(handleSyncRBICMS(pool, rbiCMSURL))))
	mux.Handle("GET /v1/rbi-cms/submissions",
		verifier.Middleware(complianceOnly(handleListRBICMSSubmissions(pool))))
	mux.Handle("GET /v1/analytics/dsb-returns",
		verifier.Middleware(complianceOnly(handleDSBReturns(pool))))
	// M20 — branch walk-in intake (staff-recorded). Auth: any staff role.
	mux.Handle("POST /v1/walk-in/intake",
		verifier.Middleware(handleWalkInIntake(branchURL)))
	// P1b — branch walk-in attachment upload. Multipart streaming into the
	// MinIO staging prefix; intake JSON references the returned ref.
	mux.Handle("POST /v1/walk-in/attachment",
		verifier.Middleware(handleWalkInAttachment(attachmentStore, attachmentMaxBytes)))
	// M6 — DPDP erasure (Ops Spec §11.3). All endpoints compliance-only.
	mux.Handle("GET /v1/compliance/erasure-requests",
		verifier.Middleware(complianceOnly(handleListErasureRequests(pool))))
	mux.Handle("POST /v1/customers/{id}/erasure-request",
		verifier.Middleware(complianceOnly(handleRequestErasure(pool))))
	// M16 — incidents + compliance read endpoints.
	mux.Handle("GET /v1/incidents", verifier.Middleware(handleListIncidents(pool)))
	mux.Handle("GET /v1/incidents/{id}", verifier.Middleware(handleGetIncident(pool)))
	mux.Handle("POST /v1/incidents/{id}/resolve",
		verifier.Middleware(handleResolveIncident(pool, dispatcherURL)))
	mux.Handle("GET /v1/compliance/audit",
		verifier.Middleware(complianceOnly(handleListAudit(pool))))
	mux.Handle("GET /v1/compliance/io-reviews",
		verifier.Middleware(complianceOnly(handleListIOReviews(pool))))

	handler := httpx.RequestID(httpx.Recovery(httpx.AccessLog(logger)(mux)))

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderLimit,
	}

	go func() {
		logger.Info().Str("addr", srv.Addr).Msg("listening")
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error().Err(err).Msg("server stopped unexpectedly")
			cancel()
		}
	}()

	<-ctx.Done()
	logger.Info().Msg("shutdown signal received")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error().Err(err).Msg("graceful shutdown failed")
		os.Exit(1)
	}
	logger.Info().Msg("bye")
}
