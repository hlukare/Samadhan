package main

import (
	"net/http"
	"testing"
)

func TestClientIP(t *testing.T) {
	cases := []struct {
		name string
		xff  string
		peer string
		want string
	}{
		{"xff single", "203.0.113.7", "10.0.0.1:5555", "203.0.113.7"},
		{"xff chain uses first", "203.0.113.7, 10.0.0.1", "10.0.0.1:5555", "203.0.113.7"},
		{"no xff falls back to peer host", "", "10.0.0.1:5555", "10.0.0.1"},
		{"peer without port", "", "10.0.0.1", "10.0.0.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &http.Request{Header: http.Header{}, RemoteAddr: c.peer}
			if c.xff != "" {
				r.Header.Set("X-Forwarded-For", c.xff)
			}
			if got := clientIP(r); got != c.want {
				t.Fatalf("clientIP = %q, want %q", got, c.want)
			}
		})
	}
}
