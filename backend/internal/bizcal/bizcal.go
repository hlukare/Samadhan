// Package bizcal does business-time arithmetic: adding a budget of "business
// minutes" to an instant, or measuring the business minutes between two
// instants, while skipping non-business hours, weekends, and bank holidays.
//
// It exists so the scheduler can express SLA windows in business time
// (Ops Spec section 4) instead of a naive 24x7 wall clock. The calendar is
// immutable after construction and safe for concurrent reads.
package bizcal

import "time"

const dateLayout = "2006-01-02"

// Calendar describes a single business-time regime: a timezone, a daily window
// [startMin, endMin) in minutes-from-midnight, the set of business weekdays,
// and a set of holiday dates (which are skipped even if a business weekday).
type Calendar struct {
	loc          *time.Location
	startMin     int
	endMin       int
	businessDays map[time.Weekday]bool
	holidays     map[string]bool
}

// New builds a Calendar. startHour/endHour are local hours (e.g. 9 and 18);
// holidays are "2006-01-02" date strings interpreted in loc. A nil loc falls
// back to UTC. If endHour <= startHour the window is treated as empty.
func New(loc *time.Location, startHour, endHour int, days []time.Weekday, holidays []string) *Calendar {
	if loc == nil {
		loc = time.UTC
	}
	bd := make(map[time.Weekday]bool, len(days))
	for _, d := range days {
		bd[d] = true
	}
	h := make(map[string]bool, len(holidays))
	for _, s := range holidays {
		h[s] = true
	}
	return &Calendar{
		loc:          loc,
		startMin:     startHour * 60,
		endMin:       endHour * 60,
		businessDays: bd,
		holidays:     h,
	}
}

// IsBusinessDay reports whether t falls on a configured business weekday that
// is not a holiday.
func (c *Calendar) IsBusinessDay(t time.Time) bool {
	t = t.In(c.loc)
	if !c.businessDays[t.Weekday()] {
		return false
	}
	return !c.holidays[t.Format(dateLayout)]
}

// IsBusinessTime reports whether t is within the business window of a business
// day. The window is half-open: [start, end).
func (c *Calendar) IsBusinessTime(t time.Time) bool {
	t = t.In(c.loc)
	if !c.IsBusinessDay(t) {
		return false
	}
	m := t.Hour()*60 + t.Minute()
	return m >= c.startMin && m < c.endMin
}

// dayWindow returns the [start, end) business window for the calendar date of t.
func (c *Calendar) dayWindow(t time.Time) (start, end time.Time) {
	t = t.In(c.loc)
	y, mo, d := t.Date()
	start = time.Date(y, mo, d, c.startMin/60, c.startMin%60, 0, 0, c.loc)
	end = time.Date(y, mo, d, c.endMin/60, c.endMin%60, 0, 0, c.loc)
	return start, end
}

func nextMidnight(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	y, mo, d := t.Date()
	return time.Date(y, mo, d, 0, 0, 0, 0, loc).AddDate(0, 0, 1)
}

// maxIter caps the day-walk so a misconfigured calendar (e.g. no business days)
// can never spin forever; ~11 years of days is far beyond any real SLA window.
const maxIter = 4000

// AddBusinessMinutes returns the instant reached by consuming `minutes` of
// business time starting at `start`. If start is outside business hours the
// budget begins accruing at the next business instant. A non-positive budget
// returns start unchanged.
func (c *Calendar) AddBusinessMinutes(start time.Time, minutes int) time.Time {
	cur := start.In(c.loc)
	if minutes <= 0 {
		return cur
	}
	remaining := minutes
	for range maxIter {
		if !c.IsBusinessDay(cur) {
			cur = nextMidnight(cur, c.loc)
			continue
		}
		ws, we := c.dayWindow(cur)
		if cur.Before(ws) {
			cur = ws
		}
		if !cur.Before(we) { // past today's window
			cur = nextMidnight(cur, c.loc)
			continue
		}
		avail := int(we.Sub(cur).Minutes())
		if remaining <= avail {
			return cur.Add(time.Duration(remaining) * time.Minute)
		}
		remaining -= avail
		cur = nextMidnight(cur, c.loc)
	}
	return cur
}

// BusinessMinutesBetween returns the number of business minutes in [a, b).
// Returns 0 if b is not after a.
func (c *Calendar) BusinessMinutesBetween(a, b time.Time) int {
	a = a.In(c.loc)
	b = b.In(c.loc)
	if !b.After(a) {
		return 0
	}
	total := 0
	cur := a
	for range maxIter {
		if !cur.Before(b) {
			break
		}
		if c.IsBusinessDay(cur) {
			ws, we := c.dayWindow(cur)
			lo := cur
			if lo.Before(ws) {
				lo = ws
			}
			hi := b
			if hi.After(we) {
				hi = we
			}
			if hi.After(lo) {
				total += int(hi.Sub(lo).Minutes())
			}
		}
		cur = nextMidnight(cur, c.loc)
	}
	return total
}
