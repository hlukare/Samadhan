// mock-rbi-cms: a stand-in for the RBI Complaint Management System (the
// regulator's portal) for the OUTBOUND direction — us -> RBI CMS. The real
// system is replaced by UBI's RBI integration in production.
//
// It accepts an Annexure-A submission, mints a CMS reference, and exposes a
// status that advances over wall-clock time (received -> under_review ->
// resolved) so a demo can submit and then re-sync to watch the status move.
// Purely in-memory; no persistence.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/log"
)

const (
	serviceName      = "mock-rbi-cms"
	listenAddr       = ":8080"
	readHeaderLimit  = 5 * time.Second
	shutdownTimeout  = 5 * time.Second
	underReviewAfter = 20 * time.Second // received -> under_review
	resolvedAfter    = 60 * time.Second // under_review -> resolved
)

type submission struct {
	CMSID       string    `json:"cms_submission_id"`
	TicketNo    string    `json:"ticket_no"`
	AnnexureRef string    `json:"annexure_ref"`
	SubmittedAt time.Time `json:"submitted_at"`
}

type store struct {
	mu sync.Mutex
	n  int
	by map[string]submission
}

// statusFor derives the lifecycle stage from elapsed wall-clock time.
func statusFor(s submission) string {
	switch age := time.Since(s.SubmittedAt); {
	case age < underReviewAfter:
		return "received"
	case age < resolvedAfter:
		return "under_review"
	default:
		return "resolved"
	}
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New(serviceName)
	st := &store{by: make(map[string]submission)}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// POST /cms/submit — accept an Annexure-A submission, return a CMS ref.
	mux.HandleFunc("POST /cms/submit", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			TicketNo    string `json:"ticket_no"`
			AnnexureRef string `json:"annexure_ref"`
			Summary     string `json:"complaint_summary"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		if body.TicketNo == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_ticket_no", "ticket_no is required")
			return
		}
		st.mu.Lock()
		st.n++
		s := submission{
			CMSID:       fmt.Sprintf("RBICMS-%d-%06d", time.Now().Year(), st.n),
			TicketNo:    body.TicketNo,
			AnnexureRef: body.AnnexureRef,
			SubmittedAt: time.Now(),
		}
		st.by[s.CMSID] = s
		st.mu.Unlock()

		logger.Info().Str("cms_submission_id", s.CMSID).Str("ticket_no", s.TicketNo).Msg("annexure submitted")
		httpx.WriteJSON(w, http.StatusCreated, map[string]any{
			"cms_submission_id": s.CMSID,
			"status":            "received",
			"acknowledged_at":   s.SubmittedAt.UTC(),
		})
	})

	// GET /cms/status/{id} — current status of a submission.
	mux.HandleFunc("GET /cms/status/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		st.mu.Lock()
		s, ok := st.by[id]
		st.mu.Unlock()
		if !ok {
			httpx.WriteError(w, http.StatusNotFound, "unknown_submission", "no such cms_submission_id")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"cms_submission_id": s.CMSID,
			"ticket_no":         s.TicketNo,
			"status":            statusFor(s),
			"updated_at":        time.Now().UTC(),
		})
	})

	handler := httpx.RequestID(httpx.Recovery(httpx.AccessLog(logger)(mux)))
	srv := &http.Server{Addr: listenAddr, Handler: handler, ReadHeaderTimeout: readHeaderLimit}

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
}
