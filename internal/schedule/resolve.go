package schedule

import (
	"sort"
	"strconv"
	"time"
)

// DayLesson is a lesson resolved onto a concrete calendar day with its bell
// times in Moscow time.
type DayLesson struct {
	Date   time.Time
	Slot   int
	Start  time.Time
	End    time.Time
	Lesson Lesson
}

const isoDateLayout = "2006-01-02"

// Valid reports whether both dmami payloads are usable for the group: each
// part must carry status "ok" and a non-empty group title. Non-empty grids or
// non-nil optional fields do not prove real content.
func (s *Schedule) Valid() bool {
	if s == nil {
		return false
	}
	return s.Sem.Status == "ok" && s.Sem.Group.Title != "" &&
		s.Ses.Status == "ok" && s.Ses.Group.Title != ""
}

// LessonsOn resolves the lessons for date. date may be in any zone; it is
// converted to Moscow time internally. The session grid is used when the
// session response is active for that date (Ses.IsSession and
// DateFrom <= date <= DateTo); otherwise the semester grid is used for the
// weekday (Monday..Saturday, Sunday empty) with lessons filtered by
// Df <= date <= Dt. Malformed dates are skipped. The result is sorted by
// slot and is never nil.
func (s *Schedule) LessonsOn(date time.Time) []DayLesson {
	if s == nil {
		return []DayLesson{}
	}

	loc := date.In(moscow)
	day := time.Date(loc.Year(), loc.Month(), loc.Day(), 0, 0, 0, 0, moscow)
	dayISO := day.Format(isoDateLayout)

	if s.Ses.IsSession && inDateRange(dayISO, s.Ses.Group.DateFrom, s.Ses.Group.DateTo) {
		return resolveSlots(s.Ses.Grid[dayISO], day, s.Ses.Group.Evening, false)
	}

	weekday := int(day.Weekday())
	if weekday == 0 { // Sunday is not in the dmami grid.
		return []DayLesson{}
	}
	return resolveSlots(s.Sem.Grid[strconv.Itoa(weekday)], day, s.Sem.Group.Evening, true)
}

// resolveSlots builds DayLessons from a slot map. Empty slots, non-numeric
// slot keys and slots without bell times are skipped. When filterByRange is
// set, lessons whose Df/Dt are unparseable or do not cover day are skipped.
func resolveSlots(slots map[string][]Lesson, day time.Time, evening int, filterByRange bool) []DayLesson {
	out := []DayLesson{}
	dayISO := day.Format(isoDateLayout)

	for slotKey, lessons := range slots {
		if len(lessons) == 0 {
			continue
		}
		slot, err := strconv.Atoi(slotKey)
		if err != nil {
			continue
		}
		bell, ok := Bell(evening, slot, day)
		if !ok {
			continue
		}
		for _, lesson := range lessons {
			if filterByRange && !inDateRange(dayISO, lesson.Df, lesson.Dt) {
				continue
			}
			out = append(out, DayLesson{
				Date:   day,
				Slot:   slot,
				Start:  bell.Start,
				End:    bell.End,
				Lesson: lesson,
			})
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].Slot < out[j].Slot })
	return out
}

// inDateRange reports whether dayISO lies within [from, to] as strict ISO
// calendar dates. Unparseable values yield false.
func inDateRange(dayISO, from, to string) bool {
	day, ok := parseISODate(dayISO)
	if !ok {
		return false
	}
	fromDate, ok := parseISODate(from)
	if !ok {
		return false
	}
	toDate, ok := parseISODate(to)
	if !ok {
		return false
	}
	return !day.Before(fromDate) && !day.After(toDate)
}

func parseISODate(s string) (time.Time, bool) {
	if len(s) != len(isoDateLayout) {
		return time.Time{}, false
	}
	t, err := time.Parse(isoDateLayout, s)
	if err != nil || t.Format(isoDateLayout) != s {
		return time.Time{}, false
	}
	return t, true
}
