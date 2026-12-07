package panel

import (
	"testing"
	"time"
)

func TestWeekOf(t *testing.T) {
	loc := time.FixedZone("BRT", -3*3600)
	now := time.Date(2026, 12, 7, 2, 0, 0, 0, time.UTC) // Sunday 23:00 in BRT
	for day, want := range map[string]string{
		"":           "2026-11-30",
		"2026-12-07": "2026-12-07", // a Monday
		"2026-12-13": "2026-12-07", // a Sunday
		"2026-12-10": "2026-12-07",
		"nonsense":   "2026-11-30",
	} {
		got := weekOf(day, now, loc)
		if got.Format("2006-01-02") != want || got.Weekday() != time.Monday || got.Location() != loc {
			t.Errorf("weekOf(%q) = %s, want %s", day, got, want)
		}
	}
}
