package schedule

import (
	"strings"
	"testing"
	"time"
)

const lessonSeparator = "\n\n"

func renderDayLesson(day time.Time, slot int, start, end time.Time, l Lesson) DayLesson {
	return DayLesson{Date: day, Slot: slot, Start: start, End: end, Lesson: l}
}

func TestRenderDayDetailedFixtureSessionDay(t *testing.T) {
	sched := fixtureSchedule(t)
	day := time.Date(2027, 1, 11, 0, 0, 0, 0, mskTestZone)
	ls := sched.LessonsOn(day)
	if len(ls) != 1 {
		t.Fatalf("LessonsOn(2027-01-11) len = %d, want 1", len(ls))
	}

	got := RenderDayDetailed("241-337", day, ls)
	want := "📅 Расписание 241-337\n" +
		"Понедельник, 11 января 2027\n" +
		"\n" +
		"12:20–13:50 · 3 пара\n" +
		"Проектная деятельность\n" +
		"Зачет\n" +
		"📍 СДО (LMS)\n" +
		"🔗 https://online.mospolytech.ru/"
	if got != want {
		t.Errorf("RenderDayDetailed() =\n%s\nwant:\n%s", got, want)
	}
	if strings.HasSuffix(got, "──────────────") || strings.HasSuffix(got, dayDivider) {
		t.Errorf("RenderDayDetailed() = %q, has trailing divider", got)
	}
	if gotCount := strings.Count(got, "──────────────"); gotCount != 0 {
		t.Errorf("dividers = %d, want 0 inside a day", gotCount)
	}
}

func TestRenderDayDetailedSemesterFridayBlocksAndDividers(t *testing.T) {
	sched := fixtureSchedule(t)
	day := time.Date(2026, 12, 18, 0, 0, 0, 0, mskTestZone)
	ls := sched.LessonsOn(day)
	if len(ls) != 3 {
		t.Fatalf("LessonsOn(2026-12-18) len = %d, want 3", len(ls))
	}

	got := RenderDayDetailed("241-337", day, ls)
	want := "📅 Расписание 241-337\n" +
		"Пятница, 18 декабря 2026\n" +
		"\n" +
		"12:20–13:50 · 3 пара\n" +
		"Стратегии разработки игровых проектов\n" +
		"Даниелян Вивьен Арменовна · Практика\n" +
		"📍 Пр ВЦ 2 (2554)" +
		lessonSeparator +
		"14:30–16:00 · 4 пара\n" +
		"Методология DevOps\n" +
		"Ганичев Александр Александрович · Лаб. работа\n" +
		"📍 Пр2559" +
		lessonSeparator +
		"16:10–17:40 · 5 пара\n" +
		"Сети и телекоммуникации\n" +
		"Вакансия_ИиИТ 8 (партнер) · Лаб. работа\n" +
		"📍 Пр2557"
	if got != want {
		t.Errorf("RenderDayDetailed() =\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "──────────────") {
		t.Errorf("RenderDayDetailed() = %q, must not contain dividers inside a day", got)
	}
	if strings.HasSuffix(got, "──────────────") || strings.HasSuffix(got, dayDivider) {
		t.Errorf("RenderDayDetailed() = %q, has trailing divider", got)
	}
}

func TestRenderDayDetailedTeacherLine(t *testing.T) {
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, mskTestZone)
	base := DayLesson{
		Date:  day,
		Slot:  3,
		Start: time.Date(2026, 12, 25, 12, 20, 0, 0, mskTestZone),
		End:   time.Date(2026, 12, 25, 13, 50, 0, 0, mskTestZone),
		Lesson: Lesson{
			Sbj:      "Стратегии разработки игровых проектов",
			Type:     "Лабораторная работа",
			Location: "ПК 31-01",
		},
	}

	withTeachers := base
	withTeachers.Lesson.Teachers = []string{"Прянишникова", "Иванов"}
	if got := RenderDayDetailed("241-337", day, []DayLesson{withTeachers}); !strings.Contains(got, "\nПрянишникова · Лабораторная работа\n") {
		t.Errorf("teacher line with teachers = %q, want first teacher joined with type", got)
	}

	withoutTeachers := base
	withoutTeachers.Lesson.Teachers = nil
	got := RenderDayDetailed("241-337", day, []DayLesson{withoutTeachers})
	if !strings.Contains(got, "\nЛабораторная работа\n") {
		t.Errorf("teacher line without teachers = %q, want type only", got)
	}
	if strings.Contains(got, "Прянишникова") {
		t.Errorf("teacher line without teachers = %q, must not contain teacher", got)
	}
}

func TestRenderDayDetailedOmitsEmptyLocation(t *testing.T) {
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, mskTestZone)
	ls := []DayLesson{renderDayLesson(day, 3,
		time.Date(2026, 12, 25, 12, 20, 0, 0, mskTestZone),
		time.Date(2026, 12, 25, 13, 50, 0, 0, mskTestZone),
		Lesson{Sbj: "Без места", Type: "Практика"})}

	got := RenderDayDetailed("241-337", day, ls)
	if strings.Contains(got, "📍") {
		t.Errorf("RenderDayDetailed() = %q, must not contain location line for empty location", got)
	}
	want := "📅 Расписание 241-337\n" +
		"Пятница, 25 декабря 2026\n" +
		"\n" +
		"12:20–13:50 · 3 пара\n" +
		"Без места\n" +
		"Практика"
	if got != want {
		t.Errorf("RenderDayDetailed() =\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderDayDetailedLocationLine(t *testing.T) {
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, mskTestZone)
	base := func(l Lesson) DayLesson {
		return renderDayLesson(day, 3,
			time.Date(2026, 12, 25, 12, 20, 0, 0, mskTestZone),
			time.Date(2026, 12, 25, 13, 50, 0, 0, mskTestZone),
			l)
	}

	cases := []struct {
		name         string
		lesson       Lesson
		wantLine     string
		absentSubstr []string
	}{
		{
			name:         "single_room_replaces_campus",
			lesson:       Lesson{Sbj: "S", Type: "Практика", Location: "Прянишникова", ShortRooms: []string{"Пр2507"}},
			wantLine:     "\n📍 Пр2507",
			absentSubstr: []string{"📍 Прянишникова"},
		},
		{
			name:         "multiple_rooms_joined",
			lesson:       Lesson{Sbj: "S", Type: "Практика", Location: "Михалковская ", ShortRooms: []string{"Пр2817 а", "Пр1424", "Пр1429"}},
			wantLine:     "\n📍 Пр2817 а, Пр1424, Пр1429",
			absentSubstr: []string{"📍 Михалковская"},
		},
		{
			name:         "trimmed_underscore_wrapped_room",
			lesson:       Lesson{Sbj: "S", Type: "Практика", Location: "Михалковская ", ShortRooms: []string{"_Спорт.зал._"}},
			wantLine:     "\n📍 Спорт.зал.",
			absentSubstr: []string{"📍 Михалковская", "_"},
		},
		{
			name:         "webinar_falls_back_to_location",
			lesson:       Lesson{Sbj: "S", Type: "Зачет", Location: "Webinar"},
			wantLine:     "\n📍 Webinar",
			absentSubstr: nil,
		},
		{
			name:         "both_empty_has_no_location_line",
			lesson:       Lesson{Sbj: "S", Type: "Зачет"},
			wantLine:     "",
			absentSubstr: []string{"📍"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RenderDayDetailed("241-337", day, []DayLesson{base(tc.lesson)})
			if tc.wantLine != "" && !strings.Contains(got, tc.wantLine) {
				t.Errorf("RenderDayDetailed() = %q, want location line %q", got, tc.wantLine)
			}
			for _, absent := range tc.absentSubstr {
				if strings.Contains(got, absent) {
					t.Errorf("RenderDayDetailed() = %q, must not contain %q", got, absent)
				}
			}
		})
	}
}

func TestRenderDayDetailedLocationTrimsWhitespaceAndKeepsLinkAfter(t *testing.T) {
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, mskTestZone)
	ls := []DayLesson{renderDayLesson(day, 3,
		time.Date(2026, 12, 25, 12, 20, 0, 0, mskTestZone),
		time.Date(2026, 12, 25, 13, 50, 0, 0, mskTestZone),
		Lesson{
			Sbj:        "S",
			Type:       "Практика",
			Location:   "Прянишникова",
			ShortRooms: []string{" Пр2507 "},
			ELink:      strPtr("https://x"),
		})}

	got := RenderDayDetailed("241-337", day, ls)
	if !strings.Contains(got, "\n📍 Пр2507\n🔗 https://x") {
		t.Errorf("RenderDayDetailed() = %q, want link line directly after room location", got)
	}
	if strings.Contains(got, "Прянишникова") {
		t.Errorf("RenderDayDetailed() = %q, must not contain campus when rooms exist", got)
	}

	trimmed := []DayLesson{renderDayLesson(day, 4,
		time.Date(2026, 12, 25, 14, 30, 0, 0, mskTestZone),
		time.Date(2026, 12, 25, 16, 0, 0, 0, mskTestZone),
		Lesson{
			Sbj:      "S2",
			Type:     "Практика",
			Location: "Михалковская ",
			ELink:    strPtr("https://y"),
		})}
	got = RenderDayDetailed("241-337", day, trimmed)
	if !strings.Contains(got, "\n📍 Михалковская\n🔗 https://y") {
		t.Errorf("RenderDayDetailed() = %q, want trimmed campus location with link after", got)
	}
}

func TestRenderDayDetailedFixtureShortRoomsRegression(t *testing.T) {
	sched := fixtureSchedule(t)
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, mskTestZone)
	// Fixture semester weekday "2" slot 5 carries two lessons with shortRooms
	// Пр2507 and Пр2502.
	ls := resolveSlots(map[string][]Lesson{"5": sched.Sem.Grid["2"]["5"]}, day, sched.Sem.Group.Evening, false)
	if len(ls) != 2 {
		t.Fatalf("fixture slot 5 lessons = %d, want 2", len(ls))
	}

	got := RenderDayDetailed("241-337", day, ls)
	if !strings.Contains(got, "📍 Пр2507") {
		t.Errorf("RenderDayDetailed() = %q, want 📍 Пр2507", got)
	}
	if !strings.Contains(got, "📍 Пр2502") {
		t.Errorf("RenderDayDetailed() = %q, want 📍 Пр2502", got)
	}
	if strings.Contains(got, "Прянишникова") {
		t.Errorf("RenderDayDetailed() = %q, must not contain campus", got)
	}
}

func TestRenderDayDetailedLinkLine(t *testing.T) {
	day := time.Date(2027, 1, 11, 0, 0, 0, 0, mskTestZone)
	ls := []DayLesson{
		renderDayLesson(day, 3,
			time.Date(2027, 1, 11, 12, 20, 0, 0, mskTestZone),
			time.Date(2027, 1, 11, 13, 50, 0, 0, mskTestZone),
			Lesson{Sbj: "Вебинар", Location: "Webinar", Type: "Зачет", ELink: strPtr("https://x")}),
		renderDayLesson(day, 4,
			time.Date(2027, 1, 11, 14, 30, 0, 0, mskTestZone),
			time.Date(2027, 1, 11, 16, 0, 0, 0, mskTestZone),
			Lesson{
				Sbj:        "Практика",
				Location:   "Прянишникова",
				Type:       "Практика",
				Auditories: []Auditory{{Title: `<a href="https://y">link</a>`}},
			}),
	}

	got := RenderDayDetailed("241-337", day, ls)
	want := "📅 Расписание 241-337\n" +
		"Понедельник, 11 января 2027\n" +
		"\n" +
		"12:20–13:50 · 3 пара\n" +
		"Вебинар\n" +
		"Зачет\n" +
		"📍 Webinar\n" +
		"🔗 https://x" +
		lessonSeparator +
		"14:30–16:00 · 4 пара\n" +
		"Практика\n" +
		"Практика\n" +
		"📍 Прянишникова\n" +
		"🔗 https://y"
	if got != want {
		t.Errorf("RenderDayDetailed() =\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(got, "📍 Webinar\n🔗 https://x") {
		t.Errorf("RenderDayDetailed() = %q, want link line directly after location", got)
	}
}

func TestRenderDayDetailedLinkFromAuditoryTitle(t *testing.T) {
	day := time.Date(2027, 1, 11, 0, 0, 0, 0, mskTestZone)
	ls := []DayLesson{{
		Date:  day,
		Slot:  3,
		Start: time.Date(2027, 1, 11, 12, 20, 0, 0, mskTestZone),
		End:   time.Date(2027, 1, 11, 13, 50, 0, 0, mskTestZone),
		Lesson: Lesson{
			Sbj:      "Проектная деятельность",
			Location: "СДО (LMS)",
			Type:     "Зачет",
			Auditories: []Auditory{
				{Title: `<a href="https://x">📷 Webinar</a>`},
			},
		},
	}}

	got := RenderDayDetailed("241-337", day, ls)
	want := "📅 Расписание 241-337\n" +
		"Понедельник, 11 января 2027\n" +
		"\n" +
		"12:20–13:50 · 3 пара\n" +
		"Проектная деятельность\n" +
		"Зачет\n" +
		"📍 СДО (LMS)\n" +
		"🔗 https://x"
	if got != want {
		t.Errorf("RenderDayDetailed() =\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderDayDetailedEmpty(t *testing.T) {
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, mskTestZone)
	want := "📅 Расписание 241-337\n" +
		"Пятница, 25 декабря 2026\n" +
		"\n" +
		"Пар нет 🌴"

	for name, ls := range map[string][]DayLesson{
		"nil":   nil,
		"empty": {},
	} {
		t.Run(name, func(t *testing.T) {
			got := RenderDayDetailed("241-337", day, ls)
			if got != want {
				t.Errorf("RenderDayDetailed() = %q, want %q", got, want)
			}
			if !strings.Contains(got, "Пар нет 🌴") {
				t.Errorf("RenderDayDetailed() = %q, want it to contain %q", got, "Пар нет 🌴")
			}
			if strings.Contains(got, "──────────────") {
				t.Errorf("RenderDayDetailed() = %q, must not contain divider when empty", got)
			}
		})
	}
}

func TestRenderDayDetailedWeekdaysAndMonths(t *testing.T) {
	weekdays := []struct {
		day  time.Time
		want string
	}{
		{time.Date(2027, 1, 11, 0, 0, 0, 0, mskTestZone), "Понедельник, 11 января 2027"},
		{time.Date(2027, 1, 12, 0, 0, 0, 0, mskTestZone), "Вторник, 12 января 2027"},
		{time.Date(2027, 1, 13, 0, 0, 0, 0, mskTestZone), "Среда, 13 января 2027"},
		{time.Date(2027, 1, 14, 0, 0, 0, 0, mskTestZone), "Четверг, 14 января 2027"},
		{time.Date(2027, 1, 15, 0, 0, 0, 0, mskTestZone), "Пятница, 15 января 2027"},
		{time.Date(2027, 1, 16, 0, 0, 0, 0, mskTestZone), "Суббота, 16 января 2027"},
		{time.Date(2027, 1, 17, 0, 0, 0, 0, mskTestZone), "Воскресенье, 17 января 2027"},
	}
	for _, tc := range weekdays {
		lines := strings.SplitN(RenderDayDetailed("g", tc.day, nil), "\n", 3)
		if len(lines) < 2 || lines[1] != tc.want {
			t.Errorf("date line for %s = %q, want %q", tc.day.Format("2006-01-02"), lines[1], tc.want)
		}
	}

	months := []struct {
		month time.Month
		want  string
	}{
		{time.January, "2 января 2027"},
		{time.February, "2 февраля 2027"},
		{time.March, "2 марта 2027"},
		{time.April, "2 апреля 2027"},
		{time.May, "2 мая 2027"},
		{time.June, "2 июня 2027"},
		{time.July, "2 июля 2027"},
		{time.August, "2 августа 2027"},
		{time.September, "2 сентября 2027"},
		{time.October, "2 октября 2027"},
		{time.November, "2 ноября 2027"},
		{time.December, "2 декабря 2027"},
	}
	for _, tc := range months {
		day := time.Date(2027, tc.month, 2, 0, 0, 0, 0, mskTestZone)
		lines := strings.SplitN(RenderDayDetailed("g", day, nil), "\n", 3)
		if len(lines) < 2 || !strings.HasSuffix(lines[1], ", "+tc.want) {
			t.Errorf("month %v date line = %q, want suffix %q", tc.month, lines[1], ", "+tc.want)
		}
	}
}

func TestRenderDayDetailedConvertsDateAndTimesToMoscow(t *testing.T) {
	// 2027-01-10 21:30 UTC is 2027-01-11 00:30 MSK.
	day := time.Date(2027, 1, 10, 21, 30, 0, 0, time.UTC)
	ls := []DayLesson{{
		Date:  day,
		Slot:  3,
		Start: time.Date(2027, 1, 11, 9, 20, 0, 0, time.UTC), // 12:20 MSK
		End:   time.Date(2027, 1, 11, 10, 50, 0, 0, time.UTC),
		Lesson: Lesson{
			Sbj:      "Проектная деятельность",
			Location: "СДО (LMS)",
			Type:     "Зачет",
		},
	}}

	got := RenderDayDetailed("241-337", day, ls)
	want := "📅 Расписание 241-337\n" +
		"Понедельник, 11 января 2027\n" +
		"\n" +
		"12:20–13:50 · 3 пара\n" +
		"Проектная деятельность\n" +
		"Зачет\n" +
		"📍 СДО (LMS)"
	if got != want {
		t.Errorf("RenderDayDetailed() =\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderDaySection(t *testing.T) {
	day := time.Date(2027, 1, 11, 0, 0, 0, 0, mskTestZone)
	ls := []DayLesson{renderDayLesson(day, 3,
		time.Date(2027, 1, 11, 12, 20, 0, 0, mskTestZone),
		time.Date(2027, 1, 11, 13, 50, 0, 0, mskTestZone),
		Lesson{Sbj: "Проектная деятельность", Type: "Зачет", Location: "СДО (LMS)"})}

	got := RenderDaySection(day, ls)
	want := "Понедельник, 11 января 2027\n\n" +
		"12:20–13:50 · 3 пара\n" +
		"Проектная деятельность\n" +
		"Зачет\n" +
		"📍 СДО (LMS)"
	if got != want {
		t.Errorf("RenderDaySection() =\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "📅 Расписание") {
		t.Errorf("RenderDaySection() = %q, must not contain group title", got)
	}
	if strings.Contains(got, "──────────────") {
		t.Errorf("RenderDaySection() = %q, must not contain divider", got)
	}

	t.Run("empty", func(t *testing.T) {
		want := "Пятница, 25 декабря 2026\n\nПар нет 🌴"
		for name, ls := range map[string][]DayLesson{"nil": nil, "empty": {}} {
			got := RenderDaySection(time.Date(2026, 12, 25, 0, 0, 0, 0, mskTestZone), ls)
			if got != want {
				t.Errorf("RenderDaySection(%s) = %q, want %q", name, got, want)
			}
		}
	})
}

func TestRenderSessionDetailedGroupingOrderAndEmpty(t *testing.T) {
	mon := time.Date(2027, 1, 11, 0, 0, 0, 0, mskTestZone)
	tue := time.Date(2027, 1, 12, 0, 0, 0, 0, mskTestZone)
	ls := []DayLesson{
		renderDayLesson(mon, 3,
			time.Date(2027, 1, 11, 12, 20, 0, 0, mskTestZone),
			time.Date(2027, 1, 11, 13, 50, 0, 0, mskTestZone),
			Lesson{
				Sbj:      "Проектная деятельность",
				Type:     "Зачет",
				Location: "СДО (LMS)",
				Auditories: []Auditory{
					{Title: `<a href="https://online.mospolytech.ru/">🏠 СДО (LMS)</a>`},
				},
			}),
		renderDayLesson(mon, 4,
			time.Date(2027, 1, 11, 14, 30, 0, 0, mskTestZone),
			time.Date(2027, 1, 11, 16, 0, 0, 0, mskTestZone),
			Lesson{Sbj: "Вторая пара", Type: "Практика", Location: "ПК 31-01"}),
		renderDayLesson(tue, 2,
			time.Date(2027, 1, 12, 10, 40, 0, 0, mskTestZone),
			time.Date(2027, 1, 12, 12, 10, 0, 0, mskTestZone),
			Lesson{Sbj: "Цифровые методы обработки информации", Type: "Экзамен", Location: "Webinar"}),
	}

	got := RenderSessionDetailed("241-337", ls)
	want := "📅 Сессия 241-337\n" +
		"\n" +
		"· 11 янв (пн):\n" +
		"  12:20–13:50 «Проектная деятельность» (Зачет), СДО (LMS)\n" +
		"   🔗 https://online.mospolytech.ru/" +
		lessonSeparator +
		"  14:30–16:00 «Вторая пара» (Практика), ПК 31-01" +
		dayDivider +
		"· 12 янв (вт):\n" +
		"  10:40–12:10 «Цифровые методы обработки информации» (Экзамен), Webinar"
	if got != want {
		t.Errorf("RenderSessionDetailed() =\n%s\nwant:\n%s", got, want)
	}
	if strings.HasSuffix(got, "──────────────") {
		t.Errorf("RenderSessionDetailed() = %q, has trailing divider", got)
	}

	t.Run("empty", func(t *testing.T) {
		want := "📅 Сессия 241-337\n\nСессия пуста 🌴"
		for name, ls := range map[string][]DayLesson{"nil": nil, "empty": {}} {
			got := RenderSessionDetailed("241-337", ls)
			if got != want {
				t.Errorf("RenderSessionDetailed(%s) = %q, want %q", name, got, want)
			}
			if strings.Contains(got, "──────────────") {
				t.Errorf("RenderSessionDetailed(%s) = %q, must not contain dividers when empty", name, got)
			}
		}
	})
}

func TestRenderSessionDetailedFixture(t *testing.T) {
	sched := fixtureSchedule(t)
	ls := sched.SessionList()
	if len(ls) != 19 {
		t.Fatalf("SessionList() len = %d, want 19", len(ls))
	}

	got := RenderSessionDetailed("241-337", ls)
	wantFirstTwoDays := "📅 Сессия 241-337\n" +
		"\n" +
		"· 11 янв (пн):\n" +
		"  12:20–13:50 «Проектная деятельность» (Зачет), СДО (LMS)\n" +
		"   🔗 https://online.mospolytech.ru/" +
		dayDivider +
		"· 12 янв (вт):\n" +
		"  12:20–13:50 «Цифровые методы обработки информации» (Зачет), Webinar" +
		lessonSeparator +
		"  14:30–16:00 «Цифровые методы обработки информации» (Зачет), СДО (LMS)\n" +
		"   🔗 https://online.mospolytech.ru/"
	if !strings.HasPrefix(got, wantFirstTwoDays) {
		t.Errorf("RenderSessionDetailed() = %q,\nwant prefix %q", got, wantFirstTwoDays)
	}
	if !strings.HasPrefix(got, wantFirstTwoDays+dayDivider+"· 13 янв (ср):\n") {
		t.Errorf("RenderSessionDetailed() = %q, want divider then 13 янв day header after first two days", got)
	}
	if strings.Contains(got, "🔗 \n") {
		t.Errorf("RenderSessionDetailed() = %q, contains empty link line", got)
	}
	if strings.HasPrefix(got, "📅 Сессия 241-337"+dayDivider) {
		t.Errorf("RenderSessionDetailed() = %q, must not use divider after session header", got)
	}
	if strings.HasSuffix(got, "──────────────") || strings.HasSuffix(got, dayDivider) {
		t.Errorf("RenderSessionDetailed() = %q, must not have a divider after the last block", got)
	}
	// 10 lesson-bearing days => 9 dividers between days only.
	if gotCount, wantCount := strings.Count(got, dayDivider), 9; gotCount != wantCount {
		t.Errorf("RenderSessionDetailed() dividers = %d, want %d", gotCount, wantCount)
	}
	if strings.Contains(got, "━━━━") {
		t.Errorf("RenderSessionDetailed() = %q, must not contain the old heavy divider glyph", got)
	}
}

func TestRenderSessionDetailedDividersBetweenDaysOnly(t *testing.T) {
	sched := fixtureSchedule(t)
	got := RenderSessionDetailed("241-337", sched.SessionList())
	// (a) Session header is followed by a blank line, not a divider.
	if !strings.Contains(got, "📅 Сессия 241-337"+lessonSeparator+"· 11 янв (пн):\n") {
		t.Errorf("RenderSessionDetailed() = %q, want blank line after session header", got)
	}
	if strings.Contains(got, "📅 Сессия 241-337"+dayDivider+"· 11 янв") {
		t.Errorf("RenderSessionDetailed() = %q, must not use divider after session header", got)
	}
	// (b) Divider between the last lesson block of day N and next day header.
	if !strings.Contains(got, "🔗 https://online.mospolytech.ru/"+dayDivider+"· 13 янв (ср):\n") {
		t.Errorf("RenderSessionDetailed() = %q, want divider between day 2 and 13 янв header", got)
	}
	if !strings.Contains(got, "(Зачет), Webinar"+dayDivider+"· 16 янв (сб):\n") {
		t.Errorf("RenderSessionDetailed() = %q, want divider between Webinar block and 16 янв header", got)
	}
	// (c) Inside a day, lesson blocks are separated by a blank line only.
	if !strings.Contains(got, "(Зачет), Webinar"+lessonSeparator+"  14:30–16:00 «Цифровые методы обработки информации»") {
		t.Errorf("RenderSessionDetailed() = %q, want blank line between lessons inside a day", got)
	}
	// (d) No divider after the last lesson block of the last day.
	if strings.HasSuffix(got, "──────────────") || strings.HasSuffix(got, dayDivider) {
		t.Errorf("RenderSessionDetailed() = %q, must not have trailing divider", got)
	}
	// (e) Every divider sits immediately before a day header (never inside a
	// day before a lesson block).
	parts := strings.Split(got, dayDivider)
	if len(parts) != 10 {
		t.Fatalf("RenderSessionDetailed() day-divider parts = %d, want 10 (9 dividers, 10 days)", len(parts))
	}
	for i := 1; i < len(parts); i++ {
		if !strings.HasPrefix(parts[i], "· ") || !strings.Contains(parts[i][:min(30, len(parts[i]))], ":\n") {
			t.Errorf("divider %d is not followed by a day header: %q", i, parts[i][:min(40, len(parts[i]))])
		}
	}
}

func TestRenderSessionDetailedLessonFormatAndLocation(t *testing.T) {
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, mskTestZone)
	ls := []DayLesson{
		renderDayLesson(day, 3,
			time.Date(2026, 12, 25, 12, 20, 0, 0, mskTestZone),
			time.Date(2026, 12, 25, 13, 50, 0, 0, mskTestZone),
			Lesson{
				Sbj:        "Проектная <деятельность> & Co",
				Type:       "Зачет",
				Location:   "Прянишникова",
				ShortRooms: []string{"_Спорт.зал._"},
				ELink:      strPtr("https://x"),
			}),
		renderDayLesson(day, 4,
			time.Date(2026, 12, 25, 14, 30, 0, 0, mskTestZone),
			time.Date(2026, 12, 25, 16, 0, 0, 0, mskTestZone),
			Lesson{Sbj: "Без места", Type: "Практика", Location: "  "}),
	}

	got := RenderSessionDetailed("241-337", ls)
	want := "📅 Сессия 241-337\n" +
		"\n" +
		"· 25 дек (пт):\n" +
		"  12:20–13:50 «Проектная <деятельность> & Co» (Зачет), Спорт.зал.\n" +
		"   🔗 https://x" +
		lessonSeparator +
		"  14:30–16:00 «Без места» (Практика)"
	if got != want {
		t.Errorf("RenderSessionDetailed() =\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "Прянишникова") {
		t.Errorf("RenderSessionDetailed() = %q, must not contain campus when shortRooms exist", got)
	}
	if strings.Contains(got, "&lt;") || strings.Contains(got, "&amp;") {
		t.Errorf("RenderSessionDetailed() = %q, must render plain text without HTML escaping", got)
	}
}

func TestDayDividerGlyph(t *testing.T) {
	if want := "\n\n" + strings.Repeat("─", 14) + "\n\n"; dayDivider != want {
		t.Errorf("dayDivider = %q, want %q (U+2500 ×14)", dayDivider, want)
	}
	if strings.Contains(dayDivider, "━") {
		t.Errorf("dayDivider = %q, must not use heavy ━ glyph", dayDivider)
	}
}
