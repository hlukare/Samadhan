// Package channels owns the outbound-channel adapters consumed by the
// notification-dispatcher core. Each adapter implements Channel.Send and
// is registered in the Registry by channel name (matching the inbound
// channel enum in contracts/kafka/_common.schema.json).
//
// Adapters are kept small: they own only the network/protocol detail (SMTP
// for email, log-and-fake-id for the stub channels). All persistence,
// idempotency, and audit chaining lives in the dispatch core.
package channels

import (
	"context"
	"errors"
	"fmt"
)

// Outbound is the minimal projection of a draft_replies row that adapters
// need to construct an outbound message. The dispatch core builds this from
// the typed Draft + recipient resolver before calling Send.
type Outbound struct {
	TicketID  string
	DraftID   string
	Channel   string
	Recipient string // phone / email / rbi_cms_complaint_id / telegram chat_id, never empty when Send is called
	Subject   string // email only; "" otherwise
	Body      string
	Language  string
	ThreadID  string // email only: channel-native conversation handle for In-Reply-To/References; "" otherwise
}

// Result is what a successful Send returns. ExternalMessageID is the
// channel-provided handle (WhatsApp wamid, email Message-Id, etc.).
type Result struct {
	ExternalMessageID string
}

// Channel is the one-method adapter contract. Implementations MUST be
// goroutine-safe — the dispatcher serves consumer + HTTP traffic in
// parallel and a single adapter instance is shared across both.
type Channel interface {
	Send(ctx context.Context, msg Outbound) (Result, error)
}

// ErrMissingRecipient is returned by adapters when the resolver was unable
// to populate Outbound.Recipient. Surfaces as outbound_messages.error_code
// = "missing_recipient" so operators can spot the cause at a glance.
var ErrMissingRecipient = errors.New("missing recipient")

// Registry maps channel enum -> adapter. The dispatcher fails closed when
// asked to send on an unregistered channel (better than silently dropping).
type Registry struct {
	channels map[string]Channel
}

// NewRegistry returns an empty Registry. Use Register to populate it.
func NewRegistry() *Registry { return &Registry{channels: map[string]Channel{}} }

// Register associates name with adapter. Subsequent calls with the same
// name overwrite; main wires the production set exactly once at startup.
func (r *Registry) Register(name string, c Channel) {
	r.channels[name] = c
}

// Lookup returns the adapter for the named channel, or an error when the
// channel has not been registered.
func (r *Registry) Lookup(name string) (Channel, error) {
	c, ok := r.channels[name]
	if !ok {
		return nil, fmt.Errorf("no adapter registered for channel %q", name)
	}
	return c, nil
}

// Names returns the set of registered channel names. Used for /health.
func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.channels))
	for k := range r.channels {
		out = append(out, k)
	}
	return out
}
