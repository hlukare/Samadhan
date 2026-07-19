package channels

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Email speaks SMTP. In dev the target is Mailpit (no auth, port 1025) so
// you can actually see the rendered email in the Mailpit UI at :8025; in
// production the same code points at the bank's relay.
//
// The adapter is intentionally minimal — it does not support attachments
// (the drafter produces text-only bodies) and does not negotiate TLS
// (Mailpit doesn't speak it, and the production relay terminates TLS at
// a sidecar). Both gaps are explicitly out of scope for M18.
type Email struct {
	addr     string // host:port
	from     string // bank-side From address
	user     string // SMTP AUTH user; "" = no auth (Mailpit dev path)
	pass     string // SMTP AUTH password
	dialer   func(ctx context.Context, network, addr string) (net.Conn, error)
	dialTime time.Duration
}

// EmailConfig configures the SMTP adapter.
type EmailConfig struct {
	Addr     string        // SMTP_HOST:SMTP_PORT (e.g. "mailpit:1025")
	From     string        // From: header; default "complaints@samadhan.in"
	User     string        // SMTP_USER; when set, Send negotiates STARTTLS + PLAIN auth (e.g. Gmail)
	Pass     string        // SMTP_PASS
	DialTime time.Duration // dial timeout; default 5s
}

// NewEmail returns the SMTP-backed adapter.
func NewEmail(cfg EmailConfig) (*Email, error) {
	if cfg.Addr == "" {
		return nil, errors.New("email: Addr is required")
	}
	if cfg.From == "" {
		cfg.From = "complaints@samadhan.in"
	}
	if cfg.DialTime == 0 {
		cfg.DialTime = 5 * time.Second
	}
	e := &Email{addr: cfg.Addr, from: cfg.From, user: cfg.User, pass: cfg.Pass, dialTime: cfg.DialTime}
	e.dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		d := net.Dialer{Timeout: e.dialTime}
		return d.DialContext(ctx, network, addr)
	}
	return e, nil
}

// Send composes an RFC 5322 message and pushes it through SMTP. Returns the
// Message-Id header value as the external id so it can be correlated with
// any inbound bounces / delivery webhooks later.
func (e *Email) Send(ctx context.Context, msg Outbound) (Result, error) {
	if msg.Recipient == "" {
		return Result{}, ErrMissingRecipient
	}
	if _, err := mail.ParseAddress(msg.Recipient); err != nil {
		return Result{}, fmt.Errorf("invalid recipient email %q: %w", msg.Recipient, err)
	}

	subject := strings.TrimSpace(msg.Subject)
	if subject == "" {
		subject = "Your Union Bank complaint update"
	}
	messageID := fmt.Sprintf("<%s@samadhan.in>", uuid.NewString())

	headers := map[string]string{
		"From":         e.from,
		"To":           msg.Recipient,
		"Subject":      subject,
		"Date":         time.Now().UTC().Format(time.RFC1123Z),
		"Message-Id":   messageID,
		"MIME-Version": "1.0",
		"Content-Type": "text/plain; charset=UTF-8",
	}
	// Thread the reply under the original complaint so it lands in the same
	// mail conversation (Ops Spec §3 Rule 2). ThreadID is the email's
	// external_thread_id, which for a first complaint is the original
	// Message-Id; ensure it's angle-bracketed as RFC 5322 requires.
	if msg.ThreadID != "" {
		ref := msg.ThreadID
		if !strings.HasPrefix(ref, "<") {
			ref = "<" + ref + ">"
		}
		headers["In-Reply-To"] = ref
		headers["References"] = ref
	}

	var b strings.Builder
	for k, v := range headers {
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(v)
		b.WriteString("\r\n")
	}
	b.WriteString("\r\n")
	b.WriteString(msg.Body)
	b.WriteString("\r\n")

	conn, err := e.dialer(ctx, "tcp", e.addr)
	if err != nil {
		return Result{}, fmt.Errorf("smtp dial %s: %w", e.addr, err)
	}
	defer conn.Close()

	host, _, err := net.SplitHostPort(e.addr)
	if err != nil {
		return Result{}, fmt.Errorf("smtp parse addr: %w", err)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return Result{}, fmt.Errorf("smtp client: %w", err)
	}
	defer client.Close()

	// Real relays (Gmail, SES, Mailgun) require STARTTLS + auth; Mailpit (dev)
	// does neither, so this block is skipped when no user is configured —
	// preserving the original plaintext dev path exactly.
	if e.user != "" {
		if err := client.StartTLS(&tls.Config{ServerName: host}); err != nil {
			return Result{}, fmt.Errorf("smtp starttls: %w", err)
		}
		if err := client.Auth(smtp.PlainAuth("", e.user, e.pass, host)); err != nil {
			return Result{}, fmt.Errorf("smtp auth: %w", err)
		}
	}

	if err := client.Mail(e.from); err != nil {
		return Result{}, fmt.Errorf("smtp MAIL FROM: %w", err)
	}
	if err := client.Rcpt(msg.Recipient); err != nil {
		return Result{}, fmt.Errorf("smtp RCPT TO: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return Result{}, fmt.Errorf("smtp DATA: %w", err)
	}
	if _, err := w.Write([]byte(b.String())); err != nil {
		_ = w.Close()
		return Result{}, fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return Result{}, fmt.Errorf("smtp close data: %w", err)
	}
	if err := client.Quit(); err != nil {
		// Quit failure is non-fatal — the message has been accepted by
		// the relay at this point. Log via wrapped error for visibility.
		return Result{ExternalMessageID: messageID}, fmt.Errorf("smtp QUIT (non-fatal): %w", err)
	}
	return Result{ExternalMessageID: messageID}, nil
}
