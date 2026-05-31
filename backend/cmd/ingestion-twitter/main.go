// ingestion-twitter: Twitter / X DM webhook adapter.
//
// Speaks the Twitter Account Activity API webhook shape:
//
//   GET  /webhook/twitter?crc_token=...      -> base64(HMAC-SHA256(token, secret))
//   POST /webhook/twitter   with body of the form
//     { "for_user_id": "...",
//       "direct_message_events": [{...}],
//       "users": {"<id>": {"id": "<id>", "screen_name": "alice"}} }
//
// We only consume DMs (channel="twitter_dm" — already in the channel enum).
// Public mentions are out of scope (Ops Spec backlog, deferred).
//
// Spam cap applies (Redis token bucket via internal/ingest.CheckSpamPolicy).
// Auto-reply detection also runs — Twitter has rudimentary autoresponders
// some businesses use, and the body-regex pack catches the common forms.
package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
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

	logger := log.New("ingestion-twitter")

	appSecret := os.Getenv("TWITTER_APP_SECRET")
	if appSecret == "" {
		logger.Warn().Msg("TWITTER_APP_SECRET empty; signature verification disabled (dev only)")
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

	// Optional Redis for spam cap. Fail-open if unconfigured / unreachable.
	var rds *redis.Client
	if r, err := ingest.NewRedisClient(os.Getenv("REDIS_URL")); err == nil {
		rds = r
		defer func() { _ = r.Close() }()
	} else {
		logger.Warn().Err(err).Msg("redis client init; spam rate-cap disabled")
	}
	spamCfg := ingest.FromEnvSpam(os.Getenv)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.Handle("GET /webhook/twitter", handleCRC(appSecret, logger))
	mux.Handle("POST /webhook/twitter", handleInbound(pool, producer, rds, spamCfg, appSecret, logger))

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

// ----- CRC handshake -------------------------------------------------------
//
// Twitter pings the webhook with ?crc_token=<random> and expects back
// {"response_token":"sha256=<base64(HMAC-SHA256(token, consumer_secret))>"}.
// We implement it even though we're not subscribing to real Twitter — it
// makes the demo curl payloads realistic and is ~10 lines.

func handleCRC(secret string, _ zerolog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.URL.Query().Get("crc_token")
		if token == "" {
			httpx.WriteError(w, http.StatusBadRequest, "missing_crc_token", "")
			return
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(token))
		resp := "sha256=" + base64.StdEncoding.EncodeToString(mac.Sum(nil))
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"response_token": resp})
	})
}

// ----- DM inbound ----------------------------------------------------------

type twitterWebhook struct {
	ForUserID           string                     `json:"for_user_id"`
	DirectMessageEvents []twitterDMEvent           `json:"direct_message_events"`
	Users               map[string]twitterUserInfo `json:"users"`
}

type twitterDMEvent struct {
	Type             string `json:"type"`
	ID               string `json:"id"`
	CreatedTimestamp string `json:"created_timestamp"` // ms since epoch
	MessageCreate    struct {
		SenderID string `json:"sender_id"`
		Target   struct {
			RecipientID string `json:"recipient_id"`
		} `json:"target"`
		MessageData struct {
			Text string `json:"text"`
		} `json:"message_data"`
	} `json:"message_create"`
}

type twitterUserInfo struct {
	ID         string `json:"id"`
	ScreenName string `json:"screen_name"`
	Name       string `json:"name"`
}

func handleInbound(
	pool *pgxpool.Pool,
	producer *kafka.Producer,
	rds *redis.Client,
	spamCfg ingest.SpamConfig,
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
			if !verifyTwitterSignature(r.Header.Get("X-Twitter-Webhooks-Signature"), secret, body) {
				l.Warn().Msg("invalid X-Twitter-Webhooks-Signature")
				httpx.WriteError(w, http.StatusUnauthorized, "invalid_signature", "")
				return
			}
		}

		var payload twitterWebhook
		if err := json.Unmarshal(body, &payload); err != nil {
			l.Warn().Err(err).Msg("unmarshal twitter payload")
			httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "")
			return
		}

		published, dropped := 0, 0
		for _, ev := range payload.DirectMessageEvents {
			if ev.Type != "message_create" || ev.ID == "" {
				continue
			}
			senderID := ev.MessageCreate.SenderID
			if senderID == payload.ForUserID {
				// Echo of an outbound DM — skip.
				continue
			}
			text := strings.TrimSpace(ev.MessageCreate.MessageData.Text)
			if text == "" {
				continue
			}

			// Spam policy first — drop-to-shadow without claiming dedup so
			// we don't poison the dedup table with rate-capped junk.
			decision := ingest.CheckSpamPolicy(ctx, rds, spamCfg, ingest.SpamInput{
				Channel:   "twitter_dm",
				SenderKey: senderID,
				Body:      text,
			})
			if !decision.Allow {
				ingest.RecordShadow(ctx, pool, "twitter_dm", ev.ID, decision.Reason,
					map[string]any{
						"subreason": decision.Subreason,
						"detail":    decision.Detail,
						"event":     ev,
					}, l)
				dropped++
				continue
			}

			dedupKey := ingest.DedupKey("twitter_dm", ev.ID)
			fresh, err := ingest.ClaimDedupKey(ctx, pool, dedupKey, "twitter_dm", ev.ID)
			if err != nil {
				l.Error().Err(err).Str("dm_id", ev.ID).Msg("dedup claim failed; publishing anyway")
			} else if !fresh {
				ingest.RecordShadow(ctx, pool, "twitter_dm", ev.ID, "duplicate", ev, l)
				dropped++
				continue
			}

			info := payload.Users[senderID]
			handle := strings.TrimSpace(info.ScreenName)
			receivedAt := parseTwitterTime(ev.CreatedTimestamp)

			sender := events.Sender{}
			if handle != "" {
				sender.TwitterHandle = &handle
			}
			if info.Name != "" {
				n := info.Name
				sender.RawDisplayName = &n
			}

			envelope := &events.Envelope{
				EventID:       uuid.NewString(),
				EventType:     "complaints.raw",
				SchemaVersion: "1.0",
				OccurredAt:    receivedAt,
				ProducedAt:    time.Now().UTC(),
				ProducedBy:    "ingestion-twitter",
				TraceID:       httpx.TraceIDFromContext(ctx),
				CorrelationID: ev.ID,
				TenantID:      "ubi",
				Payload: events.ComplaintsRawPayload{
					Channel:          "twitter_dm",
					ChannelMessageID: ev.ID,
					ReceivedAt:       receivedAt,
					Sender:           sender,
					Content:          events.Content{Text: text},
					RawMetadata: map[string]any{
						"twitter_user_id":     senderID,
						"twitter_screen_name": handle,
						"for_user_id":         payload.ForUserID,
						"dedup_key":           dedupKey,
					},
					// Stable per-sender thread key. We use the numeric
					// user_id so a screen-name change doesn't fork the
					// conversation.
					ExternalThreadID: "twitter_dm:" + senderID,
				},
			}
			if err := producer.Publish(ctx, events.TopicComplaintsRaw, envelope); err != nil {
				l.Error().Err(err).Str("dm_id", ev.ID).Msg("kafka publish")
				continue
			}
			published++
		}

		l.Info().
			Int("published", published).
			Int("dropped", dropped).
			Int("events", len(payload.DirectMessageEvents)).
			Msg("twitter webhook processed")
		w.WriteHeader(http.StatusNoContent)
	})
}

// ----- helpers -------------------------------------------------------------

func parseTwitterTime(ms string) time.Time {
	if ms == "" {
		return time.Now().UTC()
	}
	n, err := strconv.ParseInt(ms, 10, 64)
	if err != nil {
		return time.Now().UTC()
	}
	return time.UnixMilli(n).UTC()
}

// verifyTwitterSignature checks the X-Twitter-Webhooks-Signature header,
// which is sha256=<base64(HMAC-SHA256(body, consumer_secret))>.
func verifyTwitterSignature(header, secret string, body []byte) bool {
	const prefix = "sha256="
	if !strings.HasPrefix(header, prefix) {
		return false
	}
	got, err := base64.StdEncoding.DecodeString(header[len(prefix):])
	if err != nil {
		// Some senders send hex; tolerate it.
		got, err = hex.DecodeString(header[len(prefix):])
		if err != nil {
			return false
		}
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), got)
}
