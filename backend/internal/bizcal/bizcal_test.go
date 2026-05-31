package bizcal

import (
	"testing"
	"time"
)

// All fixtures use UTC, 09:00-18:00 (540 business minutes/day), Mon-Fri.
// Reference dates: 2026-05-27 Wed, -28 Thu, -29 Fri, -30 Sat, -31 Sun, 06-01 Mon.

func weekdayCal(holidays ...string) *Calendar {
	return New(time.UTC, 9, 18,
		[]time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday},
		holidays)
}

func at(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t.UTC()
}

func TestIsBusinessTime(t *testing.T) {
	c := weekdayCal()
	cases := []struct {
		when string
		want bool
	}{
		{"2026-05-27 10:00", true},  // Wed mid-morning
		{"2026-05-27 08:59", false}, // before open
		{"2026-05-27 18:00", false}, // at close (exclusive)
		{"2026-05-27 17:59", true},  // last business minute
		{"2026-05-30 12:00", false}, // Saturday
		{"2026-05-31 12:00", false}, // Sunday
	}
	for _, tc := range cases {
		if got := c.IsBusinessTime(at(tc.when)); got != tc.want {
			t.Errorf("IsBusinessTime(%s) = %v, want %v", tc.when, got, tc.want)
		}
	}
}

func TestAddBusinessMinutes(t *testing.T) {
	c := weekdayCal()
	hol := weekdayCal("2026-05-28") // Thu is a holiday
	cases := []struct {
		name  string
		cal   *Calendar
		start string
		mins  int
		want  string
	}{
		{"within same day", c, "2026-05-27 10:00", 120, "2026-05-27 12:00"},
		{"overflow into next day", c, "2026-05-27 17:00", 120, "2026-05-28 10:00"},
		{"start before open", c, "2026-05-27 07:00", 60, "2026-05-27 10:00"},
		{"weekend skip", c, "2026-05-29 17:00", 120, "2026-06-01 10:00"},
		{"holiday skip", hol, "2026-05-27 17:00", 120, "2026-05-29 10:00"},
		{"start on weekend", c, "2026-05-30 12:00", 60, "2026-06-01 10:00"},
	}
	for _, tc := range cases {
		if got := tc.cal.AddBusinessMinutes(at(tc.start), tc.mins); !got.Equal(at(tc.want)) {
			t.Errorf("%s: AddBusinessMinutes(%s, %d) = %s, want %s",
				tc.name, tc.start, tc.mins, got.Format("2006-01-02 15:04"), tc.want)
		}
	}
}

func TestBusinessMinutesBetween(t *testing.T) {
	c := weekdayCal()
	cases := []struct {
		name string
		a, b string
		want int
	}{
		{"same day", "2026-05-27 10:00", "2026-05-27 12:00", 120},
		{"across night", "2026-05-27 17:00", "2026-05-28 10:00", 120},
		{"across weekend", "2026-05-29 17:00", "2026-06-01 10:00", 120},
		{"clamps to window", "2026-05-27 07:00", "2026-05-27 20:00", 540},
		{"reversed is zero", "2026-05-27 12:00", "2026-05-27 10:00", 0},
	}
	for _, tc := range cases {
		if got := c.BusinessMinutesBetween(at(tc.a), at(tc.b)); got != tc.want {
			t.Errorf("%s: BusinessMinutesBetween(%s, %s) = %d, want %d",
				tc.name, tc.a, tc.b, got, tc.want)
		}
	}
}

// Pause/resume round-trip: a deadline pushed forward by the business minutes
// lost to a pause should land exactly where the original budget would have,
// had the pause window not existed.
func TestPauseResumeRoundTrip(t *testing.T) {
	c := weekdayCal()
	opened := at("2026-05-27 10:00")
	deadline := c.AddBusinessMinutes(opened, 300) // 5 business hours -> 15:00 Wed

	pausedAt := at("2026-05-27 12:00")
	resumedAt := at("2026-05-28 11:00") // overnight pause
	lost := c.BusinessMinutesBetween(pausedAt, resumedAt)
	pushed := c.AddBusinessMinutes(deadline, lost)

	// 12:00->18:00 Wed = 360, +11:00 Thu = 120 -> 480 business minutes lost.
	if lost != 480 {
		t.Fatalf("lost = %d, want 480", lost)
	}
	// 15:00 Wed + 480 business min: 3h to 18:00 Wed (180), 300 left -> 09:00+5h = 14:00 Thu.
	if want := at("2026-05-28 14:00"); !pushed.Equal(want) {
		t.Errorf("pushed deadline = %s, want %s", pushed.Format("2006-01-02 15:04"), want.Format("2006-01-02 15:04"))
	}
}
