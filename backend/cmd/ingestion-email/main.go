// ingestion-email: inbound-email webhook receiver (SendGrid-style).
//
// Real production senders (SendGrid, Postmark, Mailgun) POST inbound
// emails as JSON or multipart. We accept a minimal JSON shape that
// every provider can be normalised to before the call:
//
//   {
//     "message_id": "<MIME Message-Id>",      // required, idempotency anchor
//     "from":       "alice@example.com",      // required
//     "to":         "complaints@samadhan.in",
//     "subject":    "Failed UPI on Tuesday",
//     "text":       "...plain body...",
//     "html":       "<html>...</html>",       // optional
//     "received_at":"2026-05-18T12:34:56Z"    // optional; defaults to now
//   }
//
// HMAC verification follows the WhatsApp service: optional in dev,
// enforced when EMAIL_WEBHOOK_SECRET is set.
//
// Flow: dedup_key = sha256("email:" + message_id) -> claim ->
// publish complaints.raw.v1 (channel=email) on first claim,
// shadow-log + 204 on duplicate.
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
	// Body cap must comfortably exceed ATTACHMENT_MAX_TOTAL_BYTES (default
	// 25 MiB) + base64 overhead (33%) + JSON envelope. 40 MiB covers a
	// fully-loaded payload at the configured per-message cap.
	maxBodySize = 40 << 20
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New("ingestion-email")

	webhookSecret := os.Getenv("EMAIL_WEBHOOK_SECRET")
	if webhookSecret == "" {
		logger.Warn().Msg("EMAIL_WEBHOOK_SECRET empty; signature verification disabled (dev only)")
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

	// M20: optional Redis for spam rate-cap + RFC 3834 auto-reply gate.
	var rds *redis.Client
	if r, err := ingest.NewRedisClient(os.Getenv("REDIS_URL")); err == nil {
		rds = r
		defer func() { _ = r.Close() }()
	} else {
		logger.Warn().Err(err).Msg("redis client init; spam rate-cap disabled")
	}
	spamCfg := ingest.FromEnvSpam(os.Getenv)

	// P1b: attachment policy. Store + scanner are optional in dev (the
	// helper rejects every attachment fail-closed when scanner is nil).
	// Adapters with attachments wired but no clamd still ingest the textual
	// complaint cleanly.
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
	mux.Handle("POST /webhook/email", handleInbound(pool, producer, rds, spamCfg, atCfg, store, scanner, webhookSecret, logger))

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

	// Optional IMAP poller: feeds the same publishEmail path from a real
	// mailbox, so the email round-trip works without a public webhook URL.
	if icfg := imapConfigFromEnv(os.Getenv); icfg.host != "" {
		publish := func(wh *emailWebhook) error {
			return publishEmail(ctx, pool, producer, store, scanner, atCfg, wh, uuid.NewString(), &logger)
		}
		go runIMAPPoller(ctx, icfg, publish, &logger)
		logger.Info().Str("imap_host", icfg.host).Dur("interval", icfg.interval).Msg("IMAP poller enabled")
	}

	<-ctx.Done()
	logger.Info().Msg("shutdown signal received")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error().Err(err).Msg("graceful shutdown failed")
		os.Exit(1)
	}
}

// ---------- inbound webhook ----------

type emailWebhook struct {
	MessageID  string `json:"message_id"`
	From       string `json:"from"`
	To         string `json:"to"`
	Subject    string `json:"subject"`
	Text       string `json:"text"`
	HTML       string `json:"html,omitempty"`
	ReceivedAt string `json:"received_at,omitempty"`
	// RFC 5322 threading headers. SendGrid / Postmark / Mailgun all surface
	// these on inbound webhooks; they're optional here because the bank's
	// first contact from a customer naturally has neither set.
	InReplyTo  string `json:"in_reply_to,omitempty"`  // single Message-Id
	References string `json:"references,omitempty"`   // space-separated list
	// RFC 3834 auto-reply marker. When set to anything other than empty or
	// "no" we drop the email to complaints_shadow with reason='auto_reply'
	// (subreason=header). Production gateways surface this from the MIME
	// `Auto-Submitted:` header; the dev curl payloads set it directly.
	AutoSubmitted string `json:"auto_submitted,omitempty"`
	// P1b: inline base64 attachments. Every inbound-email provider (SendGrid,
	// Postmark, Mailgun) ships attachments base64-encoded inside the webhook
	// JSON. The policy gate (size + MIME + clamd) runs against these bytes
	// before publish.
	Attachments []emailAttachment `json:"attachments,omitempty"`
}

type emailAttachment struct {
	Filename      string `json:"filename"`
	ContentType   string `json:"content_type"`
	ContentBase64 string `json:"content_base64"`
}

func handleInbound(
	pool *pgxpool.Pool,
	producer *kafka.Producer,
	rds *redis.Client,
	spamCfg ingest.SpamConfig,
	atCfg ingest.AttachmentConfig,
	store *storage.Client,
	scanner ingest.Scanner,
	secret string,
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

		if secret != "" {
			if !verifySignature(r.Header.Get("X-Samadhan-Signature"), secret, body) {
				l.Warn().Msg("invalid X-Samadhan-Signature")
				httpx.WriteError(w, http.StatusUnauthorized, "invalid_signature", "")
				return
			}
		}

		var payload emailWebhook
		if err := json.Unmarshal(body, &payload); err != nil {
			l.Warn().Err(err).Msg("unmarshal email payload")
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}
		if err := validateEmail(&payload); err != nil {
			l.Warn().Err(err).Msg("validate email")
			httpx.WriteError(w, http.StatusBadRequest, "invalid_payload", err.Error())
			return
		}

		// M20 spam gate (auto-reply via header > regex, then rate cap).
		bodyText := composeBody(&payload)
		decision := ingest.CheckSpamPolicy(ctx, rds, spamCfg, ingest.SpamInput{
			Channel:             events.ChannelEmail,
			SenderKey:           ingest.NormaliseEmailSender(payload.From),
			Body:                bodyText,
			AutoSubmittedHeader: payload.AutoSubmitted,
		})
		if !decision.Allow {
			ingest.RecordShadow(ctx, pool, events.ChannelEmail, payload.MessageID, decision.Reason,
				map[string]any{
					"subreason": decision.Subreason,
					"detail":    decision.Detail,
					"payload":   payload,
				}, l)
			l.Info().
				Str("message_id", payload.MessageID).
				Str("reason", decision.Reason).
				Str("subreason", decision.Subreason).
				Msg("spam policy drop")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		traceID := httpx.TraceIDFromContext(ctx)
		if err := publishEmail(ctx, pool, producer, store, scanner, atCfg, &payload, traceID, l); err != nil {
			l.Error().Err(err).Str("message_id", payload.MessageID).Msg("publish failed")
			httpx.WriteError(w, http.StatusInternalServerError, "publish_failed", "")
			return
		}

		w.WriteHeader(http.StatusNoContent)
	})
}

func validateEmail(p *emailWebhook) error {
	if p.MessageID == "" {
		return errors.New("message_id is required")
	}
	if p.From == "" {
		return errors.New("from is required")
	}
	if p.Subject == "" && p.Text == "" {
		return errors.New("either subject or text is required")
	}
	return nil
}

func publishEmail(
	ctx context.Context,
	pool *pgxpool.Pool,
	producer *kafka.Producer,
	store *storage.Client,
	scanner ingest.Scanner,
	atCfg ingest.AttachmentConfig,
	p *emailWebhook,
	traceID string,
	logger *zerolog.Logger,
) error {
	dedupKey := ingest.DedupKey(events.ChannelEmail, p.MessageID)
	fresh, err := ingest.ClaimDedupKey(ctx, pool, dedupKey, events.ChannelEmail, p.MessageID)
	if err != nil {
		// DB error — fall through to publish (better a duplicate than a dropped complaint).
		logger.Error().Err(err).Str("message_id", p.MessageID).Msg("dedup claim failed; publishing anyway")
	} else if !fresh {
		ingest.RecordShadow(ctx, pool, events.ChannelEmail, p.MessageID, "duplicate", p, logger)
		logger.Info().Str("message_id", p.MessageID).Msg("duplicate webhook event; skipped")
		return nil
	}

	from := strings.TrimSpace(p.From)
	receivedAt := parseTime(p.ReceivedAt)
	// Body: subject as a header line + plain text (or HTML stripped down).
	body := composeBody(p)

	// P1b: run the attachment policy. The textual complaint always rides
	// on the event; rejected items become shadow telemetry; malware drops
	// the whole message (per Ops Spec §3 hybrid rule).
	accepted, rejected, fatal, atErr := runAttachmentPolicy(ctx, store, scanner, atCfg, events.ChannelEmail, p.Attachments, logger)
	if atErr != nil {
		// Persisting to MinIO failed — emit a 5xx so the sender retries.
		return fmt.Errorf("attachment policy: %w", atErr)
	}
	if fatal != nil {
		// Whole-message drop. Sanitised shadow row (no bytes) + log; no Kafka.
		ingest.RecordShadow(ctx, pool, events.ChannelEmail, p.MessageID, ingest.ReasonAttachmentRejected,
			map[string]any{
				"subreason":            ingest.SubreasonMalware,
				"detail":               fatal.Detail,
				"dropped_attachments":  []ingest.RejectedAttachment{fatal.Source},
				"payload":              sanitisedEmailForShadow(p),
			}, logger)
		logger.Warn().
			Str("message_id", p.MessageID).
			Str("virus", fatal.Detail).
			Msg("attachment_malware_blocked")
		return nil
	}
	if len(rejected) > 0 {
		// Per-attachment drops — log + shadow but proceed with survivors.
		ingest.RecordShadow(ctx, pool, events.ChannelEmail, p.MessageID, ingest.ReasonAttachmentRejected,
			map[string]any{
				"subreason":           ingest.FormatRejections(rejected),
				"dropped_attachments": rejected,
				"detail":              "per-item drops; survivors published",
			}, logger)
		logger.Info().
			Str("message_id", p.MessageID).
			Int("dropped", len(rejected)).
			Int("accepted", len(accepted)).
			Msg("attachment policy partial reject")
	}

	envelope := &events.Envelope{
		EventID:       uuid.NewString(),
		EventType:     "complaints.raw",
		SchemaVersion: "1.0",
		OccurredAt:    receivedAt,
		ProducedAt:    time.Now().UTC(),
		ProducedBy:    "ingestion-email",
		TraceID:       traceID,
		CorrelationID: p.MessageID,
		TenantID:      "ubi",
		Payload: events.ComplaintsRawPayload{
			Channel:          events.ChannelEmail,
			ChannelMessageID: p.MessageID,
			ReceivedAt:       receivedAt,
			Sender:           events.Sender{Email: &from},
			Content:          events.Content{Text: body, Attachments: accepted},
			RawMetadata: map[string]any{
				"subject":     p.Subject,
				"to":          p.To,
				"dedup_key":   dedupKey,
				"in_reply_to": p.InReplyTo,
				"references":  p.References,
			},
			// Ops Spec §3 Rule 2: thread by RFC 5322 reply chain.
			ExternalThreadID: emailThreadID(p),
		},
	}
	if err := producer.Publish(ctx, events.TopicComplaintsRaw, envelope); err != nil {
		return err
	}
	logger.Info().
		Str("message_id", p.MessageID).
		Str("from", from).
		Int("body_chars", len(body)).
		Int("attachments_accepted", len(accepted)).
		Int("attachments_dropped", len(rejected)).
		Msg("email published")
	return nil
}

// runAttachmentPolicy decodes the inbound shape (base64 inline) and runs
// the shared P1b policy. Splitting it out keeps publishEmail readable and
// makes the same shape reusable from the ingestion-whatsapp call site below.
func runAttachmentPolicy(
	ctx context.Context,
	store *storage.Client,
	scanner ingest.Scanner,
	cfg ingest.AttachmentConfig,
	channel string,
	items []emailAttachment,
	logger *zerolog.Logger,
) ([]events.Attachment, []ingest.RejectedAttachment, *ingest.FatalAttachment, error) {
	if len(items) == 0 {
		return nil, nil, nil, nil
	}
	inbound := make([]ingest.Inbound, 0, len(items))
	var preRejected []ingest.RejectedAttachment
	for _, a := range items {
		bytesPayload, err := base64.StdEncoding.DecodeString(strings.TrimSpace(a.ContentBase64))
		if err != nil {
			preRejected = append(preRejected, ingest.RejectedAttachment{
				Filename:  a.Filename,
				Declared:  a.ContentType,
				Subreason: ingest.SubreasonEmptyPayload,
				Detail:    "invalid base64",
			})
			continue
		}
		inbound = append(inbound, ingest.Inbound{
			Filename:            a.Filename,
			DeclaredContentType: a.ContentType,
			Body:                bytesPayload,
		})
	}
	decision, err := ingest.Process(ctx, cfg, scanner, store, channel, time.Now().UTC(), inbound)
	if err != nil {
		logger.Error().Err(err).Str("channel", channel).Msg("attachment store failed")
		return nil, nil, nil, err
	}
	rejected := append(preRejected, decision.Rejected...)
	return decision.Accepted, rejected, decision.Fatal, nil
}

// sanitisedEmailForShadow strips the raw base64 payloads so the shadow row
// never carries the bytes we just refused to store.
func sanitisedEmailForShadow(p *emailWebhook) map[string]any {
	light := make([]map[string]any, 0, len(p.Attachments))
	for _, a := range p.Attachments {
		light = append(light, map[string]any{
			"filename":     a.Filename,
			"content_type": a.ContentType,
			"size_b64":     len(a.ContentBase64),
		})
	}
	return map[string]any{
		"message_id":   p.MessageID,
		"from":         p.From,
		"subject":      p.Subject,
		"to":           p.To,
		"in_reply_to":  p.InReplyTo,
		"references":   p.References,
		"text_chars":   len(p.Text),
		"html_chars":   len(p.HTML),
		"received_at":  p.ReceivedAt,
		"attachments":  light,
	}
}

// emailThreadID returns the stable conversation handle (Ops Spec §3 Rule 2):
// the conversation ROOT, normalised (no angle brackets).
//
// References is ordered oldest→newest, so its first token is the original
// message every reply descends from — stable across every round-trip. We use
// that, NOT In-Reply-To: In-Reply-To points at the immediate parent, which on a
// reply-to-our-reply is one of OUR own outbound ids (`…@samadhan.in`) that no
// ticket is keyed on, so it would never match the original ticket. Fallbacks: a
// lone In-Reply-To if it isn't ours, else the message's own id (a first mail).
//
// Returns "" only if the webhook has no Message-Id at all (validateEmail
// guarantees one), so in practice every ticket gets a non-empty handle.
func emailThreadID(p *emailWebhook) string {
	if tokens := strings.Fields(p.References); len(tokens) > 0 {
		return normalizeMsgID(tokens[0])
	}
	if v := normalizeMsgID(p.InReplyTo); v != "" && !strings.HasSuffix(v, "@samadhan.in") {
		return v
	}
	return normalizeMsgID(p.MessageID)
}

// normalizeMsgID trims whitespace and the surrounding RFC 5322 angle brackets so
// a handle compares equal regardless of how each channel/provider quotes it
// (the IMAP envelope strips them; raw References headers keep them).
func normalizeMsgID(s string) string {
	return strings.Trim(strings.TrimSpace(s), "<>")
}

func composeBody(p *emailWebhook) string {
	subj := strings.TrimSpace(p.Subject)
	text := strings.TrimSpace(p.Text)
	if text == "" && p.HTML != "" {
		// Quick + safe: drop tags. Customer text is short enough that
		// strip-by-state is fine without a full HTML parser.
		text = stripHTML(p.HTML)
	}
	switch {
	case subj != "" && text != "":
		return "Subject: " + subj + "\n\n" + text
	case subj != "":
		return "Subject: " + subj
	default:
		return text
	}
}

func stripHTML(s string) string {
	var sb strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			sb.WriteRune(r)
		}
	}
	// Collapse runs of whitespace for readability.
	return strings.Join(strings.Fields(sb.String()), " ")
}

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

// newStorageClient builds the MinIO client from env. Returns nil when env
// vars are missing — the adapter logs a warning and runs without attachment
// support (the helper fails attachments closed when store is nil).
func newStorageClient() (*storage.Client, error) {
	cfg, err := storage.FromEnv()
	if err != nil {
		return nil, err
	}
	return storage.New(cfg)
}
