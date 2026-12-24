package alarm

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/schedule"
	"github.com/holopsicon/tgnotifbot/internal/store"
)

var t7MSK = time.FixedZone("MSK", 3*60*60)

func t7Time(y int, m time.Month, d, hh, mm, ss int) time.Time {
	return time.Date(y, m, d, hh, mm, ss, 0, t7MSK)
}

type t7Sent struct {
	chatID   int64
	threadID int64
	text     string
	token    string
	label    string
}

type t7Sender struct {
	msgs []t7Sent
}

func (s *t7Sender) SendAlarm(chatID, threadID int64, text, ackToken, ackLabel string) error {
	s.msgs = append(s.msgs, t7Sent{chatID: chatID, threadID: threadID, text: text, token: ackToken, label: ackLabel})
	return nil
}

func (s *t7Sender) forChat(chatID int64) []t7Sent {
	var out []t7Sent
	for _, m := range s.msgs {
		if m.chatID == chatID {
			out = append(out, m)
		}
	}
	return out
}

type t7Clock struct{ now time.Time }

func (c *t7Clock) Now() time.Time { return c.now }

func t7NewStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/alarm.db")
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func t7Lesson(sbj, loc string) schedule.Lesson {
	return schedule.Lesson{Sbj: sbj, Location: loc, Df: "2026-09-01", Dt: "2027-01-10"}
}

func t7Sched(days map[string]map[string]schedule.Lesson) *schedule.Schedule {
	grid := map[string]map[string][]schedule.Lesson{}
	for day, slots := range days {
		m := map[string][]schedule.Lesson{}
		for slot, l := range slots {
			m[slot] = []schedule.Lesson{l}
		}
		grid[day] = m
	}
	return &schedule.Schedule{
		Sem: schedule.Response{
			Status: "ok",
			Grid:   grid,
			Group:  schedule.GroupInfo{Title: "241-337"},
		},
	}
}

func t7User(mode string, offsetMin int) store.User {
	return store.User{
		ChatID:      1001,
		GroupCode:   "241-337",
		OffsetMin:   offsetMin,
		Mode:        mode,
		DiffEnabled: true,
	}
}

func t7Tick(t *testing.T, eng *Engine, u store.User, sched *schedule.Schedule, stale bool, staleFrom, now time.Time) {
	t.Helper()
	if err := eng.TickUser(context.Background(), u, sched, stale, staleFrom, now); err != nil {
		t.Fatalf("TickUser(now=%v) error = %v", now, err)
	}
}

func TestFirstTargetAndAllTargets(t *testing.T) {
	ls := []schedule.DayLesson{
		{Slot: 2, Start: t7Time(2026, 12, 23, 10, 40, 0)},
		{Slot: 3, Start: t7Time(2026, 12, 23, 12, 20, 0)},
		{Slot: 1, Start: t7Time(2026, 12, 23, 10, 40, 0)},
	}

	got, ok := FirstTarget(ls)
	if !ok {
		t.Fatal("FirstTarget() ok = false, want true")
	}
	if got.Slot != 1 {
		t.Errorf("FirstTarget().Slot = %d, want 1 (smaller slot on equal Start)", got.Slot)
	}

	if _, ok := FirstTarget(nil); ok {
		t.Error("FirstTarget(nil) ok = true, want false")
	}

	all := AllTargets(ls)
	if len(all) != 3 {
		t.Fatalf("AllTargets() len = %d, want 3", len(all))
	}
	if all[0].Slot != 2 || all[1].Slot != 3 || all[2].Slot != 1 {
		t.Errorf("AllTargets() slots = [%d %d %d], want [2 3 1]", all[0].Slot, all[1].Slot, all[2].Slot)
	}
}

func TestCycleText(t *testing.T) {
	dl := schedule.DayLesson{
		Date:  t7Time(2026, 12, 23, 0, 0, 0),
		Slot:  3,
		Start: t7Time(2026, 12, 23, 12, 20, 0),
		End:   t7Time(2026, 12, 23, 13, 50, 0),
		Lesson: schedule.Lesson{
			Sbj:      "Проектная деятельность",
			Location: "ПД",
		},
	}

	now := t7Time(2026, 12, 23, 12, 10, 0)
	want := "🔔 241-337: 23 дек 2026, пара 3 в 12:20 — «Проектная деятельность», ПД. До начала 10 мин."
	if got := CycleText(false, true, "241-337", dl, 10, now); got != want {
		t.Errorf("CycleText() = %q, want %q", got, want)
	}

	late := t7Time(2026, 12, 23, 12, 25, 0)
	wantLate := "🔔 241-337: 23 дек 2026, пара 3 в 12:20 — «Проектная деятельность», ПД. До начала 0 мин."
	if got := CycleText(false, true, "241-337", dl, 10, late); got != wantLate {
		t.Errorf("CycleText(late) = %q, want %q", got, wantLate)
	}
}

func TestTestText(t *testing.T) {
	cases := []struct {
		remaining time.Duration
		want      string
	}{
		{3 * time.Minute, "🧪 Тест TgNotifBot: уведомления доходят, кнопка работает. Осталось 3 мин"},
		{2*time.Minute + 59*time.Second, "🧪 Тест TgNotifBot: уведомления доходят, кнопка работает. Осталось 2 мин"},
		{-5 * time.Second, "🧪 Тест TgNotifBot: уведомления доходят, кнопка работает. Осталось 0 мин"},
	}
	for _, tc := range cases {
		if got := TestText(tc.remaining); got != tc.want {
			t.Errorf("TestText(%v) = %q, want %q", tc.remaining, got, tc.want)
		}
	}
}

func TestEngineWindowFirstSendAndAlarmState(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7User("first", 10)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})

	// Before the window opens: nothing happens.
	now := t7Time(2026, 12, 23, 12, 5, 0)
	t7Tick(t, eng, u, sched, false, time.Time{}, now)
	if n := len(send.forChat(u.ChatID)); n != 0 {
		t.Fatalf("messages before window = %d, want 0", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat before window = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	// At exactly Start-offset: cycle starts and sends immediately.
	now = t7Time(2026, 12, 23, 12, 10, 0)
	t7Tick(t, eng, u, sched, false, time.Time{}, now)
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 {
		t.Fatalf("messages at window open = %d, want 1", len(msgs))
	}
	wantText := "🔔 241-337: 23 дек 2026, пара 3 в 12:20 — «Проектная деятельность», ПД. До начала 10 мин.\n"
	if msgs[0].text != wantText {
		t.Errorf("first text = %q, want %q", msgs[0].text, wantText)
	}
	if msgs[0].label != "Я проснулся 🙌" {
		t.Errorf("first label = %q, want %q", msgs[0].label, "Я проснулся 🙌")
	}
	if msgs[0].token == "" {
		t.Error("first ack token is empty")
	}

	a, ok, err := st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("AlarmByChat after first send = (ok=%v, err=%v), want (true, nil)", ok, err)
	}
	wantDay := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	if !a.DayDate.Equal(wantDay) {
		t.Errorf("Alarm.DayDate = %v, want %v", a.DayDate, wantDay)
	}
	if a.Slot != 3 {
		t.Errorf("Alarm.Slot = %d, want 3", a.Slot)
	}
	if a.Test {
		t.Error("Alarm.Test = true, want false")
	}
	if !a.NextFireAt.Equal(now.Add(time.Minute)) {
		t.Errorf("Alarm.NextFireAt = %v, want %v", a.NextFireAt, now.Add(time.Minute))
	}
	wantDeadline := t7Time(2026, 12, 23, 13, 50, 0)
	if !a.Deadline.Equal(wantDeadline) {
		t.Errorf("Alarm.Deadline = %v, want %v", a.Deadline, wantDeadline)
	}
	if a.AckToken != msgs[0].token {
		t.Errorf("Alarm.AckToken = %q, want sent token %q", a.AckToken, msgs[0].token)
	}
}

func TestEngineCycleRepeatsAndMovesNextFireAt(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7User("first", 10)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})

	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 10, 0))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("messages after creation = %d, want 1", n)
	}

	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 10, 29))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("messages at +29s = %d, want 1", n)
	}

	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 11, 0))
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 2 {
		t.Fatalf("messages at +60s = %d, want 2", len(msgs))
	}
	if !strings.Contains(msgs[1].text, "До начала 9 мин.") {
		t.Errorf("second text = %q, want suffix %q", msgs[1].text, "До начала 9 мин.")
	}
	a, ok, err := st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("AlarmByChat after second send = (ok=%v, err=%v)", ok, err)
	}
	if !a.NextFireAt.Equal(t7Time(2026, 12, 23, 12, 12, 0)) {
		t.Errorf("NextFireAt after second send = %v, want 12:12:00", a.NextFireAt)
	}

	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 11, 30))
	if n := len(send.forChat(u.ChatID)); n != 2 {
		t.Fatalf("messages at +90s = %d, want 2", n)
	}

	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 12, 0))
	msgs = send.forChat(u.ChatID)
	if len(msgs) != 3 {
		t.Fatalf("messages at +120s = %d, want 3", len(msgs))
	}
	if !strings.Contains(msgs[2].text, "До начала 8 мин.") {
		t.Errorf("third text = %q, want suffix %q", msgs[2].text, "До начала 8 мин.")
	}
	a, ok, err = st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("AlarmByChat after third send = (ok=%v, err=%v)", ok, err)
	}
	if !a.NextFireAt.Equal(t7Time(2026, 12, 23, 12, 13, 0)) {
		t.Errorf("NextFireAt after third send = %v, want 12:13:00", a.NextFireAt)
	}
}

func TestEngineAckDeletesAndStopsSending(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7User("first", 10)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})

	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 10, 0))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("messages after creation = %d, want 1", n)
	}

	// Ack in Task 11 is DeleteAlarm; the engine must not recreate the cycle.
	if err := st.DeleteAlarm(u.ChatID); err != nil {
		t.Fatalf("DeleteAlarm() error = %v", err)
	}
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 10, 30))
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 11, 0))
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 20, 0))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("messages after ack = %d, want 1", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat after ack = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}

func TestEngineDeadlineDeletesWithoutSending(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7User("first", 10)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})

	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 10, 0))
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 13, 49, 0))
	if n := len(send.forChat(u.ChatID)); n != 2 {
		t.Fatalf("messages before deadline = %d, want 2", n)
	}

	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 13, 50, 0))
	if n := len(send.forChat(u.ChatID)); n != 2 {
		t.Fatalf("messages at deadline = %d, want 2 (no send)", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat at deadline = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}

func TestEngineModeFirstAcrossDays(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"1": {"3": t7Lesson("Понедельник", "А"), "4": t7Lesson("Понедельник 2", "Б")},
		"2": {"3": t7Lesson("Вторник", "А"), "4": t7Lesson("Вторник 2", "Б")},
		"3": {"3": t7Lesson("Среда", "А"), "4": t7Lesson("Среда 2", "Б")},
	})
	dates := []time.Time{
		t7Time(2026, 12, 21, 13, 35, 0),
		t7Time(2026, 12, 22, 13, 35, 0),
		t7Time(2026, 12, 23, 13, 35, 0),
	}
	for i, now := range dates {
		u := t7User("first", 60)
		u.ChatID = int64(1001 + i)
		t7Tick(t, eng, u, sched, false, time.Time{}, now)
		msgs := send.forChat(u.ChatID)
		if len(msgs) != 1 {
			t.Fatalf("day %d: messages = %d, want 1", i, len(msgs))
		}
		if !strings.Contains(msgs[0].text, "пара 3 в 12:20") {
			t.Errorf("day %d: text = %q, want first lesson (slot 3)", i, msgs[0].text)
		}
		if msgs[0].label != "Я проснулся 🙌" {
			t.Errorf("day %d: label = %q, want %q", i, msgs[0].label, "Я проснулся 🙌")
		}
		a, ok, err := st.AlarmByChat(u.ChatID)
		if err != nil || !ok {
			t.Fatalf("day %d: AlarmByChat = (ok=%v, err=%v)", i, ok, err)
		}
		if a.Slot != 3 {
			t.Errorf("day %d: alarm slot = %d, want 3", i, a.Slot)
		}
	}
}

func TestEngineModeAllStartsNextCycleAfterRelease(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7User("all", 60)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {
			"3": t7Lesson("Первая пара", "А"),
			"4": t7Lesson("Вторая пара", "Б"),
		},
	})

	// First window opens at 11:20 (start 12:20 - offset 60).
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 11, 20, 0))
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 || !strings.Contains(msgs[0].text, "пара 3") {
		t.Fatalf("first cycle = %d msgs (first %q), want 1 msg for slot 3", len(msgs), firstText(msgs))
	}
	if msgs[0].label != "Я проснулся 🙌" {
		t.Errorf("first cycle label = %q, want %q", msgs[0].label, "Я проснулся 🙌")
	}

	// Second window (13:30) opens while the first cycle is still active.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 13, 30, 0))
	a, ok, err := st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("AlarmByChat during overlap = (ok=%v, err=%v)", ok, err)
	}
	if a.Slot != 3 {
		t.Fatalf("alarm slot during overlap = %d, want 3 (first cycle keeps running)", a.Slot)
	}

	// First pair deadline: release without sending.
	before := len(send.forChat(u.ChatID))
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 13, 50, 0))
	if after := len(send.forChat(u.ChatID)); after != before {
		t.Fatalf("messages at first deadline = %d, want unchanged %d", after, before)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat at first deadline = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	// Next tick: deferred second cycle starts (its window was already open).
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 13, 51, 0))
	msgs = send.forChat(u.ChatID)
	if len(msgs) != before+1 {
		t.Fatalf("messages after release = %d, want %d", len(msgs), before+1)
	}
	last := msgs[len(msgs)-1]
	if !strings.Contains(last.text, "пара 4 в 14:30") {
		t.Errorf("deferred text = %q, want slot 4 lesson", last.text)
	}
	if !strings.Contains(last.text, "До начала 39 мин.") {
		t.Errorf("deferred text = %q, want %q", last.text, "До начала 39 мин.")
	}
	if last.label != "Ок 👌" {
		t.Errorf("deferred label = %q, want %q", last.label, "Ок 👌")
	}
	a, ok, err = st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("AlarmByChat after deferred start = (ok=%v, err=%v)", ok, err)
	}
	if a.Slot != 4 {
		t.Errorf("deferred alarm slot = %d, want 4", a.Slot)
	}
	if !a.Deadline.Equal(t7Time(2026, 12, 23, 16, 0, 0)) {
		t.Errorf("deferred alarm deadline = %v, want 16:00", a.Deadline)
	}
}

func firstText(msgs []t7Sent) string {
	if len(msgs) == 0 {
		return ""
	}
	return msgs[0].text
}

func TestEngineNoRetroactiveWindow(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7User("first", 10)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})

	// The whole window is over (now > End): must not start retroactively.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 13, 51, 0))
	if n := len(send.forChat(u.ChatID)); n != 0 {
		t.Fatalf("messages after missed window = %d, want 0", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat after missed window = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}

func TestEngineMidnightCrossingDeadlineAbsolute(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7User("first", 10)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"7": t7Lesson("Вечерняя пара", "Ауд. 101")},
	})

	// Evening pair 19:30-21:00.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 19, 20, 0))
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 {
		t.Fatalf("messages at 19:20 = %d, want 1", len(msgs))
	}
	if !strings.Contains(msgs[0].text, "пара 7 в 19:30") {
		t.Errorf("evening text = %q, want slot 7 at 19:30", msgs[0].text)
	}
	a, ok, err := st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("AlarmByChat at 19:20 = (ok=%v, err=%v)", ok, err)
	}
	if !a.Deadline.Equal(t7Time(2026, 12, 23, 21, 0, 0)) {
		t.Errorf("evening deadline = %v, want 21:00", a.Deadline)
	}

	// Clock advances past midnight; the yesterday deadline is compared by absolute time.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 24, 0, 1, 0))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("messages after midnight = %d, want 1 (no send)", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat after midnight = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}

func TestStartTestCycleRefusalAndLifecycle(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7User("first", 10)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})

	// Create an active real cycle.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 10, 0))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("messages after real cycle start = %d, want 1", n)
	}
	realAlarm, _, _ := st.AlarmByChat(u.ChatID)

	// Test cycle must refuse to overwrite an active real cycle.
	if err := eng.StartTestCycle(u, time.Minute, t7Time(2026, 12, 23, 12, 10, 10)); !errors.Is(err, ErrCycleActive) {
		t.Fatalf("StartTestCycle() with active real cycle error = %v, want ErrCycleActive", err)
	}
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("messages after refused test = %d, want 1", n)
	}
	a, ok, err := st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("AlarmByChat after refused test = (ok=%v, err=%v)", ok, err)
	}
	if a.Test {
		t.Error("alarm Test = true after refusal, want false (real cycle kept)")
	}
	if a.Slot != 3 {
		t.Errorf("alarm Slot = %d after refusal, want 3", a.Slot)
	}
	if a.AckToken != realAlarm.AckToken {
		t.Errorf("alarm AckToken = %q after refusal, want %q", a.AckToken, realAlarm.AckToken)
	}

	// Ack deletes the real cycle; now the test cycle is allowed.
	if err := st.DeleteAlarm(u.ChatID); err != nil {
		t.Fatalf("DeleteAlarm() error = %v", err)
	}
	now := t7Time(2026, 12, 23, 12, 11, 0)
	if err := eng.StartTestCycle(u, 60*time.Second, now); err != nil {
		t.Fatalf("StartTestCycle() error = %v", err)
	}
	a, ok, err = st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("AlarmByChat after test start = (ok=%v, err=%v)", ok, err)
	}
	if !a.Test {
		t.Error("Alarm.Test = false, want true")
	}
	if a.Slot != 0 {
		t.Errorf("Alarm.Slot = %d, want 0", a.Slot)
	}
	if !a.DayDate.IsZero() {
		t.Errorf("Alarm.DayDate = %v, want zero", a.DayDate)
	}
	if !a.NextFireAt.Equal(now.Add(60 * time.Second)) {
		t.Errorf("Alarm.NextFireAt = %v, want %v", a.NextFireAt, now.Add(60*time.Second))
	}
	if !a.Deadline.Equal(now.Add(60*time.Second + 3*time.Minute)) {
		t.Errorf("Alarm.Deadline = %v, want %v", a.Deadline, now.Add(60*time.Second+3*time.Minute))
	}
	if a.AckToken != "t-1001" {
		t.Errorf("Alarm.AckToken = %q, want %q", a.AckToken, "t-1001")
	}

	base := len(send.forChat(u.ChatID))
	// Tick before NextFireAt: no message.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 11, 30))
	if n := len(send.forChat(u.ChatID)); n != base {
		t.Fatalf("messages before test fire = %d, want %d", n, base)
	}
	// First test fire at NextFireAt: remaining to Deadline is 3 min.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 12, 0))
	msgs := send.forChat(u.ChatID)
	if len(msgs) != base+1 {
		t.Fatalf("messages at test fire = %d, want %d", len(msgs), base+1)
	}
	last := msgs[len(msgs)-1]
	wantTest := "🧪 Тест TgNotifBot: уведомления доходят, кнопка работает. Осталось 3 мин"
	if last.text != wantTest {
		t.Errorf("test text = %q, want %q", last.text, wantTest)
	}
	if last.label != "Тест получен ✅" {
		t.Errorf("test label = %q, want %q", last.label, "Тест получен ✅")
	}
	if last.token != "t-1001" {
		t.Errorf("test token = %q, want %q", last.token, "t-1001")
	}
	a, ok, err = st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("AlarmByChat after test fire = (ok=%v, err=%v)", ok, err)
	}
	if !a.NextFireAt.Equal(t7Time(2026, 12, 23, 12, 13, 0)) {
		t.Errorf("test NextFireAt = %v, want 12:13:00", a.NextFireAt)
	}
	// Second test fire one minute later.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 13, 0))
	msgs = send.forChat(u.ChatID)
	if len(msgs) != base+2 {
		t.Fatalf("messages at second test fire = %d, want %d", len(msgs), base+2)
	}
	if !strings.HasSuffix(msgs[len(msgs)-1].text, "Осталось 2 мин") {
		t.Errorf("second test text = %q, want suffix %q", msgs[len(msgs)-1].text, "Осталось 2 мин")
	}

	// Test ack (DeleteAlarm): no further test sends and no re-creation.
	if err := st.DeleteAlarm(u.ChatID); err != nil {
		t.Fatalf("DeleteAlarm() error = %v", err)
	}
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 14, 0))
	if n := len(send.forChat(u.ChatID)); n != base+2 {
		t.Fatalf("messages after test ack = %d, want %d", n, base+2)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat after test ack = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	// Test deadline: auto-delete without sending.
	start := t7Time(2026, 12, 23, 12, 15, 0)
	if err := eng.StartTestCycle(u, time.Minute, start); err != nil {
		t.Fatalf("StartTestCycle() second error = %v", err)
	}
	t7Tick(t, eng, u, sched, false, time.Time{}, start.Add(time.Minute+3*time.Minute))
	if n := len(send.forChat(u.ChatID)); n != base+2 {
		t.Fatalf("messages at test deadline = %d, want %d (no send)", n, base+2)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat at test deadline = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}

func TestTestCycleCrossesMidnight(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7User("first", 10)
	empty := t7Sched(nil)

	start := t7Time(2026, 12, 23, 23, 58, 0)
	if err := eng.StartTestCycle(u, time.Minute, start); err != nil {
		t.Fatalf("StartTestCycle() error = %v", err)
	}
	a, ok, err := st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("AlarmByChat = (ok=%v, err=%v)", ok, err)
	}
	if !a.Deadline.Equal(t7Time(2026, 12, 24, 0, 2, 0)) {
		t.Fatalf("deadline = %v, want next-day 00:02", a.Deadline)
	}

	t7Tick(t, eng, u, empty, false, time.Time{}, t7Time(2026, 12, 23, 23, 59, 0))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("messages at 23:59 = %d, want 1", n)
	}
	t7Tick(t, eng, u, empty, false, time.Time{}, t7Time(2026, 12, 24, 0, 0, 0))
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 2 {
		t.Fatalf("messages at 00:00 = %d, want 2", len(msgs))
	}
	if !strings.HasSuffix(msgs[1].text, "Осталось 2 мин") {
		t.Errorf("midnight test text = %q, want %q suffix", msgs[1].text, "Осталось 2 мин")
	}
	t7Tick(t, eng, u, empty, false, time.Time{}, t7Time(2026, 12, 24, 0, 2, 0))
	if n := len(send.forChat(u.ChatID)); n != 2 {
		t.Fatalf("messages at deadline = %d, want 2 (no send)", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat at deadline = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}

func TestEngineStaleWarning(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})
	staleFrom := time.Date(2026, 12, 23, 6, 5, 0, 0, time.UTC) // 09:05 MSK

	// Stale real cycle: suffix on first and repeated sends.
	u := t7User("first", 10)
	now := t7Time(2026, 12, 23, 12, 10, 0)
	t7Tick(t, eng, u, sched, true, staleFrom, now)
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 {
		t.Fatalf("stale first messages = %d, want 1", len(msgs))
	}
	base := CycleText(false, true, u.GroupCode, sched.LessonsOn(now)[0], u.OffsetMin, now)
	if msgs[0].text != base+" ⚠ данные от 09:05 МСК\n" {
		t.Errorf("stale first text = %q, want %q", msgs[0].text, base+" ⚠ данные от 09:05 МСК\n")
	}
	next := t7Time(2026, 12, 23, 12, 11, 0)
	t7Tick(t, eng, u, sched, true, staleFrom, next)
	msgs = send.forChat(u.ChatID)
	if len(msgs) != 2 {
		t.Fatalf("stale repeat messages = %d, want 2", len(msgs))
	}
	baseNext := CycleText(false, true, u.GroupCode, sched.LessonsOn(next)[0], u.OffsetMin, next)
	if msgs[1].text != baseNext+" ⚠ данные от 09:05 МСК\n" {
		t.Errorf("stale repeat text = %q, want %q", msgs[1].text, baseNext+" ⚠ данные от 09:05 МСК\n")
	}

	// Fresh real cycle: no suffix.
	fresh := t7User("first", 10)
	fresh.ChatID = 2002
	t7Tick(t, eng, fresh, sched, false, staleFrom, now)
	freshMsgs := send.forChat(fresh.ChatID)
	if len(freshMsgs) != 1 {
		t.Fatalf("fresh messages = %d, want 1", len(freshMsgs))
	}
	if freshMsgs[0].text != base+"\n" {
		t.Errorf("fresh text = %q, want %q", freshMsgs[0].text, base+"\n")
	}
	if strings.Contains(freshMsgs[0].text, "⚠") {
		t.Errorf("fresh text = %q, must not contain stale warning", freshMsgs[0].text)
	}

	// Test cycle: never gets the stale suffix.
	testUser := t7User("first", 10)
	testUser.ChatID = 3003
	testStart := t7Time(2026, 12, 23, 12, 10, 0)
	if err := eng.StartTestCycle(testUser, time.Minute, testStart); err != nil {
		t.Fatalf("StartTestCycle() error = %v", err)
	}
	t7Tick(t, eng, testUser, sched, true, staleFrom, testStart.Add(time.Minute))
	testMsgs := send.forChat(testUser.ChatID)
	if len(testMsgs) != 1 {
		t.Fatalf("stale test messages = %d, want 1", len(testMsgs))
	}
	wantTest := "🧪 Тест TgNotifBot: уведомления доходят, кнопка работает. Осталось 3 мин"
	if testMsgs[0].text != wantTest {
		t.Errorf("stale test text = %q, want %q", testMsgs[0].text, wantTest)
	}
	if strings.Contains(testMsgs[0].text, "⚠") {
		t.Errorf("stale test text = %q, must not contain stale warning", testMsgs[0].text)
	}
}

type t11CancelSender struct {
	mu      sync.Mutex
	msgs    []t7Sent
	once    sync.Once
	enter   chan struct{}
	release chan struct{}
}

func (s *t11CancelSender) SendAlarm(chatID, threadID int64, text, ackToken, ackLabel string) error {
	s.mu.Lock()
	s.msgs = append(s.msgs, t7Sent{chatID: chatID, threadID: threadID, text: text, token: ackToken, label: ackLabel})
	s.mu.Unlock()
	s.once.Do(func() {
		close(s.enter)
		<-s.release
	})
	return nil
}

func (s *t11CancelSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.msgs)
}

func TestEngineCancelSerializesWithInFlightTick(t *testing.T) {
	st := t7NewStore(t)
	send := &t11CancelSender{enter: make(chan struct{}), release: make(chan struct{})}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7User("first", 10)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})
	now := t7Time(2026, 12, 23, 12, 10, 0)

	tickDone := make(chan error, 1)
	go func() {
		tickDone <- eng.TickUser(context.Background(), u, sched, false, time.Time{}, now)
	}()
	select {
	case <-send.enter:
	case <-time.After(2 * time.Second):
		t.Fatal("TickUser did not reach SendAlarm")
	}

	// Ack/Cancel arrives while TickUser is still inside SendAlarm.
	cancelDone := make(chan error, 1)
	go func() {
		cancelDone <- eng.Cancel(u.ChatID)
	}()
	select {
	case err := <-cancelDone:
		t.Fatalf("Cancel returned while TickUser was in flight (err=%v), want it serialized", err)
	case <-time.After(30 * time.Millisecond):
	}

	close(send.release)
	select {
	case err := <-tickDone:
		if err != nil {
			t.Fatalf("TickUser() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("TickUser did not finish")
	}
	select {
	case err := <-cancelDone:
		if err != nil {
			t.Fatalf("Cancel() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Cancel did not finish after TickUser")
	}

	if a, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("alarm after cancel = (ok=%v, err=%v, alarm=%+v), want absent (no resurrect)", ok, err, a)
	}
	eng.mu.Lock()
	sup, hasSup := eng.suppressed[u.ChatID]
	supCount := len(eng.suppressed)
	eng.mu.Unlock()
	if !hasSup {
		t.Fatal("suppressed after cancel = missing, want muted target key")
	}
	if supCount != 1 {
		t.Errorf("suppressed entries after cancel = %d, want 1", supCount)
	}
	wantStart := t7Time(2026, 12, 23, 12, 20, 0)
	wantEnd := t7Time(2026, 12, 23, 13, 50, 0)
	if sup.slot != 3 || !sup.start.Equal(wantStart) || !sup.end.Equal(wantEnd) {
		t.Errorf("suppressed key after cancel = %+v, want slot 3 start %v end %v", sup, wantStart, wantEnd)
	}
	if n := send.count(); n != 1 {
		t.Fatalf("SendAlarm calls = %d, want 1", n)
	}
}

func TestEngineCancelMutesTargetUntilEndAndAllowsOtherPair(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7User("all", 10)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {
			"3": t7Lesson("Первая пара", "А"),
			"4": t7Lesson("Вторая пара", "Б"),
		},
	})
	now := t7Time(2026, 12, 23, 12, 10, 0)
	t7Tick(t, eng, u, sched, false, time.Time{}, now)
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 || !strings.Contains(msgs[0].text, "пара 3 в 12:20") {
		t.Fatalf("messages after first cycle = %d (first %q), want 1 for slot 3", len(msgs), firstText(msgs))
	}

	if err := eng.Cancel(u.ChatID); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat after cancel = (ok=%v, err=%v), want absent", ok, err)
	}
	eng.mu.Lock()
	sup, hasSup := eng.suppressed[u.ChatID]
	eng.mu.Unlock()
	if !hasSup || sup.slot != 3 {
		t.Fatalf("suppressed after cancel = (%+v, ok=%v), want slot 3 muted key", sup, hasSup)
	}

	// Same open window, 30 s later: the cancelled target stays muted.
	t7Tick(t, eng, u, sched, false, time.Time{}, now.Add(30*time.Second))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("messages after cancel + tick in same window = %d, want 1 (muted)", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat after cancel + tick in same window = (ok=%v, err=%v), want absent", ok, err)
	}

	// A different pair whose window opens later still gets a fresh cycle.
	later := t7Time(2026, 12, 23, 14, 20, 0)
	t7Tick(t, eng, u, sched, false, time.Time{}, later)
	msgs = send.forChat(u.ChatID)
	if len(msgs) != 2 {
		t.Fatalf("messages after next pair window = %d, want 2", len(msgs))
	}
	if !strings.Contains(msgs[1].text, "пара 4 в 14:30") {
		t.Errorf("next pair text = %q, want slot 4 at 14:30", msgs[1].text)
	}
	a, ok, err := st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("AlarmByChat after next pair starts = (ok=%v, err=%v), want active slot 4 cycle", ok, err)
	}
	if a.Slot != 4 {
		t.Errorf("alarm slot after next pair starts = %d, want 4", a.Slot)
	}
}

// A cycle is only created strictly before the lesson end. In mode first a
// tick exactly at End still finds the first lesson of the day as its target,
// but the cycle would already be expired: no message and no row.
func TestEngineNoCycleAtExactLessonEnd(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7User("first", 60)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"7": t7Lesson("Вечерняя пара", "Ауд. 101")},
	})

	// Evening pair 19:30–21:00: its window has been open since 18:30.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 21, 0, 0))
	if n := len(send.forChat(u.ChatID)); n != 0 {
		t.Fatalf("messages at lesson end = %d, want 0", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat at lesson end = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	// One tick earlier the same window still starts a cycle.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 20, 59, 30))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("messages before lesson end = %d, want 1", n)
	}
}

func t7GroupUser(mode string, offsetMin int, chatID int64) store.User {
	u := t7User(mode, offsetMin)
	u.ChatID = chatID
	return u
}

func TestEngineGroupSingleSendCycle(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7GroupUser("all", 10, -1001)
	link := "https://meet.example/abc"
	lesson := t7Lesson("Проектная деятельность", "ПД")
	lesson.ELink = &link
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": lesson},
	})

	// Before the window opens: nothing happens.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 9, 0))
	if n := len(send.forChat(u.ChatID)); n != 0 {
		t.Fatalf("group messages before window = %d, want 0", n)
	}

	// At window open (T-10): exactly one immediate send, no button, link last line.
	now := t7Time(2026, 12, 23, 12, 10, 0)
	t7Tick(t, eng, u, sched, false, time.Time{}, now)
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 {
		t.Fatalf("group messages at window open = %d, want 1", len(msgs))
	}
	wantText := CycleText(false, true, u.GroupCode, sched.LessonsOn(now)[0], u.OffsetMin, now) + "\n🔗 " + link + "\n"
	if msgs[0].text != wantText {
		t.Errorf("group first text = %q, want %q", msgs[0].text, wantText)
	}
	if msgs[0].label != "" {
		t.Errorf("group first label = %q, want empty (no button)", msgs[0].label)
	}
	if msgs[0].token == "" {
		t.Error("group ack token is empty")
	}

	a, ok, err := st.AlarmByChat(u.ChatID)
	if err != nil || !ok {
		t.Fatalf("group AlarmByChat after send = (ok=%v, err=%v), want (true, nil)", ok, err)
	}
	wantStart := t7Time(2026, 12, 23, 12, 20, 0)
	if !a.NextFireAt.Equal(wantStart) {
		t.Errorf("group NextFireAt = %v, want lesson start %v", a.NextFireAt, wantStart)
	}
	if !a.Deadline.Equal(wantStart) {
		t.Errorf("group Deadline = %v, want lesson start %v", a.Deadline, wantStart)
	}
	if a.Test {
		t.Error("group Alarm.Test = true, want false")
	}
	if a.AckToken != msgs[0].token {
		t.Errorf("group Alarm.AckToken = %q, want sent token %q", a.AckToken, msgs[0].token)
	}

	// Any tick before T: no repeat send.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 11, 0))
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 19, 59))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("group messages before T = %d, want 1", n)
	}

	// Tick at now >= T: row deleted without sending.
	t7Tick(t, eng, u, sched, false, time.Time{}, wantStart)
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("group messages at T = %d, want 1 (no send)", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("group AlarmByChat at T = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	// Later ticks do not recreate the expired group cycle.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 21, 0))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("group messages after T = %d, want 1", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("group AlarmByChat after T = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}

func TestEngineGroupAlertWithoutLink(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7GroupUser("all", 10, -1002)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})

	now := t7Time(2026, 12, 23, 12, 10, 0)
	t7Tick(t, eng, u, sched, false, time.Time{}, now)
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 {
		t.Fatalf("group messages without link = %d, want 1", len(msgs))
	}
	want := CycleText(false, true, u.GroupCode, sched.LessonsOn(now)[0], u.OffsetMin, now) + "\n"
	if msgs[0].text != want {
		t.Errorf("group text without link = %q, want %q", msgs[0].text, want)
	}
	if strings.Contains(msgs[0].text, "🔗") {
		t.Errorf("group text without link = %q, must not contain link line", msgs[0].text)
	}
	if msgs[0].label != "" {
		t.Errorf("group label = %q, want empty", msgs[0].label)
	}
}

func TestEnginePersonalAlertLinkLine(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})
	now := t7Time(2026, 12, 23, 12, 10, 0)

	// Personal user without a link: byte-for-byte legacy format, no link line.
	plain := t7User("first", 10)
	plain.ChatID = 1001
	t7Tick(t, eng, plain, sched, false, time.Time{}, now)
	plainMsgs := send.forChat(plain.ChatID)
	if len(plainMsgs) != 1 {
		t.Fatalf("personal messages without link = %d, want 1", len(plainMsgs))
	}
	wantPlain := CycleText(false, true, plain.GroupCode, sched.LessonsOn(now)[0], plain.OffsetMin, now) + "\n"
	if plainMsgs[0].text != wantPlain {
		t.Errorf("personal text without link = %q, want %q", plainMsgs[0].text, wantPlain)
	}
	if strings.Contains(plainMsgs[0].text, "🔗") {
		t.Errorf("personal text without link = %q, must not contain link line", plainMsgs[0].text)
	}
	if plainMsgs[0].label != "Я проснулся 🙌" {
		t.Errorf("personal label = %q, want %q", plainMsgs[0].label, "Я проснулся 🙌")
	}

	// Personal user with an auditory-title href: link appended as the last line
	// on both the first and repeated sends.
	withLink := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": {
			Sbj:      "Проектная деятельность",
			Location: "ПД",
			Df:       "2026-09-01",
			Dt:       "2027-01-10",
			Auditories: []schedule.Auditory{
				{Title: `<a href="https://webinar.example/room">📷 Webinar</a>`},
			},
		}},
	})
	linked := t7User("first", 10)
	linked.ChatID = 2002
	t7Tick(t, eng, linked, withLink, false, time.Time{}, now)
	firstMsgs := send.forChat(linked.ChatID)
	if len(firstMsgs) != 1 {
		t.Fatalf("personal messages with link = %d, want 1", len(firstMsgs))
	}
	wantFirst := CycleText(false, true, linked.GroupCode, withLink.LessonsOn(now)[0], linked.OffsetMin, now) + "\n🔗 https://webinar.example/room\n"
	if firstMsgs[0].text != wantFirst {
		t.Errorf("personal first text with link = %q, want %q", firstMsgs[0].text, wantFirst)
	}
	trimmed := strings.TrimSuffix(firstMsgs[0].text, "\n")
	if last := trimmed[strings.LastIndex(trimmed, "\n")+1:]; last != "🔗 https://webinar.example/room" {
		t.Errorf("personal first last line = %q, want link line", last)
	}

	next := t7Time(2026, 12, 23, 12, 11, 0)
	t7Tick(t, eng, linked, withLink, false, time.Time{}, next)
	repeatMsgs := send.forChat(linked.ChatID)
	if len(repeatMsgs) != 2 {
		t.Fatalf("personal messages after repeat = %d, want 2", len(repeatMsgs))
	}
	wantRepeat := CycleText(false, true, linked.GroupCode, withLink.LessonsOn(next)[0], linked.OffsetMin, next) + "\n🔗 https://webinar.example/room\n"
	if repeatMsgs[1].text != wantRepeat {
		t.Errorf("personal repeat text with link = %q, want %q", repeatMsgs[1].text, wantRepeat)
	}
}

func TestGroupTestCyclePlainLabel(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7GroupUser("all", 10, -2002)
	empty := t7Sched(nil)

	start := t7Time(2026, 12, 23, 12, 11, 0)
	if err := eng.StartTestCycle(u, time.Minute, start); err != nil {
		t.Fatalf("StartTestCycle() error = %v", err)
	}
	t7Tick(t, eng, u, empty, false, time.Time{}, start.Add(time.Minute))
	msgs := send.forChat(u.ChatID)
	if len(msgs) != 1 {
		t.Fatalf("group test messages = %d, want 1", len(msgs))
	}
	want := "🧪 Тест TgNotifBot: уведомления доходят, кнопка работает. Осталось 3 мин"
	if msgs[0].text != want {
		t.Errorf("group test text = %q, want %q", msgs[0].text, want)
	}
	if msgs[0].label != "" {
		t.Errorf("group test label = %q, want empty (plain, no button)", msgs[0].label)
	}
	if strings.Contains(msgs[0].text, "🔗") {
		t.Errorf("group test text = %q, must not contain link line", msgs[0].text)
	}
}

func TestEngineGroupCancelMutesUntilStart(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7GroupUser("all", 10, -3003)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {
			"3": t7Lesson("Первая пара", "А"),
			"4": t7Lesson("Вторая пара", "Б"),
		},
	})

	now := t7Time(2026, 12, 23, 12, 10, 0)
	t7Tick(t, eng, u, sched, false, time.Time{}, now)
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("group messages after cycle start = %d, want 1", n)
	}

	if err := eng.Cancel(u.ChatID); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat after group cancel = (ok=%v, err=%v), want absent", ok, err)
	}

	// Ticks in the same window after cancel stay muted (no re-creation).
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 11, 0))
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 15, 0))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("group messages after cancel + tick in window = %d, want 1 (muted)", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat after cancel + tick in window = (ok=%v, err=%v), want absent", ok, err)
	}

	// At and after the lesson start the expired target is still not re-created.
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 20, 0))
	t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 21, 0))
	if n := len(send.forChat(u.ChatID)); n != 1 {
		t.Fatalf("group messages at/after Start = %d, want 1 (no re-creation)", n)
	}
	if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
		t.Fatalf("AlarmByChat at/after Start = (ok=%v, err=%v), want absent", ok, err)
	}
}

func TestEngineGroupZeroOffsetNeverStartsCycle(t *testing.T) {
	st := t7NewStore(t)
	send := &t7Sender{}
	eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
	u := t7GroupUser("all", 0, -4004)
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})

	for _, now := range []time.Time{
		t7Time(2026, 12, 23, 12, 10, 0),
		t7Time(2026, 12, 23, 12, 19, 59),
	} {
		t7Tick(t, eng, u, sched, false, time.Time{}, now)
		if n := len(send.forChat(u.ChatID)); n != 0 {
			t.Fatalf("group zero-offset messages at %v = %d, want 0", now, n)
		}
		if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
			t.Fatalf("group zero-offset AlarmByChat at %v = (ok=%v, err=%v), want absent", now, ok, err)
		}
	}
}

func TestWithTrailingNewline(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"plain", "plain\n"},
		{"plain\n", "plain\n"},
		{"line\n🔗 https://x", "line\n🔗 https://x\n"},
		{"line\n🔗 https://x\n", "line\n🔗 https://x\n"},
	}
	for _, tc := range cases {
		if got := withTrailingNewline(tc.in); got != tc.want {
			t.Errorf("withTrailingNewline(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
