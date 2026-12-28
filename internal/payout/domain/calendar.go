package domain

import (
	"strconv"
	"strings"
	"time"
)

// Window returns the half-open interval containing at. Boundaries are Moscow midnights.
func Window(rule string, at time.Time) (time.Time, time.Time, error) {
	local := at.In(moscow)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, moscow)
	var start, end time.Time
	kind, value, _ := strings.Cut(rule, ":")
	switch kind {
	case "weekly", "interval":
		n, date, _ := strings.Cut(value, ":")
		step, err := strconv.Atoi(n)
		if err != nil || step < 1 || step > 366 {
			return start, end, ErrInvalidPayout
		}
		anchor, err := time.ParseInLocation(time.DateOnly, date, moscow)
		if kind == "weekly" {
			if step > 7 || date != "" {
				return start, end, ErrInvalidPayout
			}
			anchor = day.AddDate(0, 0, step-1-(int(day.Weekday())+6)%7)
			step = 7
		} else if err != nil || anchor.Year() < 2000 || anchor.Year() > 2200 {
			return start, end, ErrInvalidPayout
		}
		delta := int(day.Sub(anchor) / (24 * time.Hour))
		start = day.AddDate(0, 0, -((delta%step + step) % step))
		end = start.AddDate(0, 0, step)
	default:
		switch rule {
		case "monthly":
			value = "1"
		case "twice":
			value = "1,16"
		default:
			if kind != "days" {
				return start, end, ErrInvalidPayout
			}
		}
		first, _ := MonthWindow(at)
		for _, raw := range strings.Split(value, ",") {
			d, err := strconv.Atoi(raw)
			if err != nil || d < 1 || d > 31 {
				return start, end, ErrInvalidPayout
			}
			for offset := -1; offset <= 1; offset++ {
				month := first.AddDate(0, offset, 0)
				last := month.AddDate(0, 1, -1).Day()
				cut := month.AddDate(0, 0, min(d, last)-1)
				if !cut.After(at) && cut.After(start) {
					start = cut
				}
				if cut.After(at) && (end.IsZero() || cut.Before(end)) {
					end = cut
				}
			}
		}
	}
	return start, end, nil
}
