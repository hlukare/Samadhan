package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCollectFiles(t *testing.T) {
	msg := &tgMessage{
		Photo:    []tgPhoto{{FileID: "small", FileUniqueID: "u1"}, {FileID: "big", FileUniqueID: "u2"}},
		Document: &tgDocument{FileID: "doc", FileName: "statement.pdf", MimeType: "application/pdf"},
	}
	files := collectFiles(msg)
	if len(files) != 2 {
		t.Fatalf("want 2 files, got %d", len(files))
	}
	if files[0].fileID != "big" {
		t.Fatalf("want largest photo 'big', got %q", files[0].fileID)
	}
	if files[0].mime != "image/jpeg" {
		t.Fatalf("photo mime %q", files[0].mime)
	}
	if files[1].filename != "statement.pdf" {
		t.Fatalf("doc filename %q", files[1].filename)
	}
}

func TestCollectFilesNone(t *testing.T) {
	if got := collectFiles(&tgMessage{Text: "just text"}); len(got) != 0 {
		t.Fatalf("want no files, got %d", len(got))
	}
}

func TestDisplayName(t *testing.T) {
	if got := displayName(&tgUser{FirstName: "Asha", LastName: "Rao"}); got != "Asha Rao" {
		t.Fatalf("got %q", got)
	}
	if got := displayName(&tgUser{Username: "asha_r"}); got != "asha_r" {
		t.Fatalf("username fallback: got %q", got)
	}
	if got := displayName(nil); got != "" {
		t.Fatalf("nil user: got %q", got)
	}
}

func TestNormalizePhone(t *testing.T) {
	cases := map[string]string{
		"+919876543210":     "919876543210", // Telegram's usual format
		"919876543210":      "919876543210",
		"+91 98765 43210":   "919876543210", // spaces stripped
		"+1 (555) 010-9999": "15550109999",  // punctuation stripped
		"":                  "",
		"not-a-number":      "",
	}
	for in, want := range cases {
		if got := normalizePhone(in); got != want {
			t.Errorf("normalizePhone(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGetUpdatesParse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":7,"message":{"message_id":3,"date":1700000000,"chat":{"id":99},"text":"hello"}}]}`))
	}))
	defer srv.Close()

	c := &tgClient{http: srv.Client(), apiBase: srv.URL, token: "T"}
	ups, err := c.getUpdates(context.Background(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(ups) != 1 || ups[0].UpdateID != 7 {
		t.Fatalf("updates %+v", ups)
	}
	m := ups[0].Message
	if m == nil || m.Chat.ID != 99 || m.Text != "hello" {
		t.Fatalf("message parse %+v", m)
	}
}

func TestGetUpdatesAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":false,"error_code":409,"description":"Conflict: another getUpdates running"}`))
	}))
	defer srv.Close()

	c := &tgClient{http: srv.Client(), apiBase: srv.URL, token: "T"}
	if _, err := c.getUpdates(context.Background(), 0, 0); err == nil {
		t.Fatal("expected error on ok:false")
	}
}
