package dispatch

import (
	"crypto/sha256"
	"encoding/hex"
)

// IdempotencyKey is the SHA-256 hex of (ticket_id || "|" || draft_id || "|" || channel).
// Per contracts/kafka/replies.sent.v1.schema.json this guarantees no double-send
// across retries: the same (ticket, draft, channel) triple always hashes to the
// same key, and outbound_messages.idempotency_key has a UNIQUE constraint.
//
// The separator is a single ASCII pipe so the hash input is deterministic and
// human-greppable in logs.
func IdempotencyKey(ticketID, draftID, channel string) string {
	sum := sha256.Sum256([]byte(ticketID + "|" + draftID + "|" + channel))
	return hex.EncodeToString(sum[:])
}
