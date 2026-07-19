package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Telegram is the real Telegram Bot API adapter. It sends a text message via:
//
//	POST https://api.telegram.org/bot{token}/sendMessage
//	{ "chat_id": "<chat_id>", "text": "..." }
//
// and returns the message_id from the response. The recipient is the chat_id
// captured at ingestion and stored as the customer's 'telegram' identity, so
// resolveRecipient hands it to Send exactly like a phone/email.
type Telegram struct {
	client   *http.Client
	endpoint string // fully-formed sendMessage endpoint (token embedded)
}

// TelegramConfig configures the adapter.
type TelegramConfig struct {
	BotToken string        // TELEGRAM_BOT_TOKEN
	BaseURL  string        // override for tests; defaults to api.telegram.org
	Timeout  time.Duration // HTTP timeout; default 10s
}

// NewTelegram returns the Bot-API-backed adapter, or an error when the token
// is missing so the caller can skip registration rather than wire a
// half-configured adapter (mirrors NewWhatsAppCloud).
func NewTelegram(cfg TelegramConfig) (*Telegram, error) {
	token := strings.TrimSpace(cfg.BotToken)
	if token == "" {
		return nil, errors.New("telegram: BotToken is required")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	return &Telegram{
		client:   &http.Client{Timeout: timeout},
		endpoint: fmt.Sprintf("%s/bot%s/sendMessage", base, token),
	}, nil
}

type tgSendRequest struct {
	ChatID string `json:"chat_id"`
	Text   string `json:"text"`
}

type tgSendResponse struct {
	OK     bool `json:"ok"`
	Result *struct {
		MessageID int64 `json:"message_id"`
	} `json:"result"`
	ErrorCode   int    `json:"error_code"`
	Description string `json:"description"`
}

// Send delivers the body to the chat and returns the message_id (stringified)
// as the external id. On a non-2xx / ok:false response it surfaces the Bot API
// error so the dispatcher records a failed outbound rather than dropping it.
func (t *Telegram) Send(ctx context.Context, msg Outbound) (Result, error) {
	if msg.Recipient == "" {
		return Result{}, ErrMissingRecipient
	}

	body, err := json.Marshal(tgSendRequest{ChatID: msg.Recipient, Text: msg.Body})
	if err != nil {
		return Result{}, fmt.Errorf("telegram: marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, bytes.NewReader(body))
	if err != nil {
		return Result{}, fmt.Errorf("telegram: new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("telegram: send to bot api: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	var parsed tgSendResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Result{}, fmt.Errorf("telegram: decode response (status %d): %w", resp.StatusCode, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !parsed.OK {
		return Result{}, fmt.Errorf("telegram: bot api error %d: %s",
			parsed.ErrorCode, strings.TrimSpace(parsed.Description))
	}
	if parsed.Result == nil || parsed.Result.MessageID == 0 {
		return Result{}, errors.New("telegram: bot api returned no message id")
	}
	return Result{ExternalMessageID: strconv.FormatInt(parsed.Result.MessageID, 10)}, nil
}
