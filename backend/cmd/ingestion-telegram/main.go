// ingestion-telegram: long-poll the Telegram Bot API and publish each inbound
// message as complaints.raw.v1 (channel=telegram).
//
// Unlike the other channel adapters this is NOT a webhook receiver — it pulls
// updates with getUpdates long-polling, so it needs no public URL (works on a
// laptop behind NAT). It still reuses the shared ingest helpers (dedup, spam
// gate, attachment policy) and the same envelope/publish path, so everything
// downstream of complaints.raw is identical to every other channel.
//
// Identity is by PHONE, not chat_id: Telegram doesn't expose a sender's number
// in normal messages, so on /start the bot asks the user to tap a "share my
// number" button (request_contact). The shared number is cached (chat_id→phone
// in Redis) and attached as Sender.Phone on the next complaint, so identity-svc
// matches the customer against the bank's existing phone records. The chat_id
// itself is only the reply address — stored as external_thread_id (Ops Spec §3
// Rule 2); the dispatcher sends the reply there. Sender.TelegramID is still
// carried as a fallback anchor so a user who never shares a number is still a
// stable (anonymous) stub.
//
// Single instance only: Telegram rejects concurrent getUpdates pollers for the
// same bot. Fine for the demo; use setWebhook for HA.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
	pollTimeout     = 30 // seconds; getUpdates long-poll
	pollBackoff     = 3 * time.Second
	maxFileBytes    = 25 << 20 // download cap; ingest.Process enforces the real per-file policy
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	logger := log.New("ingestion-telegram")

	token := strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN"))
	if token == "" {
		logger.Fatal().Msg("TELEGRAM_BOT_TOKEN is required")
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

	var rds *redis.Client
	if r, err := ingest.NewRedisClient(os.Getenv("REDIS_URL")); err == nil {
		rds = r
		defer func() { _ = r.Close() }()
	} else {
		logger.Warn().Err(err).Msg("redis client init; spam rate-cap disabled")
	}
	spamCfg := ingest.FromEnvSpam(os.Getenv)

	atCfg := ingest.FromEnvAttachments(os.Getenv)
	store, storeErr := newStorageClient()
	if storeErr != nil {
		logger.Warn().Err(storeErr).Msg("minio client init; attachments disabled (will fail-closed)")
	}
	scanner, _ := ingest.NewClamdFromEnv()
	ingest.LogScannerStatus(&logger, scanner)

	apiBase := strings.TrimRight(strings.TrimSpace(os.Getenv("TELEGRAM_API_BASE")), "/")
	if apiBase == "" {
		apiBase = "https://api.telegram.org"
	}
	tg := &tgClient{
		http:    &http.Client{Timeout: (pollTimeout + 15) * time.Second},
		apiBase: apiBase,
		token:   token,
	}

	// Minimal /health so the docker healthcheck matches the other adapters.
	srv := healthServer(logger)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error().Err(err).Msg("health server stopped unexpectedly")
			cancel()
		}
	}()

	logger.Info().Str("api_base", apiBase).Msg("telegram long-poll starting")
	poll(ctx, tg, &deps{
		pool: pool, producer: producer, rds: rds, spamCfg: spamCfg,
		atCfg: atCfg, store: store, scanner: scanner, logger: &logger,
	})

	logger.Info().Msg("shutdown signal received")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()
	_ = srv.Shutdown(shutdownCtx)
}

type deps struct {
	pool     *pgxpool.Pool
	producer *kafka.Producer
	rds      *redis.Client
	spamCfg  ingest.SpamConfig
	atCfg    ingest.AttachmentConfig
	store    *storage.Client
	scanner  ingest.Scanner
	logger   *zerolog.Logger
}

func healthServer(logger zerolog.Logger) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	return &http.Server{Addr: listenAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
}

// poll is the long-poll loop. It advances the offset past every update it has
// seen (Telegram then drops them server-side), so a crash/restart never
// re-delivers acknowledged updates.
func poll(ctx context.Context, tg *tgClient, d *deps) {
	var offset int64
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		updates, err := tg.getUpdates(ctx, offset, pollTimeout)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			d.logger.Error().Err(err).Msg("getUpdates failed; backing off")
			select {
			case <-ctx.Done():
				return
			case <-time.After(pollBackoff):
			}
			continue
		}
		for i := range updates {
			u := &updates[i]
			offset = u.UpdateID + 1
			if u.Message == nil {
				continue
			}
			// Each update gets its own trace_id (no httpx middleware here).
			tid := uuid.NewString()
			ml := d.logger.With().Str("trace_id", tid).Logger()
			if err := route(ctx, tg, d, u.Message, tid, &ml); err != nil {
				ml.Error().Err(err).Int("message_id", u.Message.MessageID).Msg("handle update failed")
			}
		}
	}
}

const (
	tgPhoneTTL  = 24 * time.Hour
	startPrompt = "Welcome to Union Bank of India complaint support. To link your complaint to your account, please tap the button below to share your registered mobile number, then send your complaint."
	sharedOK    = "Thanks — your number is verified. Please type your complaint now and we'll register it."
)

// route dispatches an inbound update. Three kinds: a shared contact (capture
// the phone), a bot command (/start prompts for the number), or a complaint.
func route(ctx context.Context, tg *tgClient, d *deps, msg *tgMessage, tid string, logger *zerolog.Logger) error {
	chatID := strconv.FormatInt(msg.Chat.ID, 10)

	// 1. The user tapped "share my number".
	if msg.Contact != nil {
		return handleContact(ctx, tg, d, msg, chatID, logger)
	}
	// 2. /start (or any first contact) — ask for the number with a share button.
	if strings.TrimSpace(msg.Text) == "/start" {
		return tg.sendMessage(ctx, contactRequest(chatID, startPrompt))
	}
	// 3. Otherwise it's a complaint (publishTelegram drops other slash-commands).
	return publishTelegram(ctx, tg, d, msg, tid, logger)
}

// contactRequest builds a message carrying the request_contact share button.
func contactRequest(chatID, text string) sendMessageReq {
	return sendMessageReq{
		ChatID: chatID,
		Text:   text,
		ReplyMarkup: &replyKeyboard{
			Keyboard:        [][]keyboardButton{{{Text: "📱 Share my number", RequestContact: true}}},
			ResizeKeyboard:  true,
			OneTimeKeyboard: true,
		},
	}
}

// handleContact caches the shared phone (chat_id→phone) so the next complaint
// from this chat resolves to the right customer. It does NOT create a ticket.
func handleContact(ctx context.Context, tg *tgClient, d *deps, msg *tgMessage, chatID string, logger *zerolog.Logger) error {
	c := msg.Contact
	// Trust only the user's OWN number: the share button sets user_id == from.id.
	// A contact forwarded from the address book has a different (or zero) user_id.
	if c.UserID != 0 && msg.From != nil && c.UserID != msg.From.ID {
		return tg.sendMessage(ctx, sendMessageReq{ChatID: chatID,
			Text: "Please share your own number using the button, not a saved contact."})
	}
	phone := normalizePhone(c.PhoneNumber)
	if phone == "" {
		return tg.sendMessage(ctx, sendMessageReq{ChatID: chatID,
			Text: "Sorry, I couldn't read that number — please try the button again."})
	}
	if d.rds != nil {
		if err := d.rds.Set(ctx, phoneKey(chatID), phone, tgPhoneTTL).Err(); err != nil {
			logger.Warn().Err(err).Msg("cache telegram phone (non-fatal)")
		}
	}
	logger.Info().Str("chat_id", chatID).Msg("telegram: phone captured via contact share")
	return tg.sendMessage(ctx, sendMessageReq{ChatID: chatID, Text: sharedOK,
		ReplyMarkup: &replyKeyboard{RemoveKeyboard: true}})
}

func phoneKey(chatID string) string { return "tg:phone:" + chatID }

// lookupPhone returns the cached phone for a chat, or "" if none/unknown.
func lookupPhone(ctx context.Context, rds *redis.Client, chatID string) string {
	if rds == nil {
		return ""
	}
	v, err := rds.Get(ctx, phoneKey(chatID)).Result()
	if err != nil {
		return ""
	}
	return v
}

// normalizePhone strips everything but digits (drops a leading "+", spaces,
// dashes). Telegram returns e.g. "+919876543210" or "919876543210"; we store
// digits-only so identity matching is exact against the seeded phone.
func normalizePhone(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func publishTelegram(ctx context.Context, tg *tgClient, d *deps, msg *tgMessage, tid string, logger *zerolog.Logger) error {
	chatID := strconv.FormatInt(msg.Chat.ID, 10)
	externalID := chatID + ":" + strconv.Itoa(msg.MessageID)

	text := strings.TrimSpace(msg.Text)
	if text == "" {
		text = strings.TrimSpace(msg.Caption)
	}
	files := collectFiles(msg)
	if text == "" && len(files) == 0 {
		return nil // nothing actionable (sticker, service message, etc.)
	}
	// Bot commands (/start, /help, ...) are UI taps, not complaints. A real
	// complaint never begins with "/", so drop a slash-command that has no
	// attachment riding with it.
	if len(files) == 0 && strings.HasPrefix(text, "/") {
		logger.Info().Str("text", text).Msg("telegram: ignoring bot command")
		return nil
	}
	if text == "" {
		text = "[attachment]"
	}

	// Spam gate (fail-open; mirrors the webhook adapters).
	decision := ingest.CheckSpamPolicy(ctx, d.rds, d.spamCfg, ingest.SpamInput{
		Channel:   events.ChannelTelegram,
		SenderKey: chatID,
		Body:      text,
	})
	if !decision.Allow {
		ingest.RecordShadow(ctx, d.pool, events.ChannelTelegram, externalID, decision.Reason,
			map[string]any{"subreason": decision.Subreason, "detail": decision.Detail, "chat_id": chatID}, logger)
		logger.Info().Str("chat_id", chatID).Str("reason", decision.Reason).Msg("spam policy drop")
		return nil
	}

	dedupKey := ingest.DedupKey(events.ChannelTelegram, externalID)
	fresh, err := ingest.ClaimDedupKey(ctx, d.pool, dedupKey, events.ChannelTelegram, externalID)
	if err != nil {
		logger.Error().Err(err).Str("external_id", externalID).Msg("dedup claim failed; publishing anyway")
	} else if !fresh {
		ingest.RecordShadow(ctx, d.pool, events.ChannelTelegram, externalID, "duplicate", map[string]any{"chat_id": chatID}, logger)
		return nil
	}

	accepted, rejected, fatal, atErr := runTelegramAttachments(ctx, tg, d, files)
	if atErr != nil {
		return fmt.Errorf("attachment policy: %w", atErr)
	}
	if fatal != nil {
		ingest.RecordShadow(ctx, d.pool, events.ChannelTelegram, externalID, ingest.ReasonAttachmentRejected,
			map[string]any{"subreason": ingest.SubreasonMalware, "detail": fatal.Detail, "chat_id": chatID}, logger)
		logger.Warn().Str("external_id", externalID).Str("virus", fatal.Detail).Msg("attachment_malware_blocked")
		return nil
	}
	if len(rejected) > 0 {
		ingest.RecordShadow(ctx, d.pool, events.ChannelTelegram, externalID, ingest.ReasonAttachmentRejected,
			map[string]any{"subreason": ingest.FormatRejections(rejected), "dropped_attachments": rejected}, logger)
	}

	receivedAt := time.Now().UTC()
	if msg.Date > 0 {
		receivedAt = time.Unix(msg.Date, 0).UTC()
	}
	name := displayName(msg.From)
	// Phone shared earlier via the contact button → identity-svc matches the
	// customer by phone. Absent (never shared / cache expired) → falls back to
	// the telegram_id anchor and the customer is an anonymous stub.
	phone := lookupPhone(ctx, d.rds, chatID)

	envelope := &events.Envelope{
		EventID:       uuid.NewString(),
		EventType:     "complaints.raw",
		SchemaVersion: "1.0",
		OccurredAt:    receivedAt,
		ProducedAt:    time.Now().UTC(),
		ProducedBy:    "ingestion-telegram",
		TraceID:       tid,
		CorrelationID: externalID,
		TenantID:      "ubi",
		Payload: events.ComplaintsRawPayload{
			Channel:          events.ChannelTelegram,
			ChannelMessageID: externalID,
			ReceivedAt:       receivedAt,
			Sender:           senderFor(chatID, name, phone),
			Content:          events.Content{Text: text, Attachments: accepted},
			RawMetadata: map[string]any{
				"chat_id":    chatID,
				"message_id": msg.MessageID,
				"username":   usernameOf(msg.From),
				"dedup_key":  dedupKey,
			},
			// Ops Spec §3 Rule 2: chat_id is the Telegram conversation handle.
			ExternalThreadID: chatID,
		},
	}
	if err := d.producer.Publish(ctx, events.TopicComplaintsRaw, envelope); err != nil {
		return err
	}
	logger.Info().
		Str("chat_id", chatID).
		Int("body_chars", len(text)).
		Int("attachments_accepted", len(accepted)).
		Int("attachments_dropped", len(rejected)).
		Msg("telegram published")
	return nil
}

func senderFor(chatID, name, phone string) events.Sender {
	s := events.Sender{TelegramID: &chatID}
	if phone != "" {
		s.Phone = &phone
	}
	if name != "" {
		s.RawDisplayName = &name
	}
	return s
}

// runTelegramAttachments fetches each file's bytes from the Bot API and runs
// the shared P1b policy — same return contract as ingestion-email's
// runAttachmentPolicy. A single file that won't download is skipped (logged),
// not fatal: the textual complaint still rides.
func runTelegramAttachments(ctx context.Context, tg *tgClient, d *deps, files []tgFile) ([]events.Attachment, []ingest.RejectedAttachment, *ingest.FatalAttachment, error) {
	if len(files) == 0 {
		return nil, nil, nil, nil
	}
	inbound := make([]ingest.Inbound, 0, len(files))
	for _, f := range files {
		path, err := tg.getFile(ctx, f.fileID)
		if err != nil {
			d.logger.Warn().Err(err).Str("file_id", f.fileID).Msg("getFile failed; skipping attachment")
			continue
		}
		body, err := tg.download(ctx, path, maxFileBytes)
		if err != nil {
			d.logger.Warn().Err(err).Str("file_id", f.fileID).Msg("download failed; skipping attachment")
			continue
		}
		inbound = append(inbound, ingest.Inbound{
			Filename:            f.filename,
			DeclaredContentType: f.mime,
			Body:                body,
		})
	}
	if len(inbound) == 0 {
		return nil, nil, nil, nil
	}
	dec, err := ingest.Process(ctx, d.atCfg, d.scanner, d.store, events.ChannelTelegram, time.Now().UTC(), inbound)
	if err != nil {
		return nil, nil, nil, err
	}
	return dec.Accepted, dec.Rejected, dec.Fatal, nil
}

type tgFile struct {
	fileID   string
	filename string
	mime     string
}

// collectFiles extracts the largest photo and/or the document from a message.
func collectFiles(msg *tgMessage) []tgFile {
	var out []tgFile
	if len(msg.Photo) > 0 {
		p := msg.Photo[len(msg.Photo)-1] // Telegram orders ascending; last = largest
		out = append(out, tgFile{fileID: p.FileID, filename: "photo_" + p.FileUniqueID + ".jpg", mime: "image/jpeg"})
	}
	if msg.Document != nil {
		name := msg.Document.FileName
		if name == "" {
			name = "document_" + msg.Document.FileUniqueID
		}
		out = append(out, tgFile{fileID: msg.Document.FileID, filename: name, mime: msg.Document.MimeType})
	}
	return out
}

func displayName(u *tgUser) string {
	if u == nil {
		return ""
	}
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if name == "" {
		name = strings.TrimSpace(u.Username)
	}
	return name
}

func usernameOf(u *tgUser) string {
	if u == nil {
		return ""
	}
	return u.Username
}

func newStorageClient() (*storage.Client, error) {
	cfg, err := storage.FromEnv()
	if err != nil {
		return nil, err
	}
	return storage.New(cfg)
}

// ---------- Telegram Bot API client ----------

type tgClient struct {
	http    *http.Client
	apiBase string
	token   string
}

func (c *tgClient) method(name string) string {
	return fmt.Sprintf("%s/bot%s/%s", c.apiBase, c.token, name)
}

func (c *tgClient) getUpdates(ctx context.Context, offset int64, timeoutSec int) ([]tgUpdate, error) {
	q := url.Values{}
	q.Set("offset", strconv.FormatInt(offset, 10))
	q.Set("timeout", strconv.Itoa(timeoutSec))
	q.Set("allowed_updates", `["message"]`)
	u := c.method("getUpdates") + "?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	var parsed tgUpdatesResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decode getUpdates (status %d): %w", resp.StatusCode, err)
	}
	if !parsed.OK {
		return nil, fmt.Errorf("getUpdates error %d: %s", parsed.ErrorCode, strings.TrimSpace(parsed.Description))
	}
	return parsed.Result, nil
}

func (c *tgClient) getFile(ctx context.Context, fileID string) (string, error) {
	u := c.method("getFile") + "?file_id=" + url.QueryEscape(fileID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	var parsed tgFileResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("decode getFile (status %d): %w", resp.StatusCode, err)
	}
	if !parsed.OK || parsed.Result.FilePath == "" {
		return "", fmt.Errorf("getFile error %d: %s", parsed.ErrorCode, strings.TrimSpace(parsed.Description))
	}
	return parsed.Result.FilePath, nil
}

func (c *tgClient) download(ctx context.Context, filePath string, max int64) ([]byte, error) {
	u := fmt.Sprintf("%s/file/bot%s/%s", c.apiBase, c.token, filePath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("download status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, max))
}

// sendMessage posts an outbound message (with optional reply_markup). Used for
// bot-control replies — the /start prompt and the contact-share acknowledgement
// — which are NOT customer complaint replies (those go via the dispatcher).
func (c *tgClient) sendMessage(ctx context.Context, req sendMessageReq) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.method("sendMessage"), strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(hreq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		return fmt.Errorf("sendMessage status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

type sendMessageReq struct {
	ChatID      string         `json:"chat_id"`
	Text        string         `json:"text"`
	ReplyMarkup *replyKeyboard `json:"reply_markup,omitempty"`
}

// replyKeyboard renders a custom keyboard. A button with request_contact=true
// prompts Telegram's native "share your phone number" consent dialog.
type replyKeyboard struct {
	Keyboard        [][]keyboardButton `json:"keyboard,omitempty"`
	ResizeKeyboard  bool               `json:"resize_keyboard,omitempty"`
	OneTimeKeyboard bool               `json:"one_time_keyboard,omitempty"`
	RemoveKeyboard  bool               `json:"remove_keyboard,omitempty"`
}

type keyboardButton struct {
	Text           string `json:"text"`
	RequestContact bool   `json:"request_contact,omitempty"`
}

// ---------- Bot API wire shapes (only the fields we use) ----------

type tgUpdatesResponse struct {
	OK          bool       `json:"ok"`
	Result      []tgUpdate `json:"result"`
	ErrorCode   int        `json:"error_code"`
	Description string     `json:"description"`
}

type tgFileResponse struct {
	OK     bool `json:"ok"`
	Result struct {
		FilePath string `json:"file_path"`
	} `json:"result"`
	ErrorCode   int    `json:"error_code"`
	Description string `json:"description"`
}

type tgUpdate struct {
	UpdateID int64      `json:"update_id"`
	Message  *tgMessage `json:"message"`
}

type tgMessage struct {
	MessageID int         `json:"message_id"`
	From      *tgUser     `json:"from"`
	Chat      tgChat      `json:"chat"`
	Date      int64       `json:"date"`
	Text      string      `json:"text"`
	Caption   string      `json:"caption"`
	Photo     []tgPhoto   `json:"photo"`
	Document  *tgDocument `json:"document"`
	Contact   *tgContact  `json:"contact"`
}

type tgUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

// tgContact is the payload of a shared contact. UserID is set only when the
// user shared their OWN number via the request_contact button (not an arbitrary
// contact from their address book), which is exactly what we want to trust.
type tgContact struct {
	PhoneNumber string `json:"phone_number"`
	UserID      int64  `json:"user_id"`
	FirstName   string `json:"first_name"`
}

type tgChat struct {
	ID int64 `json:"id"`
}

type tgPhoto struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
}

type tgDocument struct {
	FileID       string `json:"file_id"`
	FileUniqueID string `json:"file_unique_id"`
	FileName     string `json:"file_name"`
	MimeType     string `json:"mime_type"`
}
