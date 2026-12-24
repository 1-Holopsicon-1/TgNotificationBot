package diff

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/schedule"
)

const group = "241-337"

func loadSchedules(t *testing.T) *schedule.Schedule {
	t.Helper()
	sem, err := os.ReadFile(filepath.Join("..", "schedule", "testdata", "semester.json"))
	if err != nil {
		t.Fatalf("read semester fixture: %v", err)
	}
	ses, err := os.ReadFile(filepath.Join("..", "schedule", "testdata", "session.json"))
	if err != nil {
		t.Fatalf("read session fixture: %v", err)
	}
	sched, err := schedule.Parse(group, sem, ses)
	if err != nil {
		t.Fatalf("parse fixtures: %v", err)
	}
	return sched
}

func TestDiffIdenticalIsEmpty(t *testing.T) {
	oldS := loadSchedules(t)
	newS := loadSchedules(t)

	if ch := Diff(oldS, newS); len(ch) != 0 {
		t.Fatalf("Diff(identical) = %+v, want empty", ch)
	}
	if a, b := Canonicalize(oldS), Canonicalize(newS); a != b {
		t.Errorf("Canonicalize differs for identical schedules:\nold=%s\nnew=%s", a, b)
	}
}

func TestDiffAddedLesson(t *testing.T) {
	oldS := loadSchedules(t)
	newS := loadSchedules(t)
	added := schedule.Lesson{
		Sbj:      "Дополнительная пара",
		Teachers: []string{"Иванов Иван Иванович"},
		Location: "ауд. А-107",
		Type:     "Лекция",
		Df:       "2027-01-12",
		Dt:       "2027-01-12",
	}
	newS.Ses.Grid["2027-01-12"]["5"] = append(newS.Ses.Grid["2027-01-12"]["5"], added)

	ch := Diff(oldS, newS)
	if len(ch) != 1 {
		t.Fatalf("Diff() returned %d changes, want 1: %+v", len(ch), ch)
	}
	c := ch[0]
	if c.Kind != "add" {
		t.Errorf("Kind = %q, want add", c.Kind)
	}
	if c.SemMode {
		t.Error("SemMode = true, want false")
	}
	if c.DayKey != "2027-01-12" {
		t.Errorf("DayKey = %q, want 2027-01-12", c.DayKey)
	}
	if c.Slot != 5 {
		t.Errorf("Slot = %d, want 5", c.Slot)
	}
	if got := c.Date.Format("2006-01-02"); got != "2027-01-12" {
		t.Errorf("Date = %s, want 2027-01-12", got)
	}
	if c.Before != nil {
		t.Errorf("Before = %+v, want nil", c.Before)
	}
	if c.After == nil || c.After.Sbj != "Дополнительная пара" {
		t.Errorf("After = %+v, want added lesson", c.After)
	}

	text := Text(group, ch)
	for _, want := range []string{
		"🆕 Добавлены занятия",
		"📅 12 янв · Пара 5",
		"Дополнительная пара",
		"📍 ауд. А-107",
		"📊 Итого: 1 добавления",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("Text() = %q, want it to contain %q", text, want)
		}
	}
}

func TestDiffDeletedLesson(t *testing.T) {
	oldS := loadSchedules(t)
	newS := loadSchedules(t)
	newS.Ses.Grid["2027-01-11"]["3"] = nil

	ch := Diff(oldS, newS)
	if len(ch) != 1 {
		t.Fatalf("Diff() returned %d changes, want 1: %+v", len(ch), ch)
	}
	c := ch[0]
	if c.Kind != "del" {
		t.Errorf("Kind = %q, want del", c.Kind)
	}
	if c.Slot != 3 || c.DayKey != "2027-01-11" {
		t.Errorf("key = (%q, %d), want (2027-01-11, 3)", c.DayKey, c.Slot)
	}
	if got := c.Date.Format("2006-01-02"); got != "2027-01-11" {
		t.Errorf("Date = %s, want 2027-01-11", got)
	}
	if c.Before == nil || c.Before.Sbj != "Проектная деятельность" {
		t.Errorf("Before = %+v, want deleted lesson", c.Before)
	}
	if c.After != nil {
		t.Errorf("After = %+v, want nil", c.After)
	}

	text := Text(group, ch)
	for _, want := range []string{
		"🗑 Удалены занятия",
		"📅 11 янв · Пара 3",
		"Проектная деятельность",
		"📍 СДО (LMS)",
		"📊 Итого: 1 удаления",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("Text() = %q, want it to contain %q", text, want)
		}
	}
}

func TestDiffModifiedType(t *testing.T) {
	oldS := loadSchedules(t)
	newS := loadSchedules(t)
	newS.Ses.Grid["2027-01-11"]["3"][0].Type = "Консультация"

	ch := Diff(oldS, newS)
	if len(ch) != 1 {
		t.Fatalf("Diff() returned %d changes, want 1: %+v", len(ch), ch)
	}
	c := ch[0]
	if c.Kind != "mod" {
		t.Errorf("Kind = %q, want mod", c.Kind)
	}
	if c.Before == nil || c.After == nil {
		t.Fatalf("Before/After = %+v/%+v, want both populated", c.Before, c.After)
	}
	if c.Before.Type != "Зачет" || c.After.Type != "Консультация" {
		t.Errorf("types = %q -> %q, want Зачет -> Консультация", c.Before.Type, c.After.Type)
	}

	text := Text(group, ch)
	for _, want := range []string{
		"📝 Изменены занятия",
		"📅 Пара 3 · Проектная деятельность",
		"тип: Зачет → Консультация",
		"📊 Итого: 1 изменения",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("Text() = %q, want it to contain %q", text, want)
		}
	}
}

func TestDiffAuditoryTitleHTMLIgnored(t *testing.T) {
	oldS := loadSchedules(t)
	newS := loadSchedules(t)
	newS.Ses.Grid["2027-01-11"]["3"][0].Auditories[0].Title = `<a href="https://example.test/">🏠 СДО (LMS)</a>`

	if ch := Diff(oldS, newS); len(ch) != 0 {
		t.Fatalf("Diff() = %+v, want empty when only auditories HTML changed", ch)
	}
	if a, b := Canonicalize(oldS), Canonicalize(newS); a != b {
		t.Errorf("Canonicalize differs on auditories-only change:\nold=%s\nnew=%s", a, b)
	}
}

func TestDiffLocationModified(t *testing.T) {
	oldS := loadSchedules(t)
	newS := loadSchedules(t)
	newS.Ses.Grid["2027-01-11"]["3"][0].Location = "ауд. А-107"

	ch := Diff(oldS, newS)
	if len(ch) != 1 || ch[0].Kind != "mod" {
		t.Fatalf("Diff() = %+v, want one mod", ch)
	}
	if ch[0].Before.Location != "СДО (LMS)" || ch[0].After.Location != "ауд. А-107" {
		t.Errorf("locations = %q -> %q", ch[0].Before.Location, ch[0].After.Location)
	}
	want := "📅 Пара 3 · Проектная деятельность\nместо: СДО (LMS) → ауд. А-107"
	if text := Text(group, ch); !strings.Contains(text, want) {
		t.Errorf("Text() = %q, want it to contain %q", text, want)
	}
}

func TestTextModMultipleFields(t *testing.T) {
	oldS := loadSchedules(t)
	newS := loadSchedules(t)
	lesson := &newS.Ses.Grid["2027-01-11"]["3"][0]
	lesson.Location = "ауд. А-107"
	lesson.Type = "Консультация"

	ch := Diff(oldS, newS)
	if len(ch) != 1 || ch[0].Kind != "mod" {
		t.Fatalf("Diff() = %+v, want one mod", ch)
	}
	want := "📅 Пара 3 · Проектная деятельность\nместо: СДО (LMS) → ауд. А-107\nтип: Зачет → Консультация"
	if text := Text(group, ch); !strings.Contains(text, want) {
		t.Errorf("Text() = %q, want it to contain %q", text, want)
	}
}

func TestDiffTeachersChanged(t *testing.T) {
	oldS := loadSchedules(t)
	newS := loadSchedules(t)
	newS.Ses.Grid["2027-01-12"]["3"][0].Teachers = []string{"Иванов Иван Иванович", "Петров Пётр Петрович"}

	ch := Diff(oldS, newS)
	if len(ch) != 1 || ch[0].Kind != "mod" {
		t.Fatalf("Diff() = %+v, want one mod", ch)
	}
	want := "📅 Пара 3 · Цифровые методы обработки информации\nпреподаватель: Лазарева Ольга Юрьевна → Иванов Иван Иванович, Петров Пётр Петрович"
	if text := Text(group, ch); !strings.Contains(text, want) {
		t.Errorf("Text() = %q, want it to contain %q", text, want)
	}
}

func TestDiffSemesterDeletionRange(t *testing.T) {
	oldS := loadSchedules(t)
	newS := loadSchedules(t)
	delete(newS.Sem.Grid["1"], "3")

	ch := Diff(oldS, newS)
	if len(ch) != 1 {
		t.Fatalf("Diff() returned %d changes, want 1: %+v", len(ch), ch)
	}
	c := ch[0]
	if !c.SemMode {
		t.Error("SemMode = false, want true")
	}
	if c.Kind != "del" || c.Slot != 3 || c.DayKey != "1" {
		t.Errorf("change = %+v, want del at sem day 1 slot 3", c)
	}
	if c.Df != "2026-09-01" || c.Dt != "2027-01-03" {
		t.Errorf("Df/Dt = %q/%q, want 2026-09-01/2027-01-03", c.Df, c.Dt)
	}

	wantLine := "📅 с 2026-09-01 по 2027-01-03 · Пара 3"
	if text := Text(group, ch); !strings.Contains(text, wantLine) {
		t.Errorf("Text() = %q, want it to contain %q", text, wantLine)
	}
}

func TestTextSemesterShortRange(t *testing.T) {
	oldS := loadSchedules(t)
	newS := loadSchedules(t)
	oldS.Sem.Grid["1"]["3"][0].Df = "2026-12-26"
	oldS.Sem.Grid["1"]["3"][0].Dt = "2026-12-26"
	delete(newS.Sem.Grid["1"], "3")

	ch := Diff(oldS, newS)
	if len(ch) != 1 || ch[0].Kind != "del" {
		t.Fatalf("Diff() = %+v, want one del", ch)
	}
	if got := ch[0].Date.Format("2006-01-02"); got != "2026-12-26" {
		t.Errorf("Date = %s, want 2026-12-26", got)
	}
	wantLine := "📅 сб 26 дек · Пара 3"
	if text := Text(group, ch); !strings.Contains(text, wantLine) {
		t.Errorf("Text() = %q, want it to contain %q", text, wantLine)
	}
}

func TestCanonicalizeIdempotentAndOrderIndependent(t *testing.T) {
	s := loadSchedules(t)
	first := Canonicalize(s)
	second := Canonicalize(s)
	if first != second {
		t.Fatalf("Canonicalize is not idempotent:\nfirst=%s\nsecond=%s", first, second)
	}
	if !json.Valid([]byte(first)) {
		t.Fatalf("Canonicalize returned invalid JSON: %s", first)
	}

	reordered := loadSchedules(t)
	lessons := reordered.Sem.Grid["2"]["5"]
	if len(lessons) != 2 {
		t.Fatalf("fixture Sem.Grid[2][5] has %d lessons, want 2", len(lessons))
	}
	reordered.Sem.Grid["2"]["5"] = []schedule.Lesson{lessons[1], lessons[0]}

	if got := Canonicalize(reordered); got != first {
		t.Errorf("Canonicalize depends on lesson order:\nwant=%s\ngot =%s", first, got)
	}
}

func TestCanonicalizeLessonFields(t *testing.T) {
	canon := Canonicalize(loadSchedules(t))
	for _, forbidden := range []string{`"auditories"`, `"shortRooms"`, `"dts"`, `"e_link"`, `"teacher":`} {
		if strings.Contains(canon, forbidden) {
			t.Errorf("Canonicalize() contains %s: %s", forbidden, canon)
		}
	}
	for _, required := range []string{`"sbj"`, `"teachers"`, `"location"`, `"type"`, `"df"`, `"dt"`} {
		if !strings.Contains(canon, required) {
			t.Errorf("Canonicalize() missing %s: %s", required, canon)
		}
	}
	// "teacher" is a substring of "teachers"; make sure the legacy field is absent.
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal([]byte(canon), &decoded); err != nil {
		t.Fatalf("Canonicalize() JSON decode: %v", err)
	}
	if len(decoded) == 0 {
		t.Error("Canonicalize() produced no entries for fixtures")
	}
}

func TestTextHeaderAndEmpty(t *testing.T) {
	if got := Text(group, nil); got != "" {
		t.Errorf("Text(nil) = %q, want empty", got)
	}
	if got := Text(group, []Change{}); got != "" {
		t.Errorf("Text(empty) = %q, want empty", got)
	}

	oldS := loadSchedules(t)
	newS := loadSchedules(t)
	newS.Ses.Grid["2027-01-11"]["3"][0].Type = "Консультация"
	ch := Diff(oldS, newS)
	text := Text(group, ch)
	if !strings.HasPrefix(text, "📋 Изменения в расписании\nГруппа 241-337\n\n") {
		t.Errorf("Text() = %q, want header", text)
	}
	if !strings.Contains(text, "📅 Пара 3 · Проектная деятельность\nтип: Зачет → Консультация") {
		t.Errorf("Text() = %q, want change lines", text)
	}
}

func TestDegeneratePayloadsAreSafe(t *testing.T) {
	// Nil and zero schedules must not panic and must canonicalize to valid JSON.
	if got := Canonicalize(nil); !json.Valid([]byte(got)) {
		t.Errorf("Canonicalize(nil) = %q, want valid JSON", got)
	}
	if got := Canonicalize(&schedule.Schedule{}); !json.Valid([]byte(got)) {
		t.Errorf("Canonicalize(&Schedule{}) = %q, want valid JSON", got)
	}
	if ch := Diff(nil, &schedule.Schedule{}); len(ch) != 0 {
		t.Errorf("Diff(nil, empty) = %+v, want empty", ch)
	}

	degenerate := &schedule.Schedule{}
	degenerate.Sem.Grid = map[string]map[string][]schedule.Lesson{
		"1":   nil,
		"2":   {"3": nil},
		"3":   {"4": {{}}},
		"bad": {"x": {{Sbj: "должен быть пропущен"}}},
	}
	degenerate.Ses.Grid = map[string]map[string][]schedule.Lesson{
		"2027-01-11": nil,
		"2027-01-12": {"5": nil},
		"":           {"1": {{}}},
	}
	if got := Canonicalize(degenerate); !json.Valid([]byte(got)) {
		t.Errorf("Canonicalize(degenerate) = %q, want valid JSON", got)
	}
	if ch := Diff(nil, degenerate); len(ch) != 0 {
		t.Errorf("Diff(nil, degenerate) = %+v, want no entries for degenerate grid", ch)
	}

	// Degenerate payloads accepted by Parse (null inner maps/slots) are safe too.
	payloads := [][]byte{
		[]byte(`{"status":"ok","grid":null}`),
		[]byte(`{"status":"ok","grid":{"2027-01-11":null}}`),
		[]byte(`{"status":"ok","grid":{"2027-01-11":{"3":null}}}`),
		[]byte(`{"status":"ok","grid":{"1":{"3":[{}]}}}`),
	}
	for _, raw := range payloads {
		sched, err := schedule.Parse(group, raw, raw)
		if err != nil {
			t.Fatalf("Parse(%s) error = %v", raw, err)
		}
		if got := Canonicalize(sched); !json.Valid([]byte(got)) {
			t.Errorf("Canonicalize(Parse(%s)) = %q, want valid JSON", raw, got)
		}
		if ch := Diff(nil, sched); len(ch) != 0 {
			t.Errorf("Diff(nil, Parse(%s)) = %+v, want empty", raw, ch)
		}
	}
}

func TestDiffDatesAreParsed(t *testing.T) {
	oldS := loadSchedules(t)
	newS := loadSchedules(t)
	newS.Ses.Grid["2027-01-12"]["5"] = []schedule.Lesson{{Sbj: "X", Df: "2027-01-12", Dt: "2027-01-12"}}

	ch := Diff(oldS, newS)
	if len(ch) != 1 {
		t.Fatalf("Diff() = %+v, want one change", ch)
	}
	want := time.Date(2027, 1, 12, 0, 0, 0, 0, time.UTC)
	if !ch[0].Date.Equal(want) {
		t.Errorf("Date = %v, want %v", ch[0].Date, want)
	}
}

func TestTextMockupSessionAddAndMod(t *testing.T) {
	add1 := Change{
		Date: time.Date(2027, 1, 12, 0, 0, 0, 0, time.UTC),
		Kind: "add", Slot: 5,
		After: &schedule.Lesson{Sbj: "Сети и телекоммуникации", Location: "СДО (LMS)"},
	}
	add2 := Change{
		Date: time.Date(2027, 1, 13, 0, 0, 0, 0, time.UTC),
		Kind: "add", Slot: 6,
		After: &schedule.Lesson{Sbj: "BackEnd-разработка", Location: "СДО (LMS)"},
	}
	mod := Change{
		Date: time.Date(2027, 1, 14, 0, 0, 0, 0, time.UTC),
		Kind: "mod", Slot: 1,
		Before: &schedule.Lesson{Sbj: "Сети и телекоммуникации", Df: "2026-09-01", Dt: "2026-11-01"},
		After:  &schedule.Lesson{Sbj: "Сети и телекоммуникации", Df: "2026-09-01", Dt: "2026-10-25"},
	}

	want := "📋 Изменения в расписании\n" +
		"Группа 241-337\n\n" +
		"🆕 Добавлены занятия\n\n" +
		"📅 12 янв · Пара 5\nСети и телекоммуникации\n📍 СДО (LMS)\n\n" +
		"📅 13 янв · Пара 6\nBackEnd-разработка\n📍 СДО (LMS)\n\n" +
		"──────────────\n\n" +
		"📝 Изменены занятия\n\n" +
		"📅 Пара 1 · Сети и телекоммуникации\n" +
		"01.09.2026 – 01.11.2026\n⬇️\n01.09.2026 – 25.10.2026\n\n" +
		"──────────────\n\n" +
		"📊 Итого: 2 добавления · 1 изменения"
	got := Text("241-337", []Change{add1, add2, mod})
	if got != want {
		t.Errorf("Text() =\n%s\nwant:\n%s", got, want)
	}
}

func TestTextSectionsOrderDividersAndCountsMixed(t *testing.T) {
	d := time.Date(2027, 1, 12, 0, 0, 0, 0, time.UTC)
	changes := []Change{
		{Date: d, Kind: "del", Slot: 3, Before: &schedule.Lesson{Sbj: "Удалённый", Location: "ауд. 1"}},
		{Date: d, Kind: "mod", Slot: 2, Before: &schedule.Lesson{Sbj: "Изменённый", Type: "Лекция"}, After: &schedule.Lesson{Sbj: "Изменённый", Type: "Практика"}},
		{Date: d, Kind: "add", Slot: 1, After: &schedule.Lesson{Sbj: "Первый", Location: "ауд. 2"}},
		{Date: d, Kind: "add", Slot: 4, After: &schedule.Lesson{Sbj: "Второй", Location: "ауд. 3"}},
	}
	got := Text("241-337", changes)

	addPos := strings.Index(got, "🆕 Добавлены занятия")
	modPos := strings.Index(got, "📝 Изменены занятия")
	delPos := strings.Index(got, "🗑 Удалены занятия")
	if addPos < 0 || modPos < 0 || delPos < 0 {
		t.Fatalf("missing one of the sections in %q", got)
	}
	if !(addPos < modPos && modPos < delPos) {
		t.Errorf("section order = add:%d mod:%d del:%d, want add<mod<del", addPos, modPos, delPos)
	}
	if n := strings.Count(got, "──────────────"); n != 3 {
		t.Errorf("dividers = %d, want 3 (between 3 sections and footer): %q", n, got)
	}
	if !strings.Contains(got, "📍 ауд. 2\n\n📅 12 янв · Пара 4") {
		t.Errorf("add entries are not blank-line separated: %q", got)
	}
	if !strings.Contains(got, "📊 Итого: 2 добавления · 1 изменения · 1 удаления") {
		t.Errorf("footer missing or wrong: %q", got)
	}
}

func TestTextSingleKindSectionOmitEmpty(t *testing.T) {
	d := time.Date(2027, 1, 12, 0, 0, 0, 0, time.UTC)
	got := Text("241-337", []Change{{
		Date: d, Kind: "add", Slot: 1,
		After: &schedule.Lesson{Sbj: "Один", Location: "Webinar"},
	}})
	if strings.Contains(got, "Изменены занятия") || strings.Contains(got, "Удалены занятия") {
		t.Errorf("empty sections must be omitted: %q", got)
	}
	if n := strings.Count(got, "──────────────"); n != 1 {
		t.Errorf("dividers = %d, want 1 (before footer): %q", n, got)
	}
	if !strings.HasSuffix(got, "\n\n──────────────\n\n📊 Итого: 1 добавления") {
		t.Errorf("unexpected ending: %q", got)
	}
}

func TestTextModAllFieldLinesOrder(t *testing.T) {
	before := &schedule.Lesson{
		Sbj: "Старый", Type: "Лекция", Teachers: []string{"Иванов"},
		Location: "ауд. 1", Df: "2026-09-01", Dt: "2026-11-01",
	}
	after := &schedule.Lesson{
		Sbj: "Новый", Type: "Практика", Teachers: []string{"Петров"},
		Location: "ауд. 2", Df: "2026-09-01", Dt: "2026-10-25",
	}
	got := Text("241-337", []Change{{
		Date: time.Date(2027, 1, 12, 0, 0, 0, 0, time.UTC),
		Kind: "mod", Slot: 2, Before: before, After: after,
	}})
	want := "📅 Пара 2 · Новый\n" +
		"место: ауд. 1 → ауд. 2\n" +
		"тип: Лекция → Практика\n" +
		"преподаватель: Иванов → Петров\n" +
		"предмет: Старый → Новый\n" +
		"01.09.2026 – 01.11.2026\n" +
		"⬇️\n" +
		"01.09.2026 – 25.10.2026"
	if !strings.Contains(got, want) {
		t.Errorf("Text() = %q, want it to contain %q", got, want)
	}
}

func TestTextSemesterModHeader(t *testing.T) {
	before := &schedule.Lesson{Sbj: "S", Type: "Лекция", Df: "2026-12-26", Dt: "2026-12-26"}
	after := &schedule.Lesson{Sbj: "S", Type: "Зачет", Df: "2026-12-26", Dt: "2026-12-26"}
	withDate := Text("241-337", []Change{{
		SemMode: true, DayKey: "1", Slot: 3, Kind: "mod",
		Date: time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
		Df:   "2026-12-26", Dt: "2026-12-26",
		Before: before, After: after,
	}})
	if !strings.Contains(withDate, "📅 сб 26 дек · Пара 3 · S") {
		t.Errorf("semester mod header with date = %q, want dated header", withDate)
	}
	noDate := Text("241-337", []Change{{
		SemMode: true, DayKey: "1", Slot: 3, Kind: "mod",
		Before: before, After: after,
	}})
	if !strings.Contains(noDate, "📅 Пара 3 · S") {
		t.Errorf("semester mod header without date = %q, want undated header", noDate)
	}
}

func TestLocationLineShortRoomsPriority(t *testing.T) {
	cases := []struct {
		name string
		l    schedule.Lesson
		want string
		has  bool
	}{
		{"underscore room", schedule.Lesson{Location: "Михалковская", ShortRooms: []string{"_Спорт.зал._"}}, "Спорт.зал.", true},
		{"multiple rooms", schedule.Lesson{Location: "Михалковская ", ShortRooms: []string{" Пр2817 а ", "Пр1424"}}, "Пр2817 а, Пр1424", true},
		{"location fallback", schedule.Lesson{Location: "  Webinar  "}, "Webinar", true},
		{"empty", schedule.Lesson{Location: "   "}, "", false},
	}
	for _, tc := range cases {
		got, has := locationLine(tc.l)
		if got != tc.want || has != tc.has {
			t.Errorf("%s: locationLine() = (%q, %v), want (%q, %v)", tc.name, got, has, tc.want, tc.has)
		}
	}

	text := Text("241-337", []Change{{
		Date: time.Date(2027, 1, 12, 0, 0, 0, 0, time.UTC),
		Kind: "add", Slot: 5,
		After: &schedule.Lesson{Sbj: "Спорт", ShortRooms: []string{"_Спорт.зал._"}, Location: "Михалковская"},
	}})
	if !strings.Contains(text, "📍 Спорт.зал.") {
		t.Errorf("Text() = %q, want underscore-wrapped room trimmed", text)
	}
	if strings.Contains(text, "Михалковская") || strings.Contains(text, "_") {
		t.Errorf("Text() = %q, must not use campus location or underscores", text)
	}
}
