package main

import (
	"net/http/httptest"
	"testing"
)

func TestParseWindowDays(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"", 30},        // default
		{"7", 7},        // exact small
		{"30", 30},      // exact medium
		{"90", 90},      // exact large
		{"1", 7},        // < 7 clamps up to the 7d bucket
		{"14", 30},      // between 7 and 30 -> 30
		{"45", 90},      // between 30 and 90 -> 90
		{"365", 90},     // very large -> 90
		{"garbage", 30}, // non-numeric falls back to default
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/v1/analytics/trends?days="+c.in, nil)
		if got := parseWindowDays(r); got != c.want {
			t.Errorf("parseWindowDays(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestBucketUnit(t *testing.T) {
	if bucketUnit(7) != "day" || bucketUnit(30) != "day" {
		t.Errorf("expected day bucket for <=30")
	}
	if bucketUnit(90) != "week" {
		t.Errorf("expected week bucket for 90")
	}
}

func TestMoverPctChange(t *testing.T) {
	cases := []struct {
		curr, prev int
		want       float64
	}{
		{0, 0, 0},      // absent both periods -> flat
		{5, 0, 100},    // brand new this period
		{0, 4, -100},   // disappeared
		{14, 10, 40},   // +40%
		{5, 10, -50},   // halved
		{10, 10, 0},    // unchanged
	}
	for _, c := range cases {
		if got := moverPctChange(c.curr, c.prev); got != c.want {
			t.Errorf("moverPctChange(%d,%d) = %v, want %v", c.curr, c.prev, got, c.want)
		}
	}
}

func TestClusterSigStableAndDistinct(t *testing.T) {
	a := clusterSig("geo_category", "upi_dispute|upi|Mumbai")
	b := clusterSig("geo_category", "upi_dispute|upi|Mumbai")
	if a != b {
		t.Errorf("signature not stable: %q != %q", a, b)
	}
	if len(a) != 64 {
		t.Errorf("expected 64-char sha256 hex, got %d", len(a))
	}
	// Different signal type with the same key must not collide.
	if clusterSig("incident", "upi_dispute|upi|Mumbai") == a {
		t.Errorf("signatures collided across signal types")
	}
	// Different key must not collide.
	if clusterSig("geo_category", "atm_dispute|atm|Pune") == a {
		t.Errorf("signatures collided across keys")
	}
}

func TestZipSamples(t *testing.T) {
	got := zipSamples([]string{"id1", "id2"}, []string{"SAM-1", "SAM-2"})
	if len(got) != 2 || got[0].ID != "id1" || got[0].TicketNo != "SAM-1" {
		t.Fatalf("unexpected zip: %+v", got)
	}
	// Mismatched lengths must not panic and must stop at the shorter slice.
	if len(zipSamples([]string{"id1", "id2"}, []string{"SAM-1"})) != 1 {
		t.Errorf("expected zip to stop at shorter slice")
	}
	if len(zipSamples(nil, nil)) != 0 {
		t.Errorf("expected empty zip for nil inputs")
	}
}

func TestDeref(t *testing.T) {
	if deref(nil) != "" {
		t.Errorf("deref(nil) should be empty string")
	}
	s := "x"
	if deref(&s) != "x" {
		t.Errorf("deref(&s) should return value")
	}
}
