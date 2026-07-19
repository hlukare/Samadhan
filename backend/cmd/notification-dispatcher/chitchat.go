package main

import (
	"regexp"
	"strings"
	"unicode"
)

// isChitchat decides whether an inbound message is non-actionable small talk
// (greeting / thanks / ack / emoji), so the instant intake receipt ("we've
// received your message…") is NOT sent for it — otherwise a customer who just
// says "thanks" gets the receipt AND the conversation router's chat reply.
//
// This mirrors ai-service app/kind.py's anchored chit-chat detection: only a
// PURE social message matches (any extra content word falls through → a receipt
// is sent, which is the safe default). The intake receipt fires before triage,
// so kind isn't known yet — this is the same deterministic, no-LLM heuristic the
// router will reach for `kind=chitchat`. ponytail: kept in sync with kind.py by
// hand; a shared definition would remove the drift, but there's no Go↔Python lib seam.
var chitchatRe = regexp.MustCompile(`^[\W_]*(hi+|hey+|hello|hiya|yo|namaste|namaskar|greetings|` +
	`good\s+(morning|afternoon|evening|day)|thanks|thank\s+you|thx|ty|tysm|` +
	`ok|okay|k|kk|cool|great|nice|awesome|perfect|fine|got\s+it|noted|understood|sure|alright|` +
	`bye+|goodbye|see\s+you|see\s+ya|take\s+care|cheers)` +
	`(\s+(there|all|so\s+much|very\s+much|a\s+lot|you|sir|madam|ma'?am|ji|friend|team|again))*[\W_]*$`)

func isChitchat(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	// Email ingestion prepends "Subject: <subj>\n\n<body>"; the body decides.
	if strings.HasPrefix(t, "subject:") {
		_, rest, found := strings.Cut(t, "\n")
		if !found {
			return false
		}
		t = strings.TrimSpace(rest)
	}
	if t == "" {
		return false
	}
	// Emoji- / punctuation-only (no letter or digit in any script). Uses unicode
	// classes, not \W, so a Devanagari/Tamil message isn't mistaken for emoji.
	if !strings.ContainsFunc(t, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
		return true
	}
	return chitchatRe.MatchString(t)
}
