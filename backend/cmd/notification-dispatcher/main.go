// notification-dispatcher: the only writer of outbound_messages and the
// only producer of replies.sent.v1.
//
// Two entry points, one core path:
//
//   - Kafka consumer on replies.ready.v1  (auto_send=true messages only)
//   - HTTP POST /v1/internal/dispatch     (HITL sends, called by gateway)
//
// Both funnel through dispatch.Service.Dispatch, which is idempotent on
// the (ticket_id, draft_id, channel) triple. See backend/internal/dispatch
// for the design rationale.
package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rs/zerolog"

	"samadhan/backend/internal/contracts/events"
	"samadhan/backend/internal/db"
	"samadhan/backend/internal/dispatch"
	"samadhan/backend/internal/dispatch/channels"
	"samadhan/backend/internal/httpx"
	"samadhan/backend/internal/kafka"
	"samadhan/backend/internal/log"
)

const (
	listenAddr      = ":8080"
	shutdownTimeout = 30 * time.Second
	readHeaderLimit = 5 * time.Second
)

// requireInternalToken gates the dispatch endpoint on a shared secret supplied
// in the X-Internal-Token header. Constant-time compare so a wrong token leaks
// no timing signal.
func requireInternalToken(token string, next http.HandlerFunc) http.HandlerFunc {
	want := []byte(token)
	return func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("X-Internal-Token"))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "")
			return
		}
		next(w, r)
	}
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(),
		syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New("notification-dispatcher")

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

	registry, err := buildChannelRegistry(logger)
	if err != nil {
		logger.Fatal().Err(err).Msg("channel registry")
	}
	logger.Info().Strs("channels", registry.Names()).Msg("channel adapters registered")

	svc := dispatch.NewService(pool, producer, registry)

	// ---- HTTP (HITL entry point) -----------------------------------------
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"status":   "ok",
			"channels": registry.Names(),
		})
	})
	// The dispatch endpoint can send a final reply to a customer and resolve a
	// ticket — it is the trust boundary, not an open internal port. Require a
	// shared secret the gateway forwards on every call. Fail-open only when the
	// token is unset (logged loudly) so a dev who hasn't set it isn't bricked;
	// docker-compose sets a default so the deployed path is always authenticated.
	dispatchHandler := dispatch.NewHTTPHandler(svc)
	if token := os.Getenv("INTERNAL_DISPATCH_TOKEN"); token != "" {
		dispatchHandler = requireInternalToken(token, dispatchHandler)
		logger.Info().Msg("internal dispatch endpoint: token auth enabled")
	} else {
		logger.Warn().Msg("INTERNAL_DISPATCH_TOKEN unset — internal dispatch endpoint is UNAUTHENTICATED")
	}
	mux.HandleFunc("POST /v1/internal/dispatch", dispatchHandler)
	handler := httpx.RequestID(httpx.Recovery(httpx.AccessLog(logger)(mux)))

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderLimit,
	}

	var wg sync.WaitGroup
	wg.Go(func() {
		logger.Info().Str("addr", srv.Addr).Msg("http listening")
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error().Err(err).Msg("http server stopped unexpectedly")
			cancel()
		}
	})

	// ---- Kafka consumer (auto-send entry point) --------------------------
	consumer := dispatch.NewConsumer(svc, kcfg.Brokers)
	defer func() {
		if err := consumer.Close(); err != nil {
			logger.Error().Err(err).Msg("kafka consumer close")
		}
	}()

	wg.Go(func() {
		logger.Info().Msg("consuming replies.ready.v1")
		if err := consumer.Run(log.WithLogger(ctx, logger)); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error().Err(err).Msg("consumer stopped unexpectedly")
			cancel()
		}
	})

	// ---- Intake receipt (two-stage ack, stage 1) -------------------------
	// Instant numberless "we've received it" on complaints.identified, before
	// triage/materialise. StartFromLatest so a fresh deploy never replays
	// history and receipt-spams past customers.
	receiptH := &intakeReceiptHandler{pool: pool, registry: registry, logger: &logger}
	receiptCons := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers:     kcfg.Brokers,
		GroupID:     "notification-dispatcher-intake-receipt",
		Topic:       events.TopicComplaintsIdentified,
		StartOffset: kafka.StartFromLatest,
	}, receiptH.handle)
	defer func() {
		if err := receiptCons.Close(); err != nil {
			logger.Error().Err(err).Msg("intake-receipt consumer close")
		}
	}()
	wg.Go(func() {
		logger.Info().Msg("consuming complaints.identified.v1 (intake receipt)")
		if err := receiptCons.Run(log.WithLogger(ctx, logger)); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error().Err(err).Msg("intake-receipt consumer stopped unexpectedly")
			cancel()
		}
	})

	// ---- Conversation replies (ticketless: chit-chat / request / OTP / balance)
	// Sends customer-keyed and records the outbound touch on the conversation.
	convReplyH := &conversationReplyHandler{pool: pool, registry: registry, logger: &logger}
	convReplyCons := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers:     kcfg.Brokers,
		GroupID:     "notification-dispatcher-conversation-reply",
		Topic:       events.TopicConversationReplyReady,
		StartOffset: kafka.StartFromLatest,
	}, convReplyH.handle)
	defer func() {
		if err := convReplyCons.Close(); err != nil {
			logger.Error().Err(err).Msg("conversation-reply consumer close")
		}
	}()
	wg.Go(func() {
		logger.Info().Msg("consuming conversation.reply.ready.v1")
		if err := convReplyCons.Run(log.WithLogger(ctx, logger)); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error().Err(err).Msg("conversation-reply consumer stopped unexpectedly")
			cancel()
		}
	})

	<-ctx.Done()
	logger.Info().Msg("shutdown signal received")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error().Err(err).Msg("graceful http shutdown failed")
	}
	wg.Wait()
	logger.Info().Msg("bye")
}

// buildChannelRegistry wires the production-relevant adapters. Email goes
// through SMTP (Mailpit in dev). RBI CMS is a stub. WhatsApp is real when
// WHATSAPP_ACCESS_TOKEN + WHATSAPP_PHONE_NUMBER_ID are set (Graph API),
// otherwise it falls back to the stub so the stack still runs offline.
func buildChannelRegistry(logger zerolog.Logger) (*channels.Registry, error) {
	reg := channels.NewRegistry()
	reg.Register("whatsapp", buildWhatsAppAdapter(logger))
	reg.Register("rbi_cms", channels.NewRBICMS())

	emailAddr := strings.TrimSpace(os.Getenv("SMTP_ADDR"))
	if emailAddr == "" {
		emailAddr = "mailpit:1025"
	}
	emailFrom := strings.TrimSpace(os.Getenv("SMTP_FROM"))
	emailUser := strings.TrimSpace(os.Getenv("SMTP_USER"))
	email, err := channels.NewEmail(channels.EmailConfig{
		Addr: emailAddr,
		From: emailFrom,
		User: emailUser,
		Pass: os.Getenv("SMTP_PASS"),
	})
	if err != nil {
		return nil, err
	}
	reg.Register("email", email)
	logger.Info().Str("smtp_addr", emailAddr).Bool("smtp_auth", emailUser != "").Msg("email adapter ready")

	// Telegram is real when TELEGRAM_BOT_TOKEN is set; otherwise unregistered
	// (sends on that channel fail closed, same as any other absent adapter).
	if tok := strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")); tok != "" {
		tg, err := channels.NewTelegram(channels.TelegramConfig{BotToken: tok})
		if err != nil {
			return nil, err
		}
		reg.Register("telegram", tg)
		logger.Info().Msg("telegram adapter: real Bot API")
	} else {
		logger.Info().Msg("telegram adapter: disabled (set TELEGRAM_BOT_TOKEN to enable)")
	}
	return reg, nil
}

// buildWhatsAppAdapter returns the real Cloud API adapter when credentials
// are present, else the stub. Selection is logged so it's obvious at
// startup whether outbound WhatsApp will hit Meta or fake a wamid.
func buildWhatsAppAdapter(logger zerolog.Logger) channels.Channel {
	token := strings.TrimSpace(os.Getenv("WHATSAPP_ACCESS_TOKEN"))
	phoneID := strings.TrimSpace(os.Getenv("WHATSAPP_PHONE_NUMBER_ID"))
	if token == "" || phoneID == "" {
		logger.Info().Msg("whatsapp adapter: stub (set WHATSAPP_ACCESS_TOKEN + WHATSAPP_PHONE_NUMBER_ID for real Cloud API)")
		return channels.NewWhatsApp()
	}
	cloud, err := channels.NewWhatsAppCloud(channels.WhatsAppCloudConfig{
		AccessToken:   token,
		PhoneNumberID: phoneID,
		GraphVersion:  strings.TrimSpace(os.Getenv("WHATSAPP_GRAPH_VERSION")),
	})
	if err != nil {
		logger.Warn().Err(err).Msg("whatsapp cloud init failed; falling back to stub")
		return channels.NewWhatsApp()
	}
	logger.Info().Str("phone_number_id", phoneID).Msg("whatsapp adapter: real Cloud API")
	return cloud
}
