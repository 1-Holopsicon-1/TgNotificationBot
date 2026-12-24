package schedule

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// SessionActive reports whether now falls inside the session period of the
// session payload (Ses.IsSession and DateFrom <= now <= DateTo in Moscow
// time). A nil schedule, a non-session payload, or malformed/empty dates yield
// false.
func (s *Schedule) SessionActive(now time.Time) bool {
	if s == nil || !s.Ses.IsSession {
		return false
	}
	dayISO := now.In(moscow).Format(isoDateLayout)
	return inDateRange(dayISO, s.Ses.Group.DateFrom, s.Ses.Group.DateTo)
}

// SessionList resolves every dated entry of the session grid into concrete
// DayLessons with bell times, sorted by (date, slot). Malformed date keys,
// empty slots, non-numeric/out-of-range slots and unknown bell tables are
// skipped. A nil schedule or nil grid yields an empty (non-nil) slice.
func (s *Schedule) SessionList() []DayLesson {
	out := []DayLesson{}
	if s == nil {
		return out
	}

	for dateKey, slots := range s.Ses.Grid {
		if len(slots) == 0 {
			continue
		}
		date, ok := parseISODate(dateKey)
		if !ok {
			continue
		}
		day := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, moscow)
		out = append(out, resolveSlots(slots, day, s.Ses.Group.Evening, false)...)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Date.Equal(out[j].Date) {
			return out[i].Date.Before(out[j].Date)
		}
		return out[i].Slot < out[j].Slot
	})
	return out
}

// ruWeekdayShort lists short Russian weekday names indexed by time.Weekday.
var ruWeekdayShort = [...]string{
	"вс", "пн", "вт", "ср", "чт", "пт", "сб",
}

// ruMonthShort lists short Russian month names in the genitive case indexed
// by time.Month (index 0 is unused).
var ruMonthShort = [...]string{
	"", "янв", "фев", "мар", "апр", "мая", "июн",
	"июл", "авг", "сен", "окт", "ноя", "дек",
}

// formatSessionDayClassic renders "· 11 янв (пн):".
func formatSessionDayClassic(day time.Time) string {
	return fmt.Sprintf("· %d %s (%s):",
		day.Day(),
		ruMonthShort[day.Month()],
		ruWeekdayShort[day.Weekday()],
	)
}

// renderSessionLesson renders one compact lesson line:
// "  12:20–13:50 «Subject» (Type), Location" with an optional
// "   🔗 URL" line directly below.
func renderSessionLesson(l DayLesson) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  %s–%s «%s» (%s)",
		l.Start.In(moscow).Format("15:04"),
		l.End.In(moscow).Format("15:04"),
		l.Lesson.Sbj,
		l.Lesson.Type,
	)
	if loc := lessonLocationLine(l.Lesson); loc != "" {
		fmt.Fprintf(&b, ", %s", loc)
	}
	if url, has := l.Lesson.Link(); has {
		fmt.Fprintf(&b, "\n   🔗 %s", url)
	}
	return b.String()
}

// RenderSessionDetailed renders the whole session listing for a chat message:
// a header with the group title, then one section per date. Each section
// starts with "· 11 янв (пн):" followed by compact lesson lines separated by a
// blank line. Day sections are joined by the day divider with a blank line on
// each side. There is no trailing divider; an empty list renders
// "Сессия пуста 🌴" without dividers.
func RenderSessionDetailed(title string, ls []DayLesson) string {
	header := fmt.Sprintf("📅 Сессия %s", title)
	if len(ls) == 0 {
		return header + "\n\nСессия пуста 🌴"
	}

	days := make([]string, 0)
	for i := 0; i < len(ls); {
		day := ls[i].Date.In(moscow)
		dateKey := day.Format(isoDateLayout)
		j := i + 1
		for j < len(ls) && ls[j].Date.In(moscow).Format(isoDateLayout) == dateKey {
			j++
		}
		lessons := make([]string, 0, j-i)
		for _, l := range ls[i:j] {
			lessons = append(lessons, renderSessionLesson(l))
		}
		days = append(days, formatSessionDayClassic(day)+"\n"+strings.Join(lessons, "\n\n"))
		i = j
	}
	return header + "\n\n" + strings.Join(days, dayDivider)
}
