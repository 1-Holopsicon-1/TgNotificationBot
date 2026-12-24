package store

import (
	"fmt"
	"time"
)

// User is a bot subscriber with a group code and alarm/diff settings.
type User struct {
	ChatID      int64
	ThreadID    int64
	GroupCode   string
	OffsetMin   int
	RepeatSec   int64
	Mode        string
	DiffEnabled bool
	CreatedAt   time.Time
}

// Alarm is one active notification cycle for a chat. Test marks synthetic
// test cycles, which have a zero DayDate.
type Alarm struct {
	ChatID     int64
	DayDate    time.Time
	Slot       int
	NextFireAt time.Time
	Deadline   time.Time
	AckToken   string
	Test       bool
}

// timeText serializes t as RFC3339 in UTC, per the SQLite storage rule.
func timeText(t time.Time) string {
	return t.UTC().Truncate(time.Second).Format(time.RFC3339)
}

// timeFromText parses an RFC3339 timestamp stored in SQLite.
func timeFromText(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse time %q as RFC3339: %w", s, err)
	}
	return t, nil
}

// boolInt converts a bool to the SQLite integer representation (0/1).
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
