package diff

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/schedule"
)

// canonLesson is the subset of schedule.Lesson that participates in schedule
// comparison. Auditories are intentionally absent: they are compared through
// location because auditories[].title may contain volatile HTML markup.
type canonLesson struct {
	Sbj      string   `json:"sbj"`
	Teachers []string `json:"teachers"`
	Location string   `json:"location"`
	Type     string   `json:"type"`
	Df       string   `json:"df"`
	Dt       string   `json:"dt"`
}

// slotKey identifies one grid cell across both dmami modes. DayKey is an ISO
// date in session mode and a weekday key ("1".."6") in semester mode.
type slotKey struct {
	SemMode bool
	DayKey  string
	Slot    int
}

// canonEntry is one canonical lesson together with its original Lesson (used
// as Before/After payload in Change).
type canonEntry struct {
	Key   slotKey
	Canon canonLesson
	Full  schedule.Lesson
}

// Canonicalize returns deterministic JSON for s: a JSON object keyed by
// (mode, day, slot) whose values are lesson arrays sorted canonically. Missing
// or degenerate grid cells are treated as absent.
func Canonicalize(s *schedule.Schedule) string {
	entries := collectEntries(s)
	doc := make(map[string][]canonLesson, len(entries))
	for _, e := range entries {
		key := e.Key.canonicalKey()
		doc[key] = append(doc[key], e.Canon)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		// The canonical types are plain JSON values; encoding cannot fail.
		return "{}"
	}
	return string(raw)
}

func (k slotKey) canonicalKey() string {
	mode := "ses"
	if k.SemMode {
		mode = "sem"
	}
	return fmt.Sprintf("%s|%s|%02d", mode, k.DayKey, k.Slot)
}

func (k slotKey) less(other slotKey) bool {
	if k.SemMode != other.SemMode {
		return !k.SemMode
	}
	if k.DayKey != other.DayKey {
		return k.DayKey < other.DayKey
	}
	return k.Slot < other.Slot
}

func collectEntries(s *schedule.Schedule) []canonEntry {
	if s == nil {
		return nil
	}
	var entries []canonEntry
	entries = collectResponse(entries, s.Sem.Grid, true)
	entries = collectResponse(entries, s.Ses.Grid, false)
	sort.Slice(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Key != b.Key {
			return a.Key.less(b.Key)
		}
		return lessCanon(a.Canon, b.Canon)
	})
	return entries
}

func collectResponse(dst []canonEntry, grid map[string]map[string][]schedule.Lesson, semMode bool) []canonEntry {
	for dayKey, slots := range grid {
		if !validDayKey(dayKey, semMode) {
			continue
		}
		for slotStr, lessons := range slots {
			slot, err := strconv.Atoi(slotStr)
			if err != nil || slot <= 0 {
				continue
			}
			for _, lesson := range lessons {
				canon := canonicalLesson(lesson)
				if canon.isEmpty() {
					continue
				}
				dst = append(dst, canonEntry{
					Key:   slotKey{SemMode: semMode, DayKey: dayKey, Slot: slot},
					Canon: canon,
					Full:  cloneLesson(lesson),
				})
			}
		}
	}
	return dst
}

func validDayKey(dayKey string, semMode bool) bool {
	if semMode {
		n, err := strconv.Atoi(dayKey)
		return err == nil && n > 0
	}
	_, err := time.Parse("2006-01-02", dayKey)
	return err == nil
}

func canonicalLesson(l schedule.Lesson) canonLesson {
	teachers := make([]string, len(l.Teachers))
	copy(teachers, l.Teachers)
	return canonLesson{
		Sbj:      l.Sbj,
		Teachers: teachers,
		Location: l.Location,
		Type:     l.Type,
		Df:       l.Df,
		Dt:       l.Dt,
	}
}

func (c canonLesson) isEmpty() bool {
	return c.Sbj == "" && len(c.Teachers) == 0 && c.Location == "" &&
		c.Type == "" && c.Df == "" && c.Dt == ""
}

func (c canonLesson) equal(other canonLesson) bool {
	return c.Sbj == other.Sbj &&
		slices.Equal(c.Teachers, other.Teachers) &&
		c.Location == other.Location &&
		c.Type == other.Type &&
		c.Df == other.Df &&
		c.Dt == other.Dt
}

func lessCanon(a, b canonLesson) bool {
	if a.Sbj != b.Sbj {
		return a.Sbj < b.Sbj
	}
	if cmp := slices.Compare(a.Teachers, b.Teachers); cmp != 0 {
		return cmp < 0
	}
	if a.Location != b.Location {
		return a.Location < b.Location
	}
	if a.Type != b.Type {
		return a.Type < b.Type
	}
	if a.Df != b.Df {
		return a.Df < b.Df
	}
	return a.Dt < b.Dt
}

func cloneLesson(l schedule.Lesson) schedule.Lesson {
	out := l
	out.Teachers = append([]string(nil), l.Teachers...)
	out.Auditories = append([]schedule.Auditory(nil), l.Auditories...)
	out.ShortRooms = append([]string(nil), l.ShortRooms...)
	if l.ELink != nil {
		v := *l.ELink
		out.ELink = &v
	}
	return out
}

func parseISODate(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}
	}
	return t
}
