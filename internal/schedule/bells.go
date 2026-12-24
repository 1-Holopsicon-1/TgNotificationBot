package schedule

import "time"

// SlotTime is a lesson's start and end wall-clock time in Moscow time.
type SlotTime struct {
	Start, End time.Time
}

// moscow is the time zone used for all schedule times. Moscow is UTC+3 all
// year, so the fixed zone fallback stays correct on systems without tzdata.
var moscow = func() *time.Location {
	if loc, err := time.LoadLocation("Europe/Moscow"); err == nil {
		return loc
	}
	return time.FixedZone("MSK", 3*60*60)
}()

// bellTables maps evening variant -> slot -> [start, end] as "H:MM" strings.
// Copied verbatim from the dmami frontend (§3 of the design spec).
var bellTables = map[int]map[int][2]string{
	0: {
		1: {"9:00", "10:30"},
		2: {"10:40", "12:10"},
		3: {"12:20", "13:50"},
		4: {"14:30", "16:00"},
		5: {"16:10", "17:40"},
		6: {"17:50", "19:20"},
		7: {"19:30", "21:00"},
	},
	1: {
		1: {"9:00", "10:30"},
		2: {"10:40", "12:10"},
		3: {"12:20", "13:50"},
		4: {"14:30", "16:00"},
		5: {"16:10", "17:40"},
		6: {"18:20", "19:40"},
		7: {"19:50", "21:10"},
	},
	2: {
		1: {"9:00", "10:30"},
		2: {"10:40", "12:10"},
		3: {"12:20", "13:50"},
		4: {"14:30", "16:00"},
		5: {"16:10", "17:40"},
		6: {"18:30", "20:00"},
		7: {"20:10", "21:40"},
	},
}

// Bell returns the start and end of slot on day according to the evening bell
// table. day is interpreted in Moscow time, and Start/End are in Moscow time.
// It reports false for an unknown evening variant or a slot outside 1..7.
func Bell(evening, slot int, day time.Time) (SlotTime, bool) {
	table, ok := bellTables[evening]
	if !ok {
		return SlotTime{}, false
	}
	rng, ok := table[slot]
	if !ok {
		return SlotTime{}, false
	}

	d := day.In(moscow)
	start, err := slotTimeOn(rng[0], d)
	if err != nil {
		return SlotTime{}, false
	}
	end, err := slotTimeOn(rng[1], d)
	if err != nil {
		return SlotTime{}, false
	}
	return SlotTime{Start: start, End: end}, true
}

func slotTimeOn(hhmm string, day time.Time) (time.Time, error) {
	parsed, err := time.ParseInLocation("15:04", hhmm, moscow)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(day.Year(), day.Month(), day.Day(), parsed.Hour(), parsed.Minute(), 0, 0, moscow), nil
}
