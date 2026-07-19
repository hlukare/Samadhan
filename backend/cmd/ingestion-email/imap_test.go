package main

import "testing"

func TestEmailThreadID(t *testing.T) {
	cases := []struct {
		name string
		wh   emailWebhook
		want string
	}{
		{"first email uses own id", emailWebhook{MessageID: "<root@cust.example>"}, "root@cust.example"},
		{"reply uses references root, not our in-reply-to", emailWebhook{
			MessageID:  "<r2@cust.example>",
			InReplyTo:  "<auto1@samadhan.in>",
			References: "<root@cust.example> <auto1@samadhan.in>",
		}, "root@cust.example"},
		{"reply with only our in-reply-to falls back to own id", emailWebhook{
			MessageID: "<r2@cust.example>",
			InReplyTo: "<auto1@samadhan.in>",
		}, "r2@cust.example"},
		{"reply with customer in-reply-to, no refs", emailWebhook{
			MessageID: "<r2@cust.example>",
			InReplyTo: "<root@cust.example>",
		}, "root@cust.example"},
		{"bare id normalizes consistently", emailWebhook{MessageID: "bare@cust.example"}, "bare@cust.example"},
	}
	for _, c := range cases {
		if got := emailThreadID(&c.wh); got != c.want {
			t.Errorf("%s: emailThreadID = %q, want %q", c.name, got, c.want)
		}
	}
}

// Core regression: a customer's reply-back must resolve to the SAME handle the
// original complaint stored, so it joins the existing ticket instead of
// spawning a new one.
func TestEmailReplyResolvesToOriginalThread(t *testing.T) {
	original := emailWebhook{MessageID: "<root@cust.example>"}
	replyBack := emailWebhook{
		MessageID:  "<r2@cust.example>",
		InReplyTo:  "<auto1@samadhan.in>", // our reply's id — must be ignored
		References: "<root@cust.example> <auto1@samadhan.in>",
	}
	if got, want := emailThreadID(&replyBack), emailThreadID(&original); got != want {
		t.Errorf("reply handle %q != original handle %q", got, want)
	}
}

func TestIsSelfSent(t *testing.T) {
	const self = "support.unionbank.demo@gmail.com"
	cases := []struct {
		name string
		from string
		user string
		want bool
	}{
		{"exact match", self, self, true},
		{"case-insensitive", "SUPPORT.UnionBank.Demo@Gmail.com", self, true},
		{"with display name", `"UBI Support" <support.unionbank.demo@gmail.com>`, self, true},
		{"real customer", "customer@example.com", self, false},
		{"empty from", "", self, false},
		{"unconfigured self never drops mail", "anyone@example.com", "", false},
	}
	for _, c := range cases {
		if got := isSelfSent(c.from, c.user); got != c.want {
			t.Errorf("%s: isSelfSent(%q, %q) = %v, want %v", c.name, c.from, c.user, got, c.want)
		}
	}
}
