package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// WhatsAppCloud is the real WhatsApp Business Cloud API adapter. It sends a
// text message via the Graph API:
//
//	POST https://graph.facebook.com/{version}/{phone_number_id}/messages
//	Authorization: Bearer {access_token}
//	{ "messaging_product":"whatsapp", "to":"<e164>", "type":"text",
//	  "text":{ "body":"..." } }
//
// and returns the message wamid from the response.
//
// 24-hour window note: free-form text only delivers when the recipient
// messaged us within the last 24 h (the customer-service window). Outside
// it Meta requires a pre-approved template; that path is out of scope here
// because the demo always replies inside the window (the customer just
// complained). If Meta rejects with error code 131047 the Send surfaces
// the API error so the dispatcher records a failed outbound rather than
// silently dropping.
type WhatsAppCloud struct {
	client        *http.Client
	endpoint      string // fully-formed messages endpoint
	accessToken   string
	phoneNumberID string
}

// WhatsAppCloudConfig configures the real adapter.
type WhatsAppCloudConfig struct {
	AccessToken   string        // WHATSAPP_ACCESS_TOKEN
	PhoneNumberID string        // WHATSAPP_PHONE_NUMBER_ID
	GraphVersion  string        // e.g. "v21.0"; defaults when empty
	BaseURL       string        // override for tests; defaults to graph.facebook.com
	Timeout       time.Duration // HTTP timeout; default 10s
}

// NewWhatsAppCloud returns the Graph-API-backed adapter. Returns an error
// when required credentials are missing so the caller can fall back to the
// stub instead of registering a half-configured adapter.
func NewWhatsAppCloud(cfg WhatsAppCloudConfig) (*WhatsAppCloud, error) {
	token := strings.TrimSpace(cfg.AccessToken)
	phoneID := strings.TrimSpace(cfg.PhoneNumberID)
	if token == "" || phoneID == "" {
		return nil, errors.New("whatsapp cloud: AccessToken and PhoneNumberID are required")
	}
	version := strings.TrimSpace(cfg.GraphVersion)
	if version == "" {
		version = "v21.0"
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = "https://graph.facebook.com"
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	return &WhatsAppCloud{
		client:        &http.Client{Timeout: timeout},
		endpoint:      fmt.Sprintf("%s/%s/%s/messages", base, version, phoneID),
		accessToken:   token,
		phoneNumberID: phoneID,
	}, nil
}

type waSendRequest struct {
	MessagingProduct string     `json:"messaging_product"`
	RecipientType    string     `json:"recipient_type"`
	To               string     `json:"to"`
	Type             string     `json:"type"`
	Text             waTextBody `json:"text"`
}

type waTextBody struct {
	PreviewURL bool   `json:"preview_url"`
	Body       string `json:"body"`
}

type waSendResponse struct {
	Messages []struct {
		ID string `json:"id"`
	} `json:"messages"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    int    `json:"code"`
	} `json:"error"`
}

// Send delivers the body to the recipient and returns the wamid. The
// recipient is the customer's phone in the same digits-only form the
// inbound adapter stores (Graph accepts it without the leading +).
func (w *WhatsAppCloud) Send(ctx context.Context, msg Outbound) (Result, error) {
	if msg.Recipient == "" {
		return Result{}, ErrMissingRecipient
	}

	payload := waSendRequest{
		MessagingProduct: "whatsapp",
		RecipientType:    "individual",
		To:               msg.Recipient,
		Type:             "text",
		Text:             waTextBody{PreviewURL: false, Body: msg.Body},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Result{}, fmt.Errorf("whatsapp cloud: marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.endpoint, bytes.NewReader(body))
	if err != nil {
		return Result{}, fmt.Errorf("whatsapp cloud: new request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+w.accessToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := w.client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("whatsapp cloud: send to graph api: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	var parsed waSendResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Result{}, fmt.Errorf("whatsapp cloud: decode response (status %d): %w", resp.StatusCode, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 || parsed.Error != nil {
		if parsed.Error != nil {
			return Result{}, fmt.Errorf("whatsapp cloud: graph api error %d (%s): %s",
				parsed.Error.Code, parsed.Error.Type, parsed.Error.Message)
		}
		return Result{}, fmt.Errorf("whatsapp cloud: graph api returned status %d: %s",
			resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	if len(parsed.Messages) == 0 || parsed.Messages[0].ID == "" {
		return Result{}, errors.New("whatsapp cloud: graph api returned no message id")
	}
	return Result{ExternalMessageID: parsed.Messages[0].ID}, nil
}
