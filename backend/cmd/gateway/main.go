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
	// Admin-only gate for the demo-customer setup screen.
	adminOnly := auth.RequireRole(pii.RoleAdmin)
	// Supervisor-or-admin gate for the auth-activity view.
	supervisorOrAdmin := auth.RequireRole(pii.RoleSupervisor, pii.RoleAdmin)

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
	// Admin "create user" screen: Auth0 Management API client for minting
	// logins. Nil when AUTH0_MGMT_* env vars are unset — POST /v1/admin/users
	// then returns 503, while the user list stays available.
	auth0Mgmt := auth0FromEnv()
	if auth0Mgmt == nil {
		logger.Warn().Msg("AUTH0_MGMT_* unset; POST /v1/admin/users disabled (503)")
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
	// Customer self-service status lookup — the only unauthenticated endpoint
	// (ref + phone-last4, anti-enumeration, no PII returned).
	mux.Handle("GET /v1/public/complaint-status", handlePublicComplaintStatus(pool))
	mux.Handle("POST /v1/public/complaint-feedback", handlePublicFeedback(pool))
	mux.Handle("GET /v1/me", verifier.Middleware(http.HandlerFunc(handleMe)))
	// Session auth logging (auth_events + last_login_at). Called by NextAuth at
	// the login/logout moment; a valid token proves the event.
	mux.Handle("POST /v1/auth/login", verifier.Middleware(handleAuthSessionEvent(pool, "login_success")))
	mux.Handle("POST /v1/auth/logout", verifier.Middleware(handleAuthSessionEvent(pool, "logout")))
	// Auth activity view — supervisor or admin.
	mux.Handle("GET /v1/auth-events", verifier.Middleware(supervisorOrAdmin(handleListAuthEvents(pool))))
	mux.Handle("GET /v1/dashboard/summary", verifier.Middleware(handleDashboardSummary(pool)))
	mux.Handle("GET /v1/tickets", verifier.Middleware(handleListTickets(pool)))
	mux.Handle("GET /v1/tickets/{id}", verifier.Middleware(handleGetTicket(pool)))
	mux.Handle("POST /v1/tickets/{id}/reject-resolution", verifier.Middleware(requireTicketQueueScope(pool, handleRejectResolution(pool))))
	// M18 — HITL send: proxies to notification-dispatcher with the caller's
	// identity baked into sent_by. Auth: agent / supervisor / compliance.
	mux.Handle("POST /v1/tickets/{id}/send-draft",
		verifier.Middleware(requireTicketQueueScope(pool, handleSendDraft(pool, dispatcherURL))))
	// Manual agent workspace: compose/edit reply, internal notes, status change.
	mux.Handle("POST /v1/tickets/{id}/reply",
		verifier.Middleware(requireTicketQueueScope(pool, handleReply(pool, dispatcherURL))))
	// On-demand "Draft with AI" for the reply composer — proxies to ai-service's
	// RAG-grounded drafter and returns the text for the agent to edit + send.
	mux.Handle("POST /v1/tickets/{id}/draft-reply",
		verifier.Middleware(requireTicketQueueScope(pool, handleDraftReply(aiServiceURL))))
	mux.Handle("POST /v1/tickets/{id}/notes",
		verifier.Middleware(requireTicketQueueScope(pool, handleAddNote(pool))))
	// Resolution playbook: manual check-off of a step (auto-signalled steps
	// derive from ticket state and don't need this).
	mux.Handle("POST /v1/tickets/{id}/playbook/{step_key}",
		verifier.Middleware(requireTicketQueueScope(pool, handlePlaybookCheck(pool))))
	// Resolution template / macro library (PS: "suggest resolution templates").
	mux.Handle("GET /v1/reply-templates",
		verifier.Middleware(handleListReplyTemplates(pool)))
	mux.Handle("POST /v1/tickets/{id}/status",
		verifier.Middleware(requireTicketQueueScope(pool, handleChangeStatus(pool))))
	mux.Handle("POST /v1/tickets/bulk-status",
		verifier.Middleware(handleBulkStatus(pool)))
	// Assignment ops: list agents + availability, reassign/transfer, claim-next, presence.
	mux.Handle("GET /v1/agents",
		verifier.Middleware(handleListAgents(pool)))
	mux.Handle("GET /v1/queues",
		verifier.Middleware(handleListQueues(pool)))
	mux.Handle("POST /v1/tickets/{id}/reassign",
		verifier.Middleware(requireTicketQueueScope(pool, handleReassign(pool))))
	mux.Handle("POST /v1/queues/{queue_id}/claim-next",
		verifier.Middleware(handleClaimNext(pool)))
	mux.Handle("POST /v1/me/presence",
		verifier.Middleware(handleSetPresence(pool)))
	// 4-eyes maker-checker (Ops Spec §8).
	mux.Handle("POST /v1/tickets/{id}/four-eyes",
		verifier.Middleware(requireTicketQueueScope(pool, handleCreateFourEyes(pool))))
	mux.Handle("POST /v1/incidents/{id}/four-eyes",
		verifier.Middleware(handleCreateGroupFourEyes(pool)))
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
	// Analytics BI layer: shared filter lens -> scope KPIs, drill-down
	// breakdown, dropdown dimensions, and filtered CSV export.
	mux.Handle("GET /v1/analytics/scope",
		verifier.Middleware(handleScopeKPIs(pool)))
	mux.Handle("GET /v1/analytics/breakdown",
		verifier.Middleware(handleBreakdown(pool)))
	mux.Handle("GET /v1/analytics/dimensions",
		verifier.Middleware(handleDimensions(pool)))
	mux.Handle("GET /v1/analytics/customers/search",
		verifier.Middleware(handleCustomerSearch(pool)))
	mux.Handle("GET /v1/analytics/tickets",
		verifier.Middleware(handleScopeTickets(pool)))
	mux.Handle("GET /v1/analytics/export.csv",
		verifier.Middleware(handleAnalyticsExportCSV(pool)))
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
		verifier.Middleware(handleWalkInIntake(pool, branchURL)))
	// P1b — branch walk-in attachment upload. Multipart streaming into the
	// MinIO staging prefix; intake JSON references the returned ref.
	mux.Handle("POST /v1/walk-in/attachment",
		verifier.Middleware(handleWalkInAttachment(pool, attachmentStore, attachmentMaxBytes)))
	// Attachment viewer — streams a persisted complaint attachment from MinIO.
	// Gated on the URI actually appearing in channel_touches.attachments.
	mux.Handle("GET /v1/attachments/download",
		verifier.Middleware(handleAttachmentDownload(pool, attachmentStore)))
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
	mux.Handle("POST /v1/incidents/{id}/status",
		verifier.Middleware(handleChangeIncidentStatus(pool)))
	mux.Handle("GET /v1/compliance/audit",
		verifier.Middleware(complianceOnly(handleListAudit(pool))))
	mux.Handle("GET /v1/compliance/io-reviews",
		verifier.Middleware(complianceOnly(handleListIOReviews(pool))))
	mux.Handle("POST /v1/compliance/io-reviews/{id}/decision",
		verifier.Middleware(complianceOnly(handleDecideIOReview(pool))))
	// RBI FREE-AI: centralized model inventory + learning-loop evidence.
	mux.Handle("GET /v1/compliance/ai-governance",
		verifier.Middleware(complianceOnly(handleAIGovernance(pool))))
	// Demo-customer setup: enter the real people a live demo runs on (named,
	// non-stub customers wired to their phone/email). Admin-only; export to a
	// seed file via `make export-customers`.
	mux.Handle("GET /v1/admin/branches",
		verifier.Middleware(adminOnly(handleListBranches(pool))))
	mux.Handle("GET /v1/admin/customers",
		verifier.Middleware(adminOnly(handleListDemoCustomers(pool))))
	mux.Handle("POST /v1/admin/customers",
		verifier.Middleware(adminOnly(handleCreateDemoCustomer(pool))))
	mux.Handle("PUT /v1/admin/customers/{id}",
		verifier.Middleware(adminOnly(handleUpdateDemoCustomer(pool))))
	mux.Handle("DELETE /v1/admin/customers/{id}",
		verifier.Middleware(adminOnly(handleDeleteDemoCustomer(pool))))
	// Admin user management: provision staff (Auth0 login + DB user/role).
	mux.Handle("GET /v1/admin/users",
		verifier.Middleware(adminOnly(handleListUsers(pool))))
	mux.Handle("POST /v1/admin/users",
		verifier.Middleware(adminOnly(handleCreateUser(pool, auth0Mgmt))))
	mux.Handle("DELETE /v1/admin/users/{id}",
		verifier.Middleware(adminOnly(handleDeleteUser(pool, auth0Mgmt))))
	mux.Handle("POST /v1/admin/users/{id}/status",
		verifier.Middleware(adminOnly(handleSetUserStatus(pool, auth0Mgmt))))
	mux.Handle("POST /v1/admin/users/{id}/password",
		verifier.Middleware(adminOnly(handleSetUserPassword(pool, auth0Mgmt))))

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
