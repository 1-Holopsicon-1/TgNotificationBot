package schedule

import "time"

// WeekStartMSK returns the Monday 00:00 Moscow time of the week containing now.
// The week is Monday..Sunday in Moscow time regardless of the zone of now.
func WeekStartMSK(now time.Time) time.Time {
	d := now.In(moscow)
	offset := (int(d.Weekday()) + 6) % 7
	monday := d.AddDate(0, 0, -offset)
	return time.Date(monday.Year(), monday.Month(), monday.Day(), 0, 0, 0, 0, moscow)
}
