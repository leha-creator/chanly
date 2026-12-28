package domain

import (
	"testing"
	"time"
)

func TestPayoutCalendar(t *testing.T) {
	for _, c := range []struct{ rule, day, start, end string }{
		{"weekly:1", "2027-01-01", "2026-12-28", "2027-01-04"},
		{"twice", "2026-12-16", "2026-12-16", "2027-01-01"},
		{"monthly", "2027-01-01", "2027-01-01", "2027-02-01"},
		{"interval:10:2027-01-05", "2026-12-31", "2026-12-26", "2027-01-05"},
		{"days:5,15,29,30,31", "2028-02-29", "2028-02-29", "2028-03-05"},
		{"days:31", "2027-02-27", "2027-01-31", "2027-02-28"},
	} {
		at, _ := time.ParseInLocation(time.DateOnly, c.day, moscow)
		a, b, err := Window(c.rule, at)
		if err != nil || a.Format(time.DateOnly) != c.start || b.Format(time.DateOnly) != c.end {
			t.Fatal(c, a, b, err)
		}
		_, cut, err := Window(c.rule, a.Add(-time.Nanosecond))
		if err != nil || !cut.Equal(a) {
			t.Fatal(c, cut, err)
		}
	}
	for _, bad := range []string{"weekly:0", "weekly:8", "days:", "days:0", "interval:0:2026-01-01", "interval:2:bad", "daily"} {
		if _, _, err := Window(bad, time.Now()); err == nil {
			t.Fatal(bad)
		}
	}
}
