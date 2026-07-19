package main

import "testing"

// validManualTransition is the operator-facing ticket state machine. These
// cases pin the rules that the audit found missing: no jump out of a terminal
// merged/withdrawn/rejected state, no nonsensical resolved->awaiting_customer,
// closed re-opens only to an active state, and active states move freely.
func TestValidManualTransition(t *testing.T) {
	cases := []struct {
		from, to string
		want     bool
	}{
		// active -> active / finalize
		{"triaged", "in_review", true},
		{"open", "escalated", true},
		{"in_review", "resolved", true},
		{"escalated", "closed", true},
		// resolved: finalize or re-open
		{"resolved", "closed", true},
		{"resolved", "triaged", true},            // re-open
		{"resolved", "in_review", true},          // re-open
		{"resolved", "awaiting_customer", false}, // nonsensical
		// closed: re-open only
		{"closed", "triaged", true},
		{"closed", "in_review", true},
		{"closed", "resolved", false}, // must re-open to active first
		{"closed", "escalated", false},
		// system-terminal: no manual move out
		{"merged", "triaged", false},
		{"withdrawn", "in_review", false},
		{"rejected", "resolved", false},
	}
	for _, c := range cases {
		if got := validManualTransition(c.from, c.to); got != c.want {
			t.Errorf("validManualTransition(%q,%q) = %v, want %v", c.from, c.to, got, c.want)
		}
	}
}
