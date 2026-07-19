package channels

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTelegramSend(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":4242}}`))
	}))
	defer srv.Close()

	tg, err := NewTelegram(TelegramConfig{BotToken: "TKN", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	res, err := tg.Send(context.Background(), Outbound{Recipient: "12345", Body: "hi there"})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if res.ExternalMessageID != "4242" {
		t.Fatalf("want message id 4242, got %q", res.ExternalMessageID)
	}
	if !strings.HasSuffix(gotPath, "/botTKN/sendMessage") {
		t.Fatalf("unexpected path %q", gotPath)
	}
	var req tgSendRequest
	if err := json.Unmarshal([]byte(gotBody), &req); err != nil {
		t.Fatal(err)
	}
	if req.ChatID != "12345" || req.Text != "hi there" {
		t.Fatalf("unexpected request body %+v", req)
	}
}

func TestTelegramSendAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":403,"description":"bot was blocked by the user"}`))
	}))
	defer srv.Close()

	tg, _ := NewTelegram(TelegramConfig{BotToken: "T", BaseURL: srv.URL})
	if _, err := tg.Send(context.Background(), Outbound{Recipient: "1", Body: "x"}); err == nil {
		t.Fatal("expected error when API returns ok:false")
	}
}

func TestTelegramMissingRecipient(t *testing.T) {
	tg, _ := NewTelegram(TelegramConfig{BotToken: "T", BaseURL: "http://unused"})
	if _, err := tg.Send(context.Background(), Outbound{Body: "x"}); err != ErrMissingRecipient {
		t.Fatalf("want ErrMissingRecipient, got %v", err)
	}
}

func TestNewTelegramRequiresToken(t *testing.T) {
	if _, err := NewTelegram(TelegramConfig{}); err == nil {
		t.Fatal("expected error when BotToken is empty")
	}
}
