// Optional IMAP poller for ingestion-email. When IMAP_HOST is set, this pulls
// UNSEEN messages from a real mailbox (e.g. a free Gmail with an app password)
// and feeds them through the SAME publishEmail path the webhook uses — so the
// email round-trip works on a laptop with no public webhook URL.
//
// It connects per tick (simple + robust over a long-lived poller), marks each
// successfully-published message \Seen so it is never re-ingested, and leaves
// failures unflagged so the next tick retries them.
//
// ponytail: processes ALL current UNSEEN on first run — use a fresh/clean
// inbox for the demo, or add a date floor if you point it at a busy mailbox.
package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
	"github.com/emersion/go-message/mail"
	"github.com/rs/zerolog"

	"samadhan/backend/internal/ingest"

	// Register common charsets so go-message can decode non-UTF8 bodies.
	_ "github.com/emersion/go-message/charset"
)

type imapConfig struct {
	host     string // host:port, e.g. "imap.gmail.com:993"
	user     string
	pass     string
	interval time.Duration
}

func imapConfigFromEnv(getenv func(string) string) imapConfig {
	interval := 15 * time.Second
	if s := strings.TrimSpace(getenv("IMAP_POLL_SECONDS")); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			interval = time.Duration(n) * time.Second
		}
	}
	return imapConfig{
		host:     strings.TrimSpace(getenv("IMAP_HOST")),
		user:     getenv("IMAP_USER"),
		pass:     getenv("IMAP_PASS"),
		interval: interval,
	}
}

// runIMAPPoller loops until ctx is cancelled, polling once immediately and then
// every cfg.interval. publish is the closure that validates + publishes one
// message (wired to publishEmail in main).
func runIMAPPoller(ctx context.Context, cfg imapConfig, publish func(*emailWebhook) error, logger *zerolog.Logger) {
	// Startup floor: only ingest mail that ARRIVES after the poller starts.
	// Everything already in the mailbox is ignored (never published, never
	// marked seen) — this prevents draining a backlog and auto-acking it.
	floor := time.Now()
	logger.Info().Time("ingest_floor", floor).Msg("imap: ignoring all mail older than start time")
	t := time.NewTicker(cfg.interval)
	defer t.Stop()
	for {
		if err := pollIMAPOnce(ctx, cfg, floor, publish, logger); err != nil && ctx.Err() == nil {
			logger.Error().Err(err).Msg("imap poll failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func pollIMAPOnce(ctx context.Context, cfg imapConfig, floor time.Time, publish func(*emailWebhook) error, logger *zerolog.Logger) error {
	c, err := client.DialTLS(cfg.host, nil)
	if err != nil {
		return err
	}
	defer func() { _ = c.Logout() }()

	if err := c.Login(cfg.user, cfg.pass); err != nil {
		return err
	}
	if _, err := c.Select("INBOX", false); err != nil {
		return err
	}

	criteria := imap.NewSearchCriteria()
	criteria.WithoutFlags = []string{imap.SeenFlag}
	ids, err := c.Search(criteria)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}

	seqset := new(imap.SeqSet)
	seqset.AddNum(ids...)
	section := &imap.BodySectionName{}
	items := []imap.FetchItem{imap.FetchEnvelope, imap.FetchInternalDate, section.FetchItem()}

	messages := make(chan *imap.Message, 10)
	done := make(chan error, 1)
	go func() { done <- c.Fetch(seqset, items, messages) }()

	var processed []uint32
	for msg := range messages {
		// Startup floor: skip pre-existing mail entirely — don't publish, don't
		// mark seen (leave the user's inbox untouched).
		if msg.InternalDate.Before(floor) {
			continue
		}
		wh, err := imapMessageToWebhook(msg, section)
		if err != nil {
			logger.Warn().Err(err).Uint32("seq", msg.SeqNum).Msg("imap: skip unparseable message")
			continue
		}
		// Loop guard: never ingest mail we sent ourselves. When IMAP_USER ==
		// SMTP_FROM (the single-mailbox demo setup) our own auto-replies land
		// back in this very inbox; without this they'd be re-ingested as fresh
		// complaints and answered forever. Mark seen so we stop re-scanning them.
		if isSelfSent(wh.From, cfg.user) {
			logger.Info().Str("from", wh.From).Msg("imap: skipping self-sent mail (loop guard)")
			processed = append(processed, msg.SeqNum)
			continue
		}
		if err := validateEmail(wh); err != nil {
			logger.Warn().Err(err).Str("message_id", wh.MessageID).Msg("imap: invalid message; skipping")
			processed = append(processed, msg.SeqNum) // won't get better on retry — mark seen
			continue
		}
		if err := publish(wh); err != nil {
			logger.Error().Err(err).Str("message_id", wh.MessageID).Msg("imap: publish failed; will retry next tick")
			continue // leave unflagged so we retry
		}
		processed = append(processed, msg.SeqNum)
	}
	if err := <-done; err != nil {
		return err
	}

	if len(processed) > 0 {
		seen := new(imap.SeqSet)
		seen.AddNum(processed...)
		item := imap.FormatFlagsOp(imap.AddFlags, true)
		if err := c.Store(seen, item, []interface{}{imap.SeenFlag}, nil); err != nil {
			logger.Warn().Err(err).Msg("imap: mark \\Seen failed (may re-ingest next tick)")
		}
		logger.Info().Int("ingested", len(processed)).Msg("imap poll complete")
	}
	return nil
}

// isSelfSent reports whether an inbound message came from our own monitored
// mailbox — i.e. it's a copy of mail we sent. The empty-self guard means an
// unconfigured user never matches (and so never silently drops all mail).
func isSelfSent(from, self string) bool {
	self = ingest.NormaliseEmailSender(self)
	return self != "" && ingest.NormaliseEmailSender(from) == self
}

func imapMessageToWebhook(msg *imap.Message, section *imap.BodySectionName) (*emailWebhook, error) {
	if msg == nil || msg.Envelope == nil {
		return nil, errors.New("nil message/envelope")
	}
	env := msg.Envelope
	from := ""
	if len(env.From) > 0 {
		from = env.From[0].Address()
	}
	wh := &emailWebhook{
		MessageID:  strings.TrimSpace(env.MessageId),
		From:       from,
		Subject:    env.Subject,
		InReplyTo:  strings.TrimSpace(env.InReplyTo),
		ReceivedAt: env.Date.UTC().Format(time.RFC3339),
	}

	body := msg.GetBody(section)
	if body != nil {
		if text, refs, err := extractEmailText(body); err == nil {
			wh.Text = text
			wh.References = refs
		}
	}
	// publishEmail's composeBody falls back to subject when text is empty,
	// and validateEmail requires subject OR text — so a subject-only mail is
	// still valid.
	return wh, nil
}

// extractEmailText reads the raw RFC822 message and returns the text/plain part
// (or HTML stripped to text if that's all there is). Reads fully first so a
// CreateReader failure can fall back to the raw bytes.
func extractEmailText(r io.Reader) (text, references string, err error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return "", "", err
	}
	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return string(raw), "", nil // not a MIME message we can walk; use raw
	}
	// References lives on the top-level header; the IMAP ENVELOPE doesn't expose
	// it, so the raw message is the only place to recover the thread root.
	references = mr.Header.Get("References")
	var textPart, htmlPart string
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
		h, ok := p.Header.(*mail.InlineHeader)
		if !ok {
			continue // attachment part; bodies handled by the P1b pipeline elsewhere
		}
		ct, _, _ := h.ContentType()
		b, _ := io.ReadAll(p.Body)
		switch {
		case strings.HasPrefix(ct, "text/plain") && textPart == "":
			textPart = string(b)
		case strings.HasPrefix(ct, "text/html") && htmlPart == "":
			htmlPart = string(b)
		}
	}
	if strings.TrimSpace(textPart) != "" {
		return textPart, references, nil
	}
	return stripHTML(htmlPart), references, nil
}
