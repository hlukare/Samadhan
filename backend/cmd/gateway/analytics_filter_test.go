package main

import (
	"context"
	"strings"
	"testing"
)

// whereSQL must emit sequential $N placeholders starting at the given index and
// return the args in the SAME order — a mismatch silently corrupts every
// filtered query.
func TestWhereSQL_PlaceholderNumberingAndArgs(t *testing.T) {
	f := analyticsFilters{
		City:     "Pune",
		Severity: "P0",
		Branch:   "11111111-1111-1111-1111-111111111111",
		Channel:  "whatsapp",
	}
	sql, args := f.whereSQL(2) // caller used $1 for days

	// placeholders appear in order, starting at $2
	for i, want := range []string{"$2", "$3", "$4", "$5"} {
		if !strings.Contains(sql, want) {
			t.Fatalf("missing placeholder %s in %q", want, sql)
		}
		_ = i
	}
	if strings.Contains(sql, "$1") || strings.Contains(sql, "$6") {
		t.Fatalf("unexpected placeholder numbering in %q", sql)
	}
	// args match emission order: city, severity, branch, channel
	want := []any{"Pune", "P0", "11111111-1111-1111-1111-111111111111", "whatsapp"}
	if len(args) != len(want) {
		t.Fatalf("got %d args, want %d: %v", len(args), len(want), args)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("arg[%d] = %v, want %v", i, args[i], want[i])
		}
	}
}

func TestWhereSQL_Empty(t *testing.T) {
	sql, args := analyticsFilters{Days: 30}.whereSQL(2)
	if sql != "" || len(args) != 0 {
		t.Fatalf("empty lens should yield no predicate, got sql=%q args=%v", sql, args)
	}
}

// group_by must NEVER be interpolated raw — anything outside the whitelist is
// rejected before a query is built (tested with a nil pool: a non-whitelisted
// value must error without ever touching the DB).
func TestQueryBreakdown_RejectsNonWhitelistedGroupBy(t *testing.T) {
	for _, bad := range []string{
		"t.geo_city; DROP TABLE tickets", "1=1", "password", "",
	} {
		_, err := queryBreakdown(context.Background(), nil, analyticsFilters{Days: 30}, bad)
		if err == nil {
			t.Fatalf("group_by %q was accepted; injection guard failed", bad)
		}
	}
}

func TestClampDays(t *testing.T) {
	cases := map[string]int{"": 30, "x": 30, "1": 7, "7": 7, "8": 30, "30": 30, "31": 90, "365": 90}
	for in, want := range cases {
		if got := clampDays(in); got != want {
			t.Fatalf("clampDays(%q) = %d, want %d", in, got, want)
		}
	}
}
