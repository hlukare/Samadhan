package channels

import (
	"context"

	"github.com/google/uuid"
)

// WhatsApp is a stub adapter: it logs the outbound message and synthesises a
// channel-style external message id (`wamid.OUT-<uuid8>`). In production this
// is swapped for the WhatsApp Business Cloud API client.
//
// Symmetric with ingestion-whatsapp on the inbound side — neither hits the
// real WhatsApp Graph API in the hackathon stack.
type WhatsApp struct{}

// NewWhatsApp returns the stub adapter.
func NewWhatsApp() *WhatsApp { return &WhatsApp{} }

// Send validates the recipient, generates a deterministic-looking wamid, and
// returns success. Errors only when Recipient is empty.
func (w *WhatsApp) Send(_ context.Context, msg Outbound) (Result, error) {
	if msg.Recipient == "" {
		return Result{}, ErrMissingRecipient
	}
	return Result{ExternalMessageID: "wamid.OUT-" + uuid.NewString()[:8]}, nil
}
