package schedule

import (
	"encoding/json"
	"testing"
	"time"
)

func mustSchedule(t *testing.T, sem, ses []byte) *Schedule {
	t.Helper()
	sched, err := Parse("241-337", sem, ses)
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	if sched == nil {
		t.Fatal("Parse() = nil, want non-nil schedule")
	}
	return sched
}

func fixtureSchedule(t *testing.T) *Schedule {
	t.Helper()
	return mustSchedule(t, loadFixture(t, "semester.json"), loadFixture(t, "session.json"))
}

func mutateSessionGroup(t *testing.T, ses []byte, mutate func(group map[string]any)) []byte {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal(ses, &obj); err != nil {
		t.Fatalf("decode session fixture: %v", err)
	}
	group, ok := obj["group"].(map[string]any)
	if !ok {
		t.Fatal("session fixture has no group object")
	}
	mutate(group)
	out, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("re-encode session fixture: %v", err)
	}
	return out
}

func subjects(ls []DayLesson) []string {
	out := make([]string, 0, len(ls))
	for _, l := range ls {
		out = append(out, l.Lesson.Sbj)
	}
	return out
}

func TestLessonsOnSessionDay(t *testing.T) {
	sched := fixtureSchedule(t)
	day := time.Date(2027, 1, 11, 0, 0, 0, 0, mskTestZone)

	got := sched.LessonsOn(day)
	if len(got) != 1 {
		t.Fatalf("LessonsOn(2027-01-11) returned %d lessons (%v), want 1", len(got), subjects(got))
	}
	l := got[0]
	if l.Slot != 3 {
		t.Errorf("Slot = %d, want 3", l.Slot)
	}
	if l.Lesson.Sbj != "Проектная деятельность" {
		t.Errorf("Sbj = %q, want %q", l.Lesson.Sbj, "Проектная деятельность")
	}
	if l.Lesson.Type != "Зачет" {
		t.Errorf("Type = %q, want %q (session grid, not semester)", l.Lesson.Type, "Зачет")
	}
	if l.Lesson.Location != "СДО (LMS)" {
		t.Errorf("Location = %q, want %q", l.Lesson.Location, "СДО (LMS)")
	}

	wantStart := time.Date(2027, 1, 11, 12, 20, 0, 0, mskTestZone)
	wantEnd := time.Date(2027, 1, 11, 13, 50, 0, 0, mskTestZone)
	if !l.Start.Equal(wantStart) {
		t.Errorf("Start = %v, want %v", l.Start, wantStart)
	}
	if !l.End.Equal(wantEnd) {
		t.Errorf("End = %v, want %v", l.End, wantEnd)
	}
	if got, want := l.Start.In(mskTestZone).Format("15:04"), "12:20"; got != want {
		t.Errorf("Start MSK wall clock = %s, want %s", got, want)
	}
	if _, offset := l.Start.Zone(); offset != 3*60*60 {
		t.Errorf("Start zone offset = %ds, want MSK (+10800s)", offset)
	}
	if got := l.Date.Format("2006-01-02"); got != "2027-01-11" {
		t.Errorf("Date = %s, want 2027-01-11", got)
	}
}

func TestLessonsOnSemesterFriday(t *testing.T) {
	sched := fixtureSchedule(t)
	day := time.Date(2026, 12, 18, 0, 0, 0, 0, mskTestZone)

	got := sched.LessonsOn(day)
	// From testdata/semester.json, Friday (grid "5") on 2026-12-18:
	//   slot 3: Стратегии... (2026-11-02..2027-01-03) applies
	//   slot 4: Методология DevOps, п/г 1 (..2026-10-15) expired;
	//           Методология DevOps (2026-10-16..2027-01-03) applies
	//   slot 5: Сети и телекоммуникации (..2026-12-01) expired;
	//           Сети и телекоммуникации (2026-12-03..2027-01-03) applies
	want := []struct {
		slot          int
		sbj, df       string
		start, end    string
		location, typ string
	}{
		{3, "Стратегии разработки игровых проектов", "2026-11-02", "12:20", "13:50", "Прянишникова", "Практика"},
		{4, "Методология DevOps", "2026-10-16", "14:30", "16:00", "Прянишникова", "Лаб. работа"},
		{5, "Сети и телекоммуникации", "2026-12-03", "16:10", "17:40", "Прянишникова", "Лаб. работа"},
	}
	if len(got) != len(want) {
		t.Fatalf("LessonsOn(2026-12-18) returned %d lessons (%v), want %d", len(got), subjects(got), len(want))
	}
	for i, w := range want {
		l := got[i]
		if l.Slot != w.slot {
			t.Errorf("lesson %d: Slot = %d, want %d", i, l.Slot, w.slot)
		}
		if l.Lesson.Sbj != w.sbj {
			t.Errorf("lesson %d: Sbj = %q, want %q", i, l.Lesson.Sbj, w.sbj)
		}
		if l.Lesson.Df != w.df {
			t.Errorf("lesson %d: Df = %q, want %q (wrong range variant)", i, l.Lesson.Df, w.df)
		}
		if got, want := l.Start.In(mskTestZone).Format("15:04"), w.start; got != want {
			t.Errorf("lesson %d: Start = %s, want %s", i, got, want)
		}
		if got, want := l.End.In(mskTestZone).Format("15:04"), w.end; got != want {
			t.Errorf("lesson %d: End = %s, want %s", i, got, want)
		}
		if l.Lesson.Location != w.location {
			t.Errorf("lesson %d: Location = %q, want %q", i, l.Lesson.Location, w.location)
		}
		if l.Lesson.Type != w.typ {
			t.Errorf("lesson %d: Type = %q, want %q", i, l.Lesson.Type, w.typ)
		}
		if got := l.Date.Format("2006-01-02"); got != "2026-12-18" {
			t.Errorf("lesson %d: Date = %s, want 2026-12-18", i, got)
		}
	}
}

// TestLessonsOnSemesterFriday20261225 documents that the committed fixture has
// active lessons on Friday 2026-12-25 (all three ranges cover that date);
// the date is NOT empty under the spec rule df <= d <= dt.
func TestLessonsOnSemesterFriday20261225(t *testing.T) {
	sched := fixtureSchedule(t)
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, mskTestZone)

	got := sched.LessonsOn(day)
	if len(got) != 3 {
		t.Fatalf("LessonsOn(2026-12-25) returned %d lessons (%v), want 3 from fixture ranges", len(got), subjects(got))
	}
	for _, l := range got {
		if l.Date.Format("2006-01-02") != "2026-12-25" {
			t.Errorf("Date = %s, want 2026-12-25", l.Date.Format("2006-01-02"))
		}
	}
}

func TestLessonsOnEmptyDays(t *testing.T) {
	sched := fixtureSchedule(t)
	cases := []struct {
		name string
		day  time.Time
	}{
		{name: "sunday in semester", day: time.Date(2026, 12, 27, 0, 0, 0, 0, mskTestZone)},
		{name: "outside both periods", day: time.Date(2026, 7, 15, 0, 0, 0, 0, mskTestZone)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sched.LessonsOn(tc.day)
			if got == nil {
				t.Fatal("LessonsOn() = nil, want non-nil empty slice")
			}
			if len(got) != 0 {
				t.Errorf("LessonsOn(%s) = %v, want empty", tc.day.Format("2006-01-02"), subjects(got))
			}
		})
	}
}

func TestLessonsOnConvertsDateToMoscow(t *testing.T) {
	sched := fixtureSchedule(t)

	// 2027-01-10 21:30 UTC is 2027-01-11 00:30 MSK (session Monday).
	got := sched.LessonsOn(time.Date(2027, 1, 10, 21, 30, 0, 0, time.UTC))
	if len(got) != 1 {
		t.Fatalf("LessonsOn(UTC late evening) returned %d lessons (%v), want 1 session lesson", len(got), subjects(got))
	}
	if got[0].Lesson.Sbj != "Проектная деятельность" || got[0].Slot != 3 {
		t.Errorf("got %q slot %d, want %q slot 3", got[0].Lesson.Sbj, got[0].Slot, "Проектная деятельность")
	}
	if d := got[0].Date.Format("2006-01-02"); d != "2027-01-11" {
		t.Errorf("Date = %s, want 2027-01-11", d)
	}

	// 2026-12-17 22:00 UTC is 2026-12-18 01:00 MSK (semester Friday).
	got = sched.LessonsOn(time.Date(2026, 12, 17, 22, 0, 0, 0, time.UTC))
	if len(got) != 3 {
		t.Fatalf("LessonsOn(UTC late evening before Friday) returned %d lessons (%v), want 3", len(got), subjects(got))
	}
	if d := got[0].Date.Format("2006-01-02"); d != "2026-12-18" {
		t.Errorf("Date = %s, want 2026-12-18", d)
	}
}

func TestLessonsOnInvertedSessionRangeIsSafe(t *testing.T) {
	ses := mutateSessionGroup(t, loadFixture(t, "session.json"), func(group map[string]any) {
		group["dateFrom"] = "2027-01-23"
		group["dateTo"] = "2027-01-11"
	})
	sched := mustSchedule(t, loadFixture(t, "semester.json"), ses)

	for _, raw := range []string{"2027-01-11", "2027-01-12", "2027-01-23"} {
		day, err := time.ParseInLocation("2006-01-02", raw, mskTestZone)
		if err != nil {
			t.Fatalf("parse %s: %v", raw, err)
		}
		got := sched.LessonsOn(day)
		if len(got) != 0 {
			t.Errorf("LessonsOn(%s) with inverted session range = %v, want empty", raw, subjects(got))
		}
	}
}

func TestLessonsOnInvalidSessionDatesFallThroughToSemester(t *testing.T) {
	ses := mutateSessionGroup(t, loadFixture(t, "session.json"), func(group map[string]any) {
		group["dateFrom"] = "not-a-date"
	})
	sched := mustSchedule(t, loadFixture(t, "semester.json"), ses)

	got := sched.LessonsOn(time.Date(2026, 12, 18, 0, 0, 0, 0, mskTestZone))
	if len(got) != 3 {
		t.Errorf("LessonsOn(2026-12-18) with invalid session dateFrom returned %d lessons (%v), want 3 semester lessons", len(got), subjects(got))
	}

	// On 2027-01-11 the semester branch has no active lesson either.
	got = sched.LessonsOn(time.Date(2027, 1, 11, 0, 0, 0, 0, mskTestZone))
	if len(got) != 0 {
		t.Errorf("LessonsOn(2027-01-11) with invalid session dateFrom = %v, want empty", subjects(got))
	}
}

func TestLessonsOnSkipsLessonsWithUnparseableDates(t *testing.T) {
	sched := &Schedule{Sem: Response{
		Status: "ok",
		Group:  GroupInfo{Title: "g", Evening: 0},
		Grid: map[string]map[string][]Lesson{
			"5": {
				"1": {{Sbj: "broken df", Df: "2026-13-01", Dt: "2027-01-01"}},
				"2": {{Sbj: "broken dt", Df: "2026-01-01", Dt: "not-a-date"}},
				"3": {{Sbj: "empty dates"}},
				"4": {{Sbj: "boundary ok", Df: "2026-12-18", Dt: "2026-12-18"}},
				"5": {},
			},
		},
	}}

	got := sched.LessonsOn(time.Date(2026, 12, 18, 0, 0, 0, 0, mskTestZone))
	if len(got) != 1 {
		t.Fatalf("LessonsOn() returned %d lessons (%v), want 1 (unparseable df/dt skipped, empty slot skipped)", len(got), subjects(got))
	}
	if got[0].Lesson.Sbj != "boundary ok" {
		t.Errorf("Sbj = %q, want %q", got[0].Lesson.Sbj, "boundary ok")
	}
	if got[0].Slot != 4 {
		t.Errorf("Slot = %d, want 4", got[0].Slot)
	}
	if got, want := got[0].Start.In(mskTestZone).Format("15:04"), "14:30"; got != want {
		t.Errorf("Start = %s, want %s", got, want)
	}
}

func TestLessonsOnSortsBySlotAndKeepsLessonOrder(t *testing.T) {
	sched := &Schedule{Sem: Response{
		Status: "ok",
		Group:  GroupInfo{Title: "g", Evening: 0},
		Grid: map[string]map[string][]Lesson{
			"5": {
				"7": {{Sbj: "slot7", Df: "2026-09-01", Dt: "2027-01-10"}},
				"2": {{Sbj: "slot2", Df: "2026-09-01", Dt: "2027-01-10"}},
				"3": {
					{Sbj: "slot3-a", Df: "2026-09-01", Dt: "2027-01-10"},
					{Sbj: "slot3-b", Df: "2026-09-01", Dt: "2027-01-10"},
				},
			},
		},
	}}

	got := sched.LessonsOn(time.Date(2026, 12, 18, 0, 0, 0, 0, mskTestZone))
	wantSlots := []int{2, 3, 3, 7}
	wantSbj := []string{"slot2", "slot3-a", "slot3-b", "slot7"}
	if len(got) != len(wantSlots) {
		t.Fatalf("LessonsOn() returned %d lessons, want %d", len(got), len(wantSlots))
	}
	for i := range wantSlots {
		if got[i].Slot != wantSlots[i] || got[i].Lesson.Sbj != wantSbj[i] {
			t.Errorf("lesson %d = slot %d %q, want slot %d %q", i, got[i].Slot, got[i].Lesson.Sbj, wantSlots[i], wantSbj[i])
		}
	}
}

func TestLessonsOnUsesEveningOfAppliedGrid(t *testing.T) {
	// Sem Group.Evening = 0 would give 17:50-19:20 for slot 6; evening 1 gives
	// 18:20-19:40, so the slot 6 times prove the semester evening was used.
	sched := &Schedule{Sem: Response{
		Status: "ok",
		Group:  GroupInfo{Title: "g", Evening: 1},
		Grid: map[string]map[string][]Lesson{
			"5": {"6": {{Sbj: "sem evening", Df: "2026-09-01", Dt: "2027-01-10"}}},
		},
	}}
	got := sched.LessonsOn(time.Date(2026, 12, 18, 0, 0, 0, 0, mskTestZone))
	if len(got) != 1 {
		t.Fatalf("semester: got %d lessons, want 1", len(got))
	}
	if s, e := got[0].Start.In(mskTestZone).Format("15:04"), got[0].End.In(mskTestZone).Format("15:04"); s != "18:20" || e != "19:40" {
		t.Errorf("semester slot 6 = %s–%s, want 18:20–19:40 (Sem.Group.Evening=1)", s, e)
	}

	// Session branch uses Ses.Group.Evening (2 -> slot 6 18:30-20:00), not
	// the semester response's evening.
	sched = &Schedule{
		Sem: Response{Group: GroupInfo{Title: "g", Evening: 0}},
		Ses: Response{
			Status:    "ok",
			IsSession: true,
			Group:     GroupInfo{Title: "g", Evening: 2, DateFrom: "2027-01-11", DateTo: "2027-01-23"},
			Grid: map[string]map[string][]Lesson{
				"2027-01-11": {"6": {{Sbj: "ses evening", Df: "2027-01-11", Dt: "2027-01-11"}}},
			},
		},
	}
	got = sched.LessonsOn(time.Date(2027, 1, 11, 0, 0, 0, 0, mskTestZone))
	if len(got) != 1 {
		t.Fatalf("session: got %d lessons, want 1", len(got))
	}
	if s, e := got[0].Start.In(mskTestZone).Format("15:04"), got[0].End.In(mskTestZone).Format("15:04"); s != "18:30" || e != "20:00" {
		t.Errorf("session slot 6 = %s–%s, want 18:30–20:00 (Ses.Group.Evening=2)", s, e)
	}
}

func TestLessonsOnDegeneratePayloadIsSafe(t *testing.T) {
	payload := []byte(`{"status":"err"}`)
	sched := mustSchedule(t, payload, payload)
	if got := sched.LessonsOn(time.Date(2027, 1, 11, 0, 0, 0, 0, mskTestZone)); got == nil || len(got) != 0 {
		t.Errorf("LessonsOn() on err payload = %#v, want non-nil empty slice", got)
	}
}

func TestValid(t *testing.T) {
	if sched := fixtureSchedule(t); !sched.Valid() {
		t.Error("fixture schedule Valid() = false, want true")
	}
}

func TestValidFalse(t *testing.T) {
	semFixture := loadFixture(t, "semester.json")
	sesFixture := loadFixture(t, "session.json")
	cases := []struct {
		name     string
		sem, ses []byte
	}{
		{
			name: "both status err",
			sem:  []byte(`{"status":"err"}`),
			ses:  []byte(`{"status":"err"}`),
		},
		{
			name: "semester status err",
			sem:  []byte(`{"status":"err","group":{"title":"241-337"}}`),
			ses:  sesFixture,
		},
		{
			name: "session status err",
			sem:  semFixture,
			ses:  []byte(`{"status":"err","group":{"title":"241-337"},"isSession":true}`),
		},
		{
			name: "semester empty title",
			sem:  []byte(`{"status":"ok","group":{"title":""}}`),
			ses:  sesFixture,
		},
		{
			name: "session missing title",
			sem:  semFixture,
			ses:  []byte(`{"status":"ok","isSession":true}`),
		},
		{
			// Design carry: degenerate grid/comment must not count as content.
			name: "err with non-empty grid and comment",
			sem:  []byte(`{"status":"err","grid":{"5":{"3":[{"sbj":"x","e_link":"https://example.test"}]}},"group":{"title":"241-337","comment":"note"}}`),
			ses:  []byte(`{"status":"err","grid":{"2027-01-11":{"3":[{"sbj":"y"}]}},"group":{"title":"241-337","comment":"note"},"isSession":true}`),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sched := mustSchedule(t, tc.sem, tc.ses)
			if sched.Valid() {
				t.Error("Valid() = true, want false")
			}
		})
	}

	var nilSched *Schedule
	if nilSched.Valid() {
		t.Error("(*Schedule)(nil).Valid() = true, want false")
	}
}
