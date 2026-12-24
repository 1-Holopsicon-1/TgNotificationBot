package alarm

import "github.com/holopsicon/tgnotifbot/internal/schedule"

// FirstTarget returns the earliest-starting lesson of the day. When two
// lessons start at the same time, the one with the smaller slot wins.
func FirstTarget(ls []schedule.DayLesson) (schedule.DayLesson, bool) {
	var best schedule.DayLesson
	found := false
	for _, l := range ls {
		if !found || l.Start.Before(best.Start) ||
			(l.Start.Equal(best.Start) && l.Slot < best.Slot) {
			best = l
			found = true
		}
	}
	return best, found
}

// AllTargets returns a copy of all of today's lessons.
func AllTargets(ls []schedule.DayLesson) []schedule.DayLesson {
	out := make([]schedule.DayLesson, len(ls))
	copy(out, ls)
	return out
}
