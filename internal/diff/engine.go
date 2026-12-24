package diff

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/schedule"
)

// Change is a single schedule difference.
type Change struct {
	Date           time.Time
	DayKey, Df, Dt string
	SemMode        bool
	Slot           int
	Kind           string // "add" | "del" | "mod"
	Before, After  *schedule.Lesson
}

// Diff compares two schedules by canonical keys (mode, day, slot). Appeared
// lessons produce "add", disappeared "del", differing lessons "mod" with the
// full old and new lessons attached.
func Diff(oldS, newS *schedule.Schedule) []Change {
	return diffEntries(collectEntries(oldS), collectEntries(newS))
}

// DiffCanon compares two canonical JSON schedules produced by Canonicalize.
// It returns an error when either canonical snapshot cannot be decoded.
func DiffCanon(oldCanon, newCanon string) ([]Change, error) {
	oldEntries, err := decodeCanon(oldCanon)
	if err != nil {
		return nil, fmt.Errorf("decode old canonical schedule: %w", err)
	}
	newEntries, err := decodeCanon(newCanon)
	if err != nil {
		return nil, fmt.Errorf("decode new canonical schedule: %w", err)
	}
	return diffEntries(oldEntries, newEntries), nil
}

func decodeCanon(raw string) ([]canonEntry, error) {
	var doc map[string][]canonLesson
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return nil, err
	}
	var entries []canonEntry
	for keyStr, lessons := range doc {
		key, err := parseCanonicalKey(keyStr)
		if err != nil {
			return nil, err
		}
		for _, c := range lessons {
			entries = append(entries, canonEntry{
				Key:   key,
				Canon: c,
				Full: schedule.Lesson{
					Sbj:      c.Sbj,
					Teachers: append([]string(nil), c.Teachers...),
					Location: c.Location,
					Type:     c.Type,
					Df:       c.Df,
					Dt:       c.Dt,
				},
			})
		}
	}
	return entries, nil
}

func parseCanonicalKey(s string) (slotKey, error) {
	parts := strings.Split(s, "|")
	if len(parts) != 3 {
		return slotKey{}, fmt.Errorf("invalid canonical key %q", s)
	}
	var semMode bool
	switch parts[0] {
	case "sem":
		semMode = true
	case "ses":
		semMode = false
	default:
		return slotKey{}, fmt.Errorf("invalid canonical key mode %q", s)
	}
	if !validDayKey(parts[1], semMode) {
		return slotKey{}, fmt.Errorf("invalid canonical key day %q", s)
	}
	slot, err := strconv.Atoi(parts[2])
	if err != nil || slot <= 0 {
		return slotKey{}, fmt.Errorf("invalid canonical key slot %q", s)
	}
	return slotKey{SemMode: semMode, DayKey: parts[1], Slot: slot}, nil
}

func diffEntries(oldEntries, newEntries []canonEntry) []Change {
	oldByKey := groupEntries(oldEntries)
	newByKey := groupEntries(newEntries)

	keySet := make(map[slotKey]struct{}, len(oldByKey)+len(newByKey))
	for k := range oldByKey {
		keySet[k] = struct{}{}
	}
	for k := range newByKey {
		keySet[k] = struct{}{}
	}
	keys := make([]slotKey, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].less(keys[j]) })

	var changes []Change
	for _, key := range keys {
		oldList := oldByKey[key]
		newList := newByKey[key]
		oldUsed := make([]bool, len(oldList))
		newUsed := make([]bool, len(newList))

		// Cancel out exact matches first so an untouched lesson in a multi-lesson
		// slot is never paired up as a spurious modification.
		for i := range oldList {
			for j := range newList {
				if newUsed[j] {
					continue
				}
				if oldList[i].Canon.equal(newList[j].Canon) {
					oldUsed[i] = true
					newUsed[j] = true
					break
				}
			}
		}

		var remOld, remNew []canonEntry
		for i, e := range oldList {
			if !oldUsed[i] {
				remOld = append(remOld, e)
			}
		}
		for j, e := range newList {
			if !newUsed[j] {
				remNew = append(remNew, e)
			}
		}

		paired := len(remOld)
		if len(remNew) < paired {
			paired = len(remNew)
		}
		for i := 0; i < paired; i++ {
			changes = append(changes, makeChange(key, "mod", &remOld[i], &remNew[i]))
		}
		for i := paired; i < len(remOld); i++ {
			changes = append(changes, makeChange(key, "del", &remOld[i], nil))
		}
		for i := paired; i < len(remNew); i++ {
			changes = append(changes, makeChange(key, "add", nil, &remNew[i]))
		}
	}
	return changes
}

func groupEntries(entries []canonEntry) map[slotKey][]canonEntry {
	out := make(map[slotKey][]canonEntry)
	for _, e := range entries {
		out[e.Key] = append(out[e.Key], e)
	}
	return out
}

func makeChange(key slotKey, kind string, before, after *canonEntry) Change {
	ref := after
	if ref == nil {
		ref = before
	}
	c := Change{
		DayKey:  key.DayKey,
		SemMode: key.SemMode,
		Slot:    key.Slot,
		Kind:    kind,
	}
	if ref != nil {
		c.Df = ref.Canon.Df
		c.Dt = ref.Canon.Dt
	}
	if key.SemMode {
		c.Date = parseISODate(c.Df)
		if c.Date.IsZero() {
			c.Date = parseISODate(c.Dt)
		}
	} else {
		c.Date = parseISODate(key.DayKey)
	}
	if before != nil {
		l := cloneLesson(before.Full)
		c.Before = &l
	}
	if after != nil {
		l := cloneLesson(after.Full)
		c.After = &l
	}
	return c
}

var monthRu = [...]string{"", "янв", "фев", "мар", "апр", "май", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"}

var weekdayRu = [...]string{"вс", "пн", "вт", "ср", "чт", "пт", "сб"}

const diffDivider = "\n\n──────────────\n\n"

// Text renders changes into a human-readable Russian message. Changes are
// grouped into sections by kind (add, mod, del); empty sections are omitted.
// An empty change list yields an empty string.
func Text(group string, ch []Change) string {
	if len(ch) == 0 {
		return ""
	}
	var addItems, modItems, delItems []string
	for _, c := range ch {
		item := formatChange(c)
		if item == "" {
			continue
		}
		switch c.Kind {
		case "add":
			addItems = append(addItems, item)
		case "mod":
			modItems = append(modItems, item)
		case "del":
			delItems = append(delItems, item)
		}
	}
	if len(addItems)+len(modItems)+len(delItems) == 0 {
		return ""
	}

	var sections []string
	if len(addItems) > 0 {
		sections = append(sections, "🆕 Добавлены занятия\n\n"+strings.Join(addItems, "\n\n"))
	}
	if len(modItems) > 0 {
		sections = append(sections, "📝 Изменены занятия\n\n"+strings.Join(modItems, "\n\n"))
	}
	if len(delItems) > 0 {
		sections = append(sections, "🗑 Удалены занятия\n\n"+strings.Join(delItems, "\n\n"))
	}

	var counts []string
	if len(addItems) > 0 {
		counts = append(counts, fmt.Sprintf("%d добавления", len(addItems)))
	}
	if len(modItems) > 0 {
		counts = append(counts, fmt.Sprintf("%d изменения", len(modItems)))
	}
	if len(delItems) > 0 {
		counts = append(counts, fmt.Sprintf("%d удаления", len(delItems)))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "📋 Изменения в расписании\nГруппа %s\n\n", group)
	b.WriteString(strings.Join(sections, diffDivider))
	b.WriteString(diffDivider)
	fmt.Fprintf(&b, "📊 Итого: %s", strings.Join(counts, " · "))
	return b.String()
}

func formatChange(c Change) string {
	switch c.Kind {
	case "add":
		if c.After == nil {
			return ""
		}
		return formatLessonEntry(c, c.After)
	case "del":
		if c.Before == nil {
			return ""
		}
		return formatLessonEntry(c, c.Before)
	case "mod":
		if c.Before == nil || c.After == nil {
			return ""
		}
		return formatModEntry(c)
	default:
		return ""
	}
}

func formatLessonEntry(c Change, l *schedule.Lesson) string {
	lines := []string{
		fmt.Sprintf("📅 %s · Пара %d", changeDatePrefix(c), c.Slot),
		l.Sbj,
	}
	if loc, ok := locationLine(*l); ok {
		lines = append(lines, "📍 "+loc)
	}
	return strings.Join(lines, "\n")
}

func formatModEntry(c Change) string {
	header := fmt.Sprintf("📅 Пара %d · %s", c.Slot, c.After.Sbj)
	if c.SemMode && !c.Date.IsZero() {
		date := weekdayRu[c.Date.Weekday()] + " " + formatDayRu(c.Date)
		header = fmt.Sprintf("📅 %s · Пара %d · %s", date, c.Slot, c.After.Sbj)
	}
	lines := append([]string{header}, modLines(c.Before, c.After)...)
	if len(lines) == 1 {
		return ""
	}
	return strings.Join(lines, "\n")
}

// locationLine returns the location text for a lesson: trimmed shortRooms
// joined by ", " (with underscore wrappers trimmed) take priority over the
// trimmed campus location. It mirrors schedule's lesson location handling.
func locationLine(l schedule.Lesson) (string, bool) {
	rooms := make([]string, 0, len(l.ShortRooms))
	for _, r := range l.ShortRooms {
		if r = strings.TrimSpace(r); r != "" {
			rooms = append(rooms, r)
		}
	}
	if len(rooms) > 0 {
		loc := strings.TrimSpace(strings.Trim(strings.Join(rooms, ", "), "_"))
		return loc, loc != ""
	}
	loc := strings.TrimSpace(l.Location)
	return loc, loc != ""
}

func changeDatePrefix(c Change) string {
	if c.SemMode {
		if c.Df != "" && c.Dt != "" && c.Df != c.Dt {
			return fmt.Sprintf("с %s по %s", c.Df, c.Dt)
		}
		d := c.Date
		if d.IsZero() {
			d = parseISODate(c.Df)
		}
		if d.IsZero() {
			d = parseISODate(c.Dt)
		}
		if d.IsZero() {
			return c.DayKey
		}
		return weekdayRu[d.Weekday()] + " " + formatDayRu(d)
	}
	d := c.Date
	if d.IsZero() {
		d = parseISODate(c.DayKey)
	}
	if d.IsZero() {
		return c.DayKey
	}
	return formatDayRu(d)
}

func formatDayRu(d time.Time) string {
	return fmt.Sprintf("%d %s", d.Day(), monthRu[int(d.Month())])
}

func modLines(before, after *schedule.Lesson) []string {
	var lines []string
	if before.Location != after.Location {
		lines = append(lines, fmt.Sprintf("место: %s → %s", before.Location, after.Location))
	}
	if before.Type != after.Type {
		lines = append(lines, fmt.Sprintf("тип: %s → %s", before.Type, after.Type))
	}
	if !slices.Equal(before.Teachers, after.Teachers) {
		lines = append(lines, fmt.Sprintf("преподаватель: %s → %s", strings.Join(before.Teachers, ", "), strings.Join(after.Teachers, ", ")))
	}
	if before.Sbj != after.Sbj {
		lines = append(lines, fmt.Sprintf("предмет: %s → %s", before.Sbj, after.Sbj))
	}
	if before.Df != after.Df || before.Dt != after.Dt {
		lines = append(lines,
			formatPeriodLine(before.Df, before.Dt),
			"⬇️",
			formatPeriodLine(after.Df, after.Dt),
		)
	}
	return lines
}

func formatPeriodLine(df, dt string) string {
	return fmt.Sprintf("%s – %s", formatDotDate(df), formatDotDate(dt))
}

func formatDotDate(s string) string {
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.Format("02.01.2006")
	}
	return s
}
