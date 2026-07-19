package main

import "testing"

func TestIsChitchat(t *testing.T) {
	chitchat := []string{
		"thanks!",
		"hello there",
		"hi",
		"ok",
		"thank you so much",
		"👍",
		"🙏🙏",
		"Subject: hi\n\nthanks!", // email-prefixed body
		"good morning",
	}
	notChitchat := []string{
		"My UPI payment failed but Rs 5000 was debited. RRN 600000000001.",
		"thanks but my money is still missing", // deficiency content → real complaint
		"what are your branch timings tomorrow?", // a request, not small talk
		"Subject: hi\n\nmy account was debited twice",
		"", // empty
		"Subject: hi", // subject only, no body
	}
	for _, s := range chitchat {
		if !isChitchat(s) {
			t.Errorf("isChitchat(%q) = false, want true", s)
		}
	}
	for _, s := range notChitchat {
		if isChitchat(s) {
			t.Errorf("isChitchat(%q) = true, want false", s)
		}
	}
}
