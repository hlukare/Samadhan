// ingestion-rbi-cms: intake adapter for the RBI Complaint Management
// System (cms.rbi.org.in).
//
// In production this is wired to the CMS portal's relay (pull or push,
// per RBI scheme). For the demo we expose a thin HTTPS endpoint that
// accepts the canonical shape a relay would hand us:
//
//   POST /cms/intake
//   {
//     "cms_complaint_id":   "RBICMS-2026-1234567",       // required
//     "filed_at":           "2026-05-18T10:00:00Z",      // optional
//     "complainant": {
//         "name":   "Aarav Sharma",
//         "phone":  "919876543210",
//         "email":  "aarav@example.in"
//     },
//     "category":           "upi_dispute",                // CMS-side category hint
//     "complaint_text":     "..."                         // required
//   }
//
// All CMS intakes are RBI-reportable by definition (the customer has
// already escalated to the regulator) — we surface this on the raw
// envelope's metadata so triage can hard-set `rbi_reportable=true`
// without re-classifying. The CMS reference number stays in the
// metadata; ticket-svc copies it to `tickets.rbi_cms_complaint_id`.
package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/db"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/ingest"
	"samadhan/backend/internal/kafka"
	"samadhan/backend/internal/log"
)

const (
	listenAddr      = ":8080"
	shutdownTimeout = 30 * time.Second
	readHeaderLimit = 5 * time.Second
	maxBodySize     = 1 << 20
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New("ingestion-rbi-cms")

	relaySecret := os.Getenv("RBI_CMS_RELAY_SECRET")
	if relaySecret == "" {
		logger.Warn().Msg("RBI_CMS_RELAY_SECRET empty; signature verification disabled (dev only)")
	}

	pool, err := db.NewPool(ctx)
	if err != nil {
		logger.Fatal().Err(err).Msg("postgres pool")
	}
	defer pool.Close()

	kcfg, err := kafka.FromEnv()
	if err != nil {
		logger.Fatal().Err(err).Msg("kafka config")
	}
	producer := kafka.NewProducer(kcfg)
	defer func() {
		if err := producer.Close(); err != nil {
			logger.Error().Err(err).Msg("kafka producer close")
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.Handle("POST /cms/intake", handleIntake(pool, producer, relaySecret, logger))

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
}

// ---------- intake ----------

type cmsIntake struct {
	CMSComplaintID string `json:"cms_complaint_id"`
	FiledAt        string `json:"filed_at,omitempty"`
	Complainant    struct {
		Name  string `json:"name,omitempty"`
		Phone string `json:"phone,omitempty"`
		Email string `json:"email,omitempty"`
	} `json:"complainant"`
	Category       string `json:"category,omitempty"`
	ComplaintText  string `json:"complaint_text"`
}

func handleIntake(pool *pgxpool.Pool, producer *kafka.Producer, secret string, _ zerolog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		l := log.FromContext(ctx)

		body, err := io.ReadAll(io.LimitReader(r.Body, maxBodySize))
		if err != nil {
			l.Warn().Err(err).Msg("read body")
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}

		if secret != "" {
			if !verifySignature(r.Header.Get("X-RBI-CMS-Signature"), secret, body) {
				l.Warn().Msg("invalid X-RBI-CMS-Signature")
				httpx.WriteError(w, http.StatusUnauthorized, "invalid_signature", "")
				return
			}
		}

		var payload cmsIntake
		if err := json.Unmarshal(body, &payload); err != nil {
			l.Warn().Err(err).Msg("unmarshal cms payload")
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		if err := validateIntake(&payload); err != nil {
			l.Warn().Err(err).Msg("validate intake")
			httpx.WriteError(w, http.StatusBadRequest, "invalid_payload", err.Error())
			return
		}

		traceID := httpx.TraceIDFromContext(ctx)
		if err := publishIntake(ctx, pool, producer, &payload, traceID, l); err != nil {
			l.Error().Err(err).Str("cms_complaint_id", payload.CMSComplaintID).Msg("publish failed")
			httpx.WriteError(w, http.StatusInternalServerError, "publish_failed", "")
			return
		}

		// Echo the CMS reference so the relay can correlate.
		httpx.WriteJSON(w, http.StatusAccepted, map[string]string{
			"status":           "accepted",
			"cms_complaint_id": payload.CMSComplaintID,
		})
	})
}

func validateIntake(p *cmsIntake) error {
	if strings.TrimSpace(p.CMSComplaintID) == "" {
		return errors.New("cms_complaint_id is required")
	}
	if strings.TrimSpace(p.ComplaintText) == "" {
		return errors.New("complaint_text is required")
	}
	if p.Complainant.Phone == "" && p.Complainant.Email == "" {
		return errors.New("at least one of complainant.phone or complainant.email is required")
	}
	return nil
}

func publishIntake(
	ctx context.Context,
	pool *pgxpool.Pool,
	producer *kafka.Producer,
	p *cmsIntake,
	traceID string,
	logger *zerolog.Logger,
) error {
	dedupKey := ingest.DedupKey(events.ChannelRBICMS, p.CMSComplaintID)
	fresh, err := ingest.ClaimDedupKey(ctx, pool, dedupKey, events.ChannelRBICMS, p.CMSComplaintID)
	if err != nil {
		logger.Error().Err(err).Str("cms_complaint_id", p.CMSComplaintID).
			Msg("dedup claim failed; publishing anyway")
	} else if !fresh {
		ingest.RecordShadow(ctx, pool, events.ChannelRBICMS, p.CMSComplaintID, "duplicate", p, logger)
		logger.Info().Str("cms_complaint_id", p.CMSComplaintID).
			Msg("duplicate CMS intake; skipped")
		return nil
	}

	filedAt := parseTime(p.FiledAt)
	sender := events.Sender{}
	if p.Complainant.Phone != "" {
		ph := p.Complainant.Phone
		sender.Phone = &ph
	}
	if p.Complainant.Email != "" {
		em := p.Complainant.Email
		sender.Email = &em
	}

	envelope := &events.Envelope{
		EventID:       uuid.NewString(),
		EventType:     "complaints.raw",
		SchemaVersion: "1.0",
		OccurredAt:    filedAt,
		ProducedAt:    time.Now().UTC(),
		ProducedBy:    "ingestion-rbi-cms",
		TraceID:       traceID,
		CorrelationID: p.CMSComplaintID,
		TenantID:      "ubi",
		Payload: events.ComplaintsRawPayload{
			Channel:          events.ChannelRBICMS,
			ChannelMessageID: p.CMSComplaintID,
			ReceivedAt:       filedAt,
			Sender:           sender,
			Content:          events.Content{Text: p.ComplaintText},
			RawMetadata: map[string]any{
				"rbi_cms_complaint_id": p.CMSComplaintID,
				"complainant_name":     p.Complainant.Name,
				"cms_category_hint":    p.Category,
				"dedup_key":            dedupKey,
				// Hard signal for triage: anything entering via RBI CMS is
				// regulator-tracked and MUST be reported regardless of
				// triage's own rules. Triage will OR this with its rule set.
				"rbi_reportable_forced": true,
			},
			// Ops Spec §3 Rule 2: the CMS-side reference is the natural
			// per-complaint thread key. Two follow-up touches from the same
			// CMS id route to the same ticket.
			ExternalThreadID: p.CMSComplaintID,
		},
	}
	if err := producer.Publish(ctx, events.TopicComplaintsRaw, envelope); err != nil {
		return err
	}
	logger.Info().
		Str("cms_complaint_id", p.CMSComplaintID).
		Str("category_hint", p.Category).
		Int("chars", len(p.ComplaintText)).
		Msg("cms intake published")
	return nil
}

// ---------- helpers ----------

func parseTime(s string) time.Time {
	if s == "" {
		return time.Now().UTC()
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Now().UTC()
	}
	return t.UTC()
}

func verifySignature(header, secret string, body []byte) bool {
	const prefix = "sha256="
	if len(header) <= len(prefix) || header[:len(prefix)] != prefix {
		return false
	}
	got, err := hex.DecodeString(header[len(prefix):])
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), got)
}
