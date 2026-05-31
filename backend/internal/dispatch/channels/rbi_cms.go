package channels

import (
	"context"

	"github.com/google/uuid"
)

// RBICMS is a stub adapter for the RBI Complaint Management System portal.
// The real integration is a SOAP-or-portal-bot push; for the hackathon we
// echo the inbound flow's idempotent "log + fake id" shape so the loop is
// observable end-to-end.
type RBICMS struct{}

// NewRBICMS returns the stub adapter.
func NewRBICMS() *RBICMS { return &RBICMS{} }

// Send returns a synthetic `RBICMS-OUT-<uuid8>` id. Requires a non-empty
// Recipient (the rbi_cms_complaint_id, resolved upstream from the ticket).
func (r *RBICMS) Send(_ context.Context, msg Outbound) (Result, error) {
	if msg.Recipient == "" {
		return Result{}, ErrMissingRecipient
	}
	return Result{ExternalMessageID: "RBICMS-OUT-" + uuid.NewString()[:8]}, nil
}
