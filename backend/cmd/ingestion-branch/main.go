// ingestion-branch: staff-recorded walk-in intake.
//
// A branch agent talks to the customer face-to-face, types up the complaint
// in the dashboard's `/walk-in/new` form, and the form POSTs through the
// gateway -> here. We publish a canonical complaints.raw.v1 with
// channel="branch" so the rest of the pipeline behaves identically to
// every other channel.
//
// Auth: the dashboard form is JWT-protected; the gateway forwards the
// caller's user_id as raw_metadata.recorded_by. This service itself
// trusts the gateway and does NOT re-verify the JWT.
//
// Spam cap is intentionally NOT enforced here — branch is a trusted,
// staff-only intake. RBI CMS skips for the same reason.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"samadhan/backend/internal/storage"
)

const (
	listenAddr      = ":8080"
	shutdownTimeout = 30 * time.Second
	readHeaderLimit = 5 * time.Second
	maxBodySize     = 64 << 10 // 64KB — walk-in text is short
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New("ingestion-branch")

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

	// P1b: attachment policy. The branch path receives MinIO staging keys
	// from the gateway upload route; Process promotes them to the canonical
	// attachments/branch/.../<sha>.ext path.
	atCfg := ingest.FromEnvAttachments(os.Getenv)
	store, storeErr := newStorageClient()
	if storeErr != nil {
		logger.Warn().Err(storeErr).Msg("minio client init; attachments disabled (will fail-closed)")
	}
	scanner, _ := ingest.NewClamdFromEnv()
	ingest.LogScannerStatus(&logger, scanner)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.Handle("POST /branch/walk-in", handleWalkIn(pool, producer, store, scanner, atCfg, logger))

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

// walkInRequest is the canonical body the gateway forwards. RecordedBy is
// the JWT subject of the agent who recorded the walk-in; we stash it on
// raw_metadata so future audit queries can attribute the touch.
type walkInRequest struct {
	Customer struct {
		Phone         string `json:"phone,omitempty"`
		Email         string `json:"email,omitempty"`
		AccountNumber string `json:"account_number,omitempty"`
		Name          string `json:"name,omitempty"`
	} `json:"customer"`
	ComplaintText string                  `json:"complaint_text"`
	Language      string                  `json:"language,omitempty"`
	BranchCode    string                  `json:"branch_code,omitempty"`
	RecordedBy    string                  `json:"recorded_by,omitempty"` // gateway-supplied user_id
	Attachments   []walkInAttachmentRef   `json:"attachments,omitempty"` // P1b — refs to staged blobs
}

// walkInAttachmentRef points at a blob the dashboard already uploaded to
// the gateway's staging route. The branch service promotes the blob (size
// + MIME sniff + clamd + final key) and persists the survivors on the event.
type walkInAttachmentRef struct {
	AttachmentRef string `json:"attachment_ref"` // staging UUID
	Filename      string `json:"filename"`
	ContentType   string `json:"content_type"`
}

func handleWalkIn(
	pool *pgxpool.Pool, producer *kafka.Producer,
	store *storage.Client, scanner ingest.Scanner, atCfg ingest.AttachmentConfig,
	_ zerolog.Logger,
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		l := log.FromContext(ctx)

		body, err := io.ReadAll(io.LimitReader(r.Body, maxBodySize))
		if err != nil {
			l.Warn().Err(err).Msg("read body")
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		var req walkInRequest
		if err := json.Unmarshal(body, &req); err != nil {
			l.Warn().Err(err).Msg("unmarshal walk-in")
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		if err := validateWalkIn(&req); err != nil {
			l.Warn().Err(err).Msg("validate walk-in")
			httpx.WriteError(w, http.StatusBadRequest, "invalid_payload", err.Error())
			return
		}

		// channel_message_id: walk-ins have no external id, so synthesise
		// a uuid. The same uuid serves as correlation_id and the dedup
		// anchor — every walk-in is a fresh idempotent claim.
		channelMessageID := "branch-" + uuid.NewString()
		dedupKey := ingest.DedupKey(events.ChannelBranch, channelMessageID)
		// Claim is effectively always fresh (uuid is unique), but call
		// it anyway to keep the contract symmetric with other adapters.
		fresh, err := ingest.ClaimDedupKey(ctx, pool, dedupKey, events.ChannelBranch, channelMessageID)
		if err != nil {
			l.Error().Err(err).Str("channel_message_id", channelMessageID).
				Msg("dedup claim failed; publishing anyway")
		} else if !fresh {
			// Extremely improbable — would require a uuid collision.
			ingest.RecordShadow(ctx, pool, events.ChannelBranch, channelMessageID, "duplicate", &req, l)
			w.WriteHeader(http.StatusAccepted)
			return
		}

		now := time.Now().UTC()

		// P1b — promote staged attachments through the policy gate. Empty
		// list short-circuits cleanly.
		accepted, rejected, fatal, atErr := runAttachmentPolicy(ctx, store, scanner, atCfg, req.Attachments, l)
		if atErr != nil {
			l.Error().Err(atErr).Msg("attachment policy")
			httpx.WriteError(w, http.StatusInternalServerError, "attachment_policy_failed", "")
			return
		}
		if fatal != nil {
			ingest.RecordShadow(ctx, pool, events.ChannelBranch, channelMessageID, ingest.ReasonAttachmentRejected,
				map[string]any{
					"subreason":           ingest.SubreasonMalware,
					"detail":              fatal.Detail,
					"dropped_attachments": []ingest.RejectedAttachment{fatal.Source},
					"payload":             sanitisedWalkIn(&req),
				}, l)
			l.Warn().
				Str("channel_message_id", channelMessageID).
				Str("virus", fatal.Detail).
				Msg("attachment_malware_blocked")
			// Tell the caller the same 202 we return for accepted intakes —
			// the dashboard surfaces "recorded" so we don't leak the malware
			// signal back to the (possibly malicious) staff workstation.
			httpx.WriteJSON(w, http.StatusAccepted, map[string]string{
				"status":             "accepted",
				"channel_message_id": channelMessageID,
			})
			return
		}
		if len(rejected) > 0 {
			ingest.RecordShadow(ctx, pool, events.ChannelBranch, channelMessageID, ingest.ReasonAttachmentRejected,
				map[string]any{
					"subreason":           ingest.FormatRejections(rejected),
					"dropped_attachments": rejected,
					"detail":              "per-item drops; survivors published",
				}, l)
			l.Info().
				Str("channel_message_id", channelMessageID).
				Int("dropped", len(rejected)).
				Int("accepted", len(accepted)).
				Msg("attachment policy partial reject")
		}

		sender := events.Sender{}
		if req.Customer.Phone != "" {
			ph := strings.TrimSpace(req.Customer.Phone)
			sender.Phone = &ph
		}
		if req.Customer.Email != "" {
			em := strings.TrimSpace(req.Customer.Email)
			sender.Email = &em
		}
		if req.Customer.AccountNumber != "" {
			an := strings.TrimSpace(req.Customer.AccountNumber)
			sender.AccountNumber = &an
		}
		if req.Customer.Name != "" {
			n := strings.TrimSpace(req.Customer.Name)
			sender.RawDisplayName = &n
		}

		// Per-customer thread handle: prefer phone, fall back to account.
		// Two walk-ins for the same customer at the same branch within
		// 14 d will Rule-2 merge.
		threadID := ""
		switch {
		case sender.Phone != nil:
			threadID = *sender.Phone
		case sender.AccountNumber != nil:
			threadID = *sender.AccountNumber
		}

		envelope := &events.Envelope{
			EventID:       uuid.NewString(),
			EventType:     "complaints.raw",
			SchemaVersion: "1.0",
			OccurredAt:    now,
			ProducedAt:    now,
			ProducedBy:    "ingestion-branch",
			TraceID:       httpx.TraceIDFromContext(ctx),
			CorrelationID: channelMessageID,
			TenantID:      "ubi",
			Payload: events.ComplaintsRawPayload{
				Channel:          events.ChannelBranch,
				ChannelMessageID: channelMessageID,
				ReceivedAt:       now,
				Sender:           sender,
				Content: events.Content{
					Text:         req.ComplaintText,
					LanguageHint: optString(req.Language),
					Attachments:  accepted,
				},
				RawMetadata: map[string]any{
					"recorded_by": req.RecordedBy,
					"branch_code": req.BranchCode,
					"dedup_key":   dedupKey,
				},
				ExternalThreadID: threadID,
			},
		}
		if err := producer.Publish(ctx, events.TopicComplaintsRaw, envelope); err != nil {
			l.Error().Err(err).Str("channel_message_id", channelMessageID).Msg("kafka publish")
			httpx.WriteError(w, http.StatusInternalServerError, "publish_failed", "")
			return
		}

		l.Info().
			Str("channel_message_id", channelMessageID).
			Str("recorded_by", req.RecordedBy).
			Str("branch_code", req.BranchCode).
			Int("chars", len(req.ComplaintText)).
			Msg("walk-in published")
		httpx.WriteJSON(w, http.StatusAccepted, map[string]string{
			"status":             "accepted",
			"channel_message_id": channelMessageID,
		})
	})
}

func validateWalkIn(p *walkInRequest) error {
	if strings.TrimSpace(p.ComplaintText) == "" {
		return errors.New("complaint_text is required")
	}
	if p.Customer.Phone == "" && p.Customer.Email == "" && p.Customer.AccountNumber == "" {
		return errors.New("at least one of customer.phone, customer.email, customer.account_number is required")
	}
	return nil
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// runAttachmentPolicy turns the walk-in attachment refs into Process input
// (StagingKey based) and runs the shared P1b policy. Survivors are deleted
// from the staging prefix after promotion so the lifecycle rule only has
// orphans to clean up.
func runAttachmentPolicy(
	ctx context.Context,
	store *storage.Client,
	scanner ingest.Scanner,
	cfg ingest.AttachmentConfig,
	refs []walkInAttachmentRef,
	logger *zerolog.Logger,
) ([]events.Attachment, []ingest.RejectedAttachment, *ingest.FatalAttachment, error) {
	if len(refs) == 0 {
		return nil, nil, nil, nil
	}
	if store == nil {
		// Conservative: refuse to publish refs we can't actually fetch.
		// Each ref becomes a per-item rejection.
		rej := make([]ingest.RejectedAttachment, 0, len(refs))
		for _, r := range refs {
			rej = append(rej, ingest.RejectedAttachment{
				Filename:  r.Filename,
				Declared:  r.ContentType,
				Subreason: ingest.SubreasonScannerUnavailable,
				Detail:    "MinIO unavailable; cannot fetch staged blob",
			})
		}
		return nil, rej, nil, nil
	}
	inbound := make([]ingest.Inbound, 0, len(refs))
	for _, r := range refs {
		inbound = append(inbound, ingest.Inbound{
			Filename:            r.Filename,
			DeclaredContentType: r.ContentType,
			StagingKey:          stagingKey(r.AttachmentRef),
		})
	}
	decision, err := ingest.Process(ctx, cfg, scanner, store, events.ChannelBranch, time.Now().UTC(), inbound)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("attachment store: %w", err)
	}
	// Best-effort staging cleanup. The 24h lifecycle rule is the safety net.
	for _, r := range refs {
		if err := ingest.PromoteStaging(ctx, store, stagingKey(r.AttachmentRef)); err != nil {
			logger.Warn().Err(err).Str("ref", r.AttachmentRef).Msg("staging delete failed (lifecycle will reap)")
		}
	}
	return decision.Accepted, decision.Rejected, decision.Fatal, nil
}

// stagingKey is the canonical key the gateway writes to. Same shape echoed
// here so both sides agree without a shared types file.
func stagingKey(ref string) string {
	return "attachments/_staging/" + ref
}

// sanitisedWalkIn produces a shadow-safe view of a walk-in request: keeps
// the metadata but drops any inline payload that may have been included.
// Attachments are already references (no bytes), so we just copy them.
func sanitisedWalkIn(p *walkInRequest) map[string]any {
	return map[string]any{
		"customer":       p.Customer,
		"complaint_text": p.ComplaintText,
		"language":       p.Language,
		"branch_code":    p.BranchCode,
		"recorded_by":    p.RecordedBy,
		"attachments":    p.Attachments,
	}
}

// newStorageClient mirrors the other adapters. Returns nil + error when env
// vars are missing — the adapter logs a warning and runs without attachment
// support (the helper rejects every staged ref fail-closed).
func newStorageClient() (*storage.Client, error) {
	cfg, err := storage.FromEnv()
	if err != nil {
		return nil, err
	}
	return storage.New(cfg)
}
