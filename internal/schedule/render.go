package schedule

import (
	"fmt"
	"strings"
	"time"
)

// ruWeekdayFull lists full Russian weekday names indexed by time.Weekday.
var ruWeekdayFull = [...]string{
	"Воскресенье", "Понедельник", "Вторник", "Среда", "Четверг", "Пятница", "Суббота",
}

// ruMonthFull lists full Russian month names in the genitive case indexed by
// time.Month (index 0 is unused).
var ruMonthFull = [...]string{
	"", "января", "февраля", "марта", "апреля", "мая", "июня",
	"июля", "августа", "сентября", "октября", "ноября", "декабря",
}

const dayDivider = "\n\n──────────────\n\n"

// formatDayFull renders the full Russian weekday, day, month and year:
// "Пятница, 25 декабря 2026".
func formatDayFull(day time.Time) string {
	return fmt.Sprintf("%s, %d %s %d",
		ruWeekdayFull[day.Weekday()],
		day.Day(),
		ruMonthFull[day.Month()],
		day.Year(),
	)
}

// formatSessionDay renders the full Russian weekday, day and month without
// the year: "Понедельник, 11 января".
func formatSessionDay(day time.Time) string {
	return fmt.Sprintf("%s, %d %s",
		ruWeekdayFull[day.Weekday()],
		day.Day(),
		ruMonthFull[day.Month()],
	)
}

// lessonLocationLine returns the location line text: trimmed shortRooms joined
// by ", " (with underscore wrappers trimmed from the joined string), otherwise
// the trimmed campus location, or "" when neither is present.
func lessonLocationLine(l Lesson) string {
	rooms := make([]string, 0, len(l.ShortRooms))
	for _, r := range l.ShortRooms {
		if r = strings.TrimSpace(r); r != "" {
			rooms = append(rooms, r)
		}
	}
	if len(rooms) > 0 {
		return strings.TrimSpace(strings.Trim(strings.Join(rooms, ", "), "_"))
	}
	return strings.TrimSpace(l.Location)
}

// renderLessonBlock renders one lesson block in plain text: time and slot,
// subject, optional teacher with type, optional location, optional link.
func renderLessonBlock(l DayLesson) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s–%s · %d пара\n%s\n",
		l.Start.In(moscow).Format("15:04"),
		l.End.In(moscow).Format("15:04"),
		l.Slot,
		l.Lesson.Sbj,
	)
	if len(l.Lesson.Teachers) > 0 && l.Lesson.Teachers[0] != "" {
		fmt.Fprintf(&b, "%s · %s\n", l.Lesson.Teachers[0], l.Lesson.Type)
	} else {
		fmt.Fprintf(&b, "%s\n", l.Lesson.Type)
	}
	if loc := lessonLocationLine(l.Lesson); loc != "" {
		fmt.Fprintf(&b, "📍 %s\n", loc)
	}
	if url, has := l.Lesson.Link(); has {
		fmt.Fprintf(&b, "🔗 %s", url)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// renderLessonBlocks joins lesson blocks with a blank line, placing no
// separator before the first or after the last block.
func renderLessonBlocks(ls []DayLesson) string {
	blocks := make([]string, len(ls))
	for i, l := range ls {
		blocks[i] = renderLessonBlock(l)
	}
	return strings.Join(blocks, "\n\n")
}

// RenderDaySection renders one day section for the /week listing: the full
// Russian weekday and date, a blank line, then lesson blocks (or "Пар нет 🌴"
// when there are no lessons). It carries no group title.
func RenderDaySection(d time.Time, ls []DayLesson) string {
	day := d.In(moscow)
	header := formatDayFull(day) + "\n\n"
	if len(ls) == 0 {
		return header + "Пар нет 🌴"
	}
	return header + renderLessonBlocks(ls)
}

// RenderDayDetailed renders the day's lessons for a chat message: a header
// with the group title, the full Russian weekday and date, then one block per
// lesson separated by dividers, or "Пар нет 🌴" when there are no lessons.
func RenderDayDetailed(title string, d time.Time, ls []DayLesson) string {
	day := d.In(moscow)
	var b strings.Builder
	fmt.Fprintf(&b, "📅 Расписание %s\n%s\n\n", title, formatDayFull(day))
	if len(ls) == 0 {
		b.WriteString("Пар нет 🌴")
		return b.String()
	}
	b.WriteString(renderLessonBlocks(ls))
	return b.String()
}
