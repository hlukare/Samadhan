// ingestion-whatsapp: Meta WhatsApp Cloud API webhook receiver.
//
// Endpoints:
//   GET  /webhook/whatsapp  — Meta's subscription-verification handshake.
//   POST /webhook/whatsapp  — inbound messages. HMAC-SHA256 signature on
//                             X-Hub-Signature-256 is verified before parse.
//
// For every text message in the payload we:
//   1. compute dedup_key = sha256(channel + external_message_id) and
//      insert into complaints_raw_dedup ON CONFLICT DO NOTHING — Ops Spec §1
//   2. on insert-affected-1, publish complaints.raw.v1
//   3. on insert-affected-0 (duplicate), record to complaints_shadow with
//      reason='duplicate' and skip the publish
//
// Meta retries on 5xx, so we always return 204 once the body parsed —
// duplicate handling is internal.
package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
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
	// Body cap accommodates Meta's max image/audio + base64 overhead + JSON.
	// Real Meta webhooks reference media via `id` (CDN fetch), so production
	// bodies stay small; this cap lets the demo accept inline media.
	maxBodySize = 40 << 20
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New("ingestion-whatsapp")

	verifyToken := os.Getenv("WHATSAPP_VERIFY_TOKEN")
	appSecret := os.Getenv("WHATSAPP_APP_SECRET")
	if verifyToken == "" {
		logger.Fatal().Msg("WHATSAPP_VERIFY_TOKEN must be set")
	}
	if appSecret == "" {
		logger.Warn().Msg("WHATSAPP_APP_SECRET empty; signature verification disabled (dev only)")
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

	// M20: optional Redis for spam rate-cap. Fail-open if unconfigured.
	var rds *redis.Client
	if r, err := ingest.NewRedisClient(os.Getenv("REDIS_URL")); err == nil {
		rds = r
		defer func() { _ = r.Close() }()
	} else {
		logger.Warn().Err(err).Msg("redis client init; spam rate-cap disabled")
	}
	spamCfg := ingest.FromEnvSpam(os.Getenv)

	// P1b: attachment policy. Same nil-tolerant init as ingestion-email.
	atCfg := ingest.FromEnvAttachments(os.Getenv)
	store, storeErr := newStorageClient()
	if storeErr != nil {
		logger.Warn().Err(storeErr).Msg("minio client init; attachments disabled (will fail-closed)")
	}
	scanner, _ := ingest.NewClamdFromEnv()
	ingest.LogScannerStatus(&logger, scanner)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleHealth)
	mux.HandleFunc("GET /webhook/whatsapp", handleVerify(verifyToken, logger))
	mux.Handle("POST /webhook/whatsapp", handleInbound(pool, producer, rds, spamCfg, atCfg, store, scanner, appSecret, logger))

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

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func handleVerify(expectedToken string, logger zerolog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mode := r.URL.Query().Get("hub.mode")
		token := r.URL.Query().Get("hub.verify_token")
		challenge := r.URL.Query().Get("hub.challenge")
		if mode != "subscribe" || token != expectedToken {
			logger.Warn().Str("mode", mode).Msg("whatsapp verify rejected")
			httpx.WriteError(w, http.StatusForbidden, "forbidden", "")
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(challenge))
	}
}

// ---------- inbound webhook ----------

// whatsappMedia is the inline media envelope. Mirrors Meta's `image` /
// `audio` / `document` / `video` shapes with our own `content_base64`
// instead of the production `id`-then-CDN-fetch dance.
type whatsappMedia struct {
	Filename      string `json:"filename,omitempty"`
	MimeType      string `json:"mime_type"`
	Caption       string `json:"caption,omitempty"`
	ContentBase64 string `json:"content_base64,omitempty"`
}

// whatsappMessage is one entry of the change.value.messages array. Lifted
// out of the anonymous struct so helpers can take *whatsappMessage cleanly.
type whatsappMessage struct {
	From      string `json:"from"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Text      struct {
		Body string `json:"body"`
	} `json:"text"`
	// P1b — non-text Meta message types. Real Meta delivers a `media_id`
	// (CDN fetch with bearer token, slide-deck item); for the demo we
	// accept an inline content_base64 that the test caller / SDK populates.
	Image    *whatsappMedia `json:"image,omitempty"`
	Audio    *whatsappMedia `json:"audio,omitempty"`
	Document *whatsappMedia `json:"document,omitempty"`
	Video    *whatsappMedia `json:"video,omitempty"`
	Voice    *whatsappMedia `json:"voice,omitempty"`
}

type whatsappWebhook struct {
	Object string `json:"object"`
	Entry  []struct {
		ID      string `json:"id"`
		Changes []struct {
			Value struct {
				Metadata struct {
					DisplayPhoneNumber string `json:"display_phone_number"`
					PhoneNumberID      string `json:"phone_number_id"`
				} `json:"metadata"`
				Contacts []struct {
					Profile struct {
						Name string `json:"name"`
					} `json:"profile"`
					WaID string `json:"wa_id"`
				} `json:"contacts"`
				Messages []whatsappMessage `json:"messages"`
			} `json:"value"`
			Field string `json:"field"`
		} `json:"changes"`
	} `json:"entry"`
}

func handleInbound(
	pool *pgxpool.Pool,
	producer *kafka.Producer,
	rds *redis.Client,
	spamCfg ingest.SpamConfig,
	atCfg ingest.AttachmentConfig,
	store *storage.Client,
	scanner ingest.Scanner,
	appSecret string,
	logger zerolog.Logger,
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

		if appSecret != "" {
			if !verifySignature(r.Header.Get("X-Hub-Signature-256"), appSecret, body) {
				l.Warn().Msg("invalid X-Hub-Signature-256")
				httpx.WriteError(w, http.StatusUnauthorized, "invalid_signature", "")
				return
			}
		}

		var payload whatsappWebhook
		if err := json.Unmarshal(body, &payload); err != nil {
			l.Warn().Err(err).Msg("unmarshal whatsapp payload")
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}

		traceID := httpx.TraceIDFromContext(ctx)
		published, dupes, errs := publishMessages(ctx, pool, producer, rds, spamCfg, atCfg, store, scanner, &payload, traceID, l)
		l.Info().
			Int("published", published).
			Int("duplicates_skipped", dupes).
			Int("errors", errs).
			Msg("inbound processed")

		w.WriteHeader(http.StatusNoContent)
	})
}

func publishMessages(
	ctx context.Context,
	pool *pgxpool.Pool,
	producer *kafka.Producer,
	rds *redis.Client,
	spamCfg ingest.SpamConfig,
	atCfg ingest.AttachmentConfig,
	store *storage.Client,
	scanner ingest.Scanner,
	payload *whatsappWebhook,
	traceID string,
	logger *zerolog.Logger,
) (int, int, int) {
	published, dupes, errs := 0, 0, 0
	for _, entry := range payload.Entry {
		for _, change := range entry.Changes {
			for _, msg := range change.Value.Messages {
				// P1b: collect any inline media on this message. Caption (or
				// the text body for text messages) becomes the textual content.
				bodyText, media := extractMessageContent(&msg)
				if bodyText == "" && len(media) == 0 {
					// Genuinely empty message types (reactions, deliveries) —
					// not a complaint signal. Skip without shadowing.
					continue
				}

				// M20 spam gate. Drop-to-shadow ahead of the dedup claim
				// so rate-capped junk doesn't pollute the dedup table.
				if d := ingest.CheckSpamPolicy(ctx, rds, spamCfg, ingest.SpamInput{
					Channel:   events.ChannelWhatsApp,
					SenderKey: msg.From,
					Body:      bodyText,
				}); !d.Allow {
					ingest.RecordShadow(ctx, pool, events.ChannelWhatsApp, msg.ID, d.Reason,
						map[string]any{
							"subreason": d.Subreason,
							"detail":    d.Detail,
							"message":   sanitisedWhatsAppMessage(&msg),
						}, logger)
					logger.Info().Str("wamid", msg.ID).Str("reason", d.Reason).
						Str("subreason", d.Subreason).Msg("spam policy drop")
					dupes++ // reuse "dropped" counter for the summary log
					continue
				}

				dedupKey := computeDedupKey(events.ChannelWhatsApp, msg.ID)
				fresh, err := claimDedupKey(ctx, pool, dedupKey, events.ChannelWhatsApp, msg.ID)
				if err != nil {
					// DB error — log and fall through to publish (better to risk a
					// duplicate than to drop the inbound).
					logger.Error().Err(err).Str("wamid", msg.ID).Msg("dedup claim failed; publishing anyway")
				} else if !fresh {
					recordShadow(ctx, pool, events.ChannelWhatsApp, msg.ID, "duplicate", sanitisedWhatsAppMessage(&msg), logger)
					logger.Info().Str("wamid", msg.ID).Msg("duplicate webhook event; skipped")
					dupes++
					continue
				}

				// P1b: run the attachment policy against the media items.
				accepted, rejected, fatal, atErr := runAttachmentPolicy(ctx, store, scanner, atCfg, events.ChannelWhatsApp, media, logger)
				if atErr != nil {
					logger.Error().Err(atErr).Str("wamid", msg.ID).Msg("attachment policy")
					errs++
					continue
				}
				if fatal != nil {
					ingest.RecordShadow(ctx, pool, events.ChannelWhatsApp, msg.ID, ingest.ReasonAttachmentRejected,
						map[string]any{
							"subreason":           ingest.SubreasonMalware,
							"detail":              fatal.Detail,
							"dropped_attachments": []ingest.RejectedAttachment{fatal.Source},
							"message":             sanitisedWhatsAppMessage(&msg),
						}, logger)
					logger.Warn().
						Str("wamid", msg.ID).
						Str("virus", fatal.Detail).
						Msg("attachment_malware_blocked")
					dupes++ // counted as a "drop" in the summary
					continue
				}
				if len(rejected) > 0 {
					ingest.RecordShadow(ctx, pool, events.ChannelWhatsApp, msg.ID, ingest.ReasonAttachmentRejected,
						map[string]any{
							"subreason":           ingest.FormatRejections(rejected),
							"dropped_attachments": rejected,
							"detail":              "per-item drops; survivors published",
						}, logger)
					logger.Info().
						Str("wamid", msg.ID).
						Int("dropped", len(rejected)).
						Int("accepted", len(accepted)).
						Msg("attachment policy partial reject")
				}

				phone := msg.From
				ts := parseUnixTimestamp(msg.Timestamp)
				envelope := &events.Envelope{
					EventID:       uuid.NewString(),
					EventType:     "complaints.raw",
					SchemaVersion: "1.0",
					OccurredAt:    ts,
					ProducedAt:    time.Now().UTC(),
					ProducedBy:    "ingestion-whatsapp",
					TraceID:       traceID,
					CorrelationID: msg.ID,
					TenantID:      "ubi",
					Payload: events.ComplaintsRawPayload{
						Channel:          events.ChannelWhatsApp,
						ChannelMessageID: msg.ID,
						ReceivedAt:       ts,
						Sender:           events.Sender{Phone: &phone},
						Content:          events.Content{Text: bodyText, Attachments: accepted},
						RawMetadata: map[string]any{
							"phone_number_id":      change.Value.Metadata.PhoneNumberID,
							"display_phone_number": change.Value.Metadata.DisplayPhoneNumber,
							"entry_id":             entry.ID,
							"dedup_key":            dedupKey,
							"message_type":         msg.Type,
						},
						// Ops Spec §3 Rule 2: each business number has one
						// thread per customer, keyed by wa_id (msg.From).
						ExternalThreadID: phone,
					},
				}
				if err := producer.Publish(ctx, events.TopicComplaintsRaw, envelope); err != nil {
					logger.Error().Err(err).Str("wamid", msg.ID).Msg("kafka publish")
					errs++
					continue
				}
				published++
			}
		}
	}
	return published, dupes, errs
}

// extractMessageContent unifies the text-or-media shapes Meta delivers.
// Returns the textual body (caption for media) and any inline media items.
// For text-only messages media is nil; for media-only messages the text
// is the caption (or empty).
func extractMessageContent(m *whatsappMessage) (string, []whatsappMedia) {
	switch m.Type {
	case "text":
		return m.Text.Body, nil
	}
	media := make([]whatsappMedia, 0, 1)
	caption := ""
	for _, slot := range []*whatsappMedia{m.Image, m.Audio, m.Document, m.Video, m.Voice} {
		if slot == nil {
			continue
		}
		media = append(media, *slot)
		if caption == "" {
			caption = slot.Caption
		}
	}
	return caption, media
}

// runAttachmentPolicy decodes WhatsApp's inline media envelope and runs the
// shared P1b helper. Each adapter owns its inbound shape; this thin wrapper
// keeps the call site in publishMessages readable.
func runAttachmentPolicy(
	ctx context.Context,
	store *storage.Client,
	scanner ingest.Scanner,
	cfg ingest.AttachmentConfig,
	channel string,
	items []whatsappMedia,
	logger *zerolog.Logger,
) ([]events.Attachment, []ingest.RejectedAttachment, *ingest.FatalAttachment, error) {
	if len(items) == 0 {
		return nil, nil, nil, nil
	}
	inbound := make([]ingest.Inbound, 0, len(items))
	var preRejected []ingest.RejectedAttachment
	for _, m := range items {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(m.ContentBase64))
		if err != nil {
			preRejected = append(preRejected, ingest.RejectedAttachment{
				Filename:  m.Filename,
				Declared:  m.MimeType,
				Subreason: ingest.SubreasonEmptyPayload,
				Detail:    "invalid base64",
			})
			continue
		}
		inbound = append(inbound, ingest.Inbound{
			Filename:            m.Filename,
			DeclaredContentType: m.MimeType,
			Body:                raw,
		})
	}
	decision, err := ingest.Process(ctx, cfg, scanner, store, channel, time.Now().UTC(), inbound)
	if err != nil {
		logger.Error().Err(err).Str("channel", channel).Msg("attachment store failed")
		return nil, nil, nil, fmt.Errorf("attachment store: %w", err)
	}
	return decision.Accepted, append(preRejected, decision.Rejected...), decision.Fatal, nil
}

// sanitisedWhatsAppMessage produces a shadow-safe view of a message: keeps
// the metadata but strips any inline base64 bytes so a rejected blob never
// re-lands in the database.
func sanitisedWhatsAppMessage(m *whatsappMessage) map[string]any {
	out := map[string]any{
		"from":      m.From,
		"id":        m.ID,
		"timestamp": m.Timestamp,
		"type":      m.Type,
		"text":      m.Text.Body,
	}
	media := map[string]any{}
	for name, slot := range map[string]*whatsappMedia{
		"image": m.Image, "audio": m.Audio, "document": m.Document, "video": m.Video, "voice": m.Voice,
	} {
		if slot == nil {
			continue
		}
		media[name] = map[string]any{
			"filename":  slot.Filename,
			"mime_type": slot.MimeType,
			"caption":   slot.Caption,
			"size_b64":  len(slot.ContentBase64),
		}
	}
	if len(media) > 0 {
		out["media"] = media
	}
	return out
}

// newStorageClient mirrors the ingestion-email helper. Lives here too so the
// adapter binary stays self-contained.
func newStorageClient() (*storage.Client, error) {
	cfg, err := storage.FromEnv()
	if err != nil {
		return nil, err
	}
	return storage.New(cfg)
}

// computeDedupKey produces the canonical idempotency key for a raw event
// (Ops Spec §1). sha256 hex of "<channel>:<external_message_id>".
func computeDedupKey(channel, externalID string) string {
	h := sha256.New()
	h.Write([]byte(channel))
	h.Write([]byte{':'})
	h.Write([]byte(externalID))
	return hex.EncodeToString(h.Sum(nil))
}

// claimDedupKey inserts into complaints_raw_dedup; returns true if this is
// the first time we've seen this key (i.e. we should publish), false if it
// already existed (duplicate). DB errors are surfaced so the caller can
// decide whether to fall through.
func claimDedupKey(ctx context.Context, pool *pgxpool.Pool, key, channel, externalID string) (bool, error) {
	tag, err := pool.Exec(ctx, `
		INSERT INTO complaints_raw_dedup (dedup_key, channel, external_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (dedup_key) DO NOTHING`,
		key, channel, externalID,
	)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// recordShadow logs a dropped raw event into complaints_shadow. Best-effort
// — failure here doesn't change the outcome for the caller.
func recordShadow(
	ctx context.Context,
	pool *pgxpool.Pool,
	channel, externalID, reason string,
	original any,
	logger *zerolog.Logger,
) {
	payload, err := json.Marshal(original)
	if err != nil {
		payload = []byte(`{}`)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO complaints_shadow (channel, external_id, reason, payload)
		VALUES ($1, $2, $3, $4::jsonb)`,
		channel, externalID, reason, payload,
	); err != nil {
		logger.Warn().Err(err).Msg("shadow insert failed")
	}
}

func verifySignature(header, appSecret string, body []byte) bool {
	const prefix = "sha256="
	if len(header) <= len(prefix) || header[:len(prefix)] != prefix {
		return false
	}
	got, err := hex.DecodeString(header[len(prefix):])
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(appSecret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), got)
}

func parseUnixTimestamp(s string) time.Time {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Now().UTC()
	}
	return time.Unix(n, 0).UTC()
}
