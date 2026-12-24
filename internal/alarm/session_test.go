package alarm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/schedule"
)

func t18SessionSched(t *testing.T) *schedule.Schedule {
	t.Helper()
	ses, err := os.ReadFile(filepath.Join("..", "schedule", "testdata", "session.json"))
	if err != nil {
		t.Fatalf("read session fixture: %v", err)
	}
	sched, err := schedule.Parse("241-337", nil, ses)
	if err != nil {
		t.Fatalf("schedule.Parse() error = %v", err)
	}
	return sched
}

func TestCycleTextSessionBranch(t *testing.T) {
	dl := schedule.DayLesson{
		Date:  t7Time(2027, 1, 11, 0, 0, 0),
		Slot:  3,
		Start: t7Time(2027, 1, 11, 12, 20, 0),
		End:   t7Time(2027, 1, 11, 13, 50, 0),
		Lesson: schedule.Lesson{
			Sbj:      "Проектная деятельность",
			Type:     "Зачет",
			Location: "СДО (LMS)",
		},
	}

	now := t7Time(2027, 1, 11, 12, 10, 0)
	want := "🔔 241-337, сессия: 11 янв 2027, 12:20 — «Проектная деятельность» (Зачет), СДО (LMS). До начала 10 мин."
	got := CycleText(true, true, "241-337", dl, 10, now)
	if got != want {
		t.Errorf("CycleText(session) = %q, want %q", got, want)
	}
	if !strings.Contains(got, ", сессия: ") {
		t.Errorf("CycleText(session) = %q, want it to contain \", сессия: \"", got)
	}
	if strings.Contains(got, "пара") {
		t.Errorf("CycleText(session) = %q, must not contain \"пара\"", got)
	}

	late := t7Time(2027, 1, 11, 12, 25, 0)
	wantLate := "🔔 241-337, сессия: 11 янв 2027, 12:20 — «Проектная деятельность» (Зачет), СДО (LMS). До начала 0 мин."
	if got := CycleText(true, true, "241-337", dl, 10, late); got != wantLate {
		t.Errorf("CycleText(session, late) = %q, want %q", got, wantLate)
	}
}

func TestCycleTextSemesterRegressionByteForByte(t *testing.T) {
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
		t.Errorf("CycleText(semester) = %q, want %q", got, want)
	}
}

func TestEngineSessionPeriodTextsPersonalAndGroup(t *testing.T) {
	now := t7Time(2027, 1, 11, 12, 10, 0)
	sched := t18SessionSched(t)
	if !sched.SessionActive(now) {
		t.Fatalf("SessionActive(%v) = false, want true for fixture period", now)
	}
	dl := sched.LessonsOn(now)[0]

	t.Run("personal", func(t *testing.T) {
		st := t7NewStore(t)
		send := &t7Sender{}
		eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
		u := t7User("first", 10)

		t7Tick(t, eng, u, sched, false, time.Time{}, now)
		msgs := send.forChat(u.ChatID)
		if len(msgs) != 1 {
			t.Fatalf("personal session messages = %d, want 1", len(msgs))
		}
		want := CycleText(true, true, u.GroupCode, dl, u.OffsetMin, now) + "\n🔗 https://online.mospolytech.ru/\n"
		if msgs[0].text != want {
			t.Errorf("personal session text = %q, want %q", msgs[0].text, want)
		}
		if !strings.Contains(msgs[0].text, "сессия") {
			t.Errorf("personal session text = %q, want session wording", msgs[0].text)
		}
		if strings.Contains(msgs[0].text, "пара") {
			t.Errorf("personal session text = %q, must not contain \"пара\"", msgs[0].text)
		}
		if msgs[0].label != ackLabelOther {
			t.Errorf("personal session label = %q, want %q (not the semester first-pair label)", msgs[0].label, ackLabelOther)
		}

		// Active cycle repeat path also uses the session wording.
		next := now.Add(time.Minute)
		t7Tick(t, eng, u, sched, false, time.Time{}, next)
		msgs = send.forChat(u.ChatID)
		if len(msgs) != 2 {
			t.Fatalf("personal session messages after repeat = %d, want 2", len(msgs))
		}
		wantNext := CycleText(true, true, u.GroupCode, dl, u.OffsetMin, next) + "\n🔗 https://online.mospolytech.ru/\n"
		if msgs[1].text != wantNext {
			t.Errorf("personal session repeat text = %q, want %q", msgs[1].text, wantNext)
		}
	})

	t.Run("group", func(t *testing.T) {
		st := t7NewStore(t)
		send := &t7Sender{}
		eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
		u := t7GroupUser("all", 10, -100300)

		t7Tick(t, eng, u, sched, false, time.Time{}, now)
		msgs := send.forChat(u.ChatID)
		if len(msgs) != 1 {
			t.Fatalf("group session messages = %d, want 1", len(msgs))
		}
		want := CycleText(true, true, u.GroupCode, dl, u.OffsetMin, now) + "\n🔗 https://online.mospolytech.ru/\n"
		if msgs[0].text != want {
			t.Errorf("group session text = %q, want %q", msgs[0].text, want)
		}
		if !strings.Contains(msgs[0].text, "сессия") || strings.Contains(msgs[0].text, "пара") {
			t.Errorf("group session text = %q, want session wording without \"пара\"", msgs[0].text)
		}
		if msgs[0].label != "" {
			t.Errorf("group session label = %q, want empty (no button)", msgs[0].label)
		}
	})

	t.Run("outside_session_period_uses_semester", func(t *testing.T) {
		st := t7NewStore(t)
		send := &t7Sender{}
		eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
		u := t7User("first", 10)
		// 2026-12-18 is Friday in semester.json; session is inactive.
		semNow := t7Time(2026, 12, 18, 12, 10, 0)
		sem, err := schedule.Parse("241-337", mustRead(t, "semester.json"), mustRead(t, "session.json"))
		if err != nil {
			t.Fatalf("schedule.Parse() error = %v", err)
		}
		t7Tick(t, eng, u, sem, false, time.Time{}, semNow)
		msgs := send.forChat(u.ChatID)
		if len(msgs) != 1 {
			t.Fatalf("semester messages = %d, want 1", len(msgs))
		}
		if !strings.Contains(msgs[0].text, "пара 3") || strings.Contains(msgs[0].text, "сессия") {
			t.Errorf("semester text = %q, want semester wording with пара", msgs[0].text)
		}
	})
}

func TestEngineModeSessionOnly(t *testing.T) {
	sched, err := schedule.Parse("241-337", mustRead(t, "semester.json"), mustRead(t, "session.json"))
	if err != nil {
		t.Fatalf("schedule.Parse() error = %v", err)
	}

	t.Run("inside_session_period_behaves_like_all", func(t *testing.T) {
		now := t7Time(2027, 1, 12, 12, 10, 0)
		if !sched.SessionActive(now) {
			t.Fatalf("SessionActive(%v) = false, want true for fixture period", now)
		}
		st := t7NewStore(t)
		send := &t7Sender{}
		eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
		u := t7User("session", 10)

		t7Tick(t, eng, u, sched, false, time.Time{}, now)
		msgs := send.forChat(u.ChatID)
		if len(msgs) != 1 {
			t.Fatalf("session mode messages in window = %d, want 1", len(msgs))
		}
		if !strings.Contains(msgs[0].text, "сессия:") {
			t.Errorf("session mode message = %q, want session wording", msgs[0].text)
		}
		if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || !ok {
			t.Fatalf("AlarmByChat after session mode tick = (ok=%v, err=%v), want active cycle", ok, err)
		}

		// Active cycle keeps normal repeat logic.
		t7Tick(t, eng, u, sched, false, time.Time{}, now.Add(time.Minute))
		if msgs := send.forChat(u.ChatID); len(msgs) != 2 {
			t.Errorf("session mode messages after repeat = %d, want 2", len(msgs))
		}
	})

	t.Run("outside_session_period_silent", func(t *testing.T) {
		semNow := t7Time(2026, 12, 18, 12, 10, 0)
		if sched.SessionActive(semNow) {
			t.Fatalf("SessionActive(%v) = true, want false outside fixture period", semNow)
		}
		st := t7NewStore(t)
		send := &t7Sender{}
		eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
		u := t7User("session", 10)

		t7Tick(t, eng, u, sched, false, time.Time{}, semNow)
		if msgs := send.forChat(u.ChatID); len(msgs) != 0 {
			t.Errorf("session mode messages outside period = %d, want 0", len(msgs))
		}
		if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || ok {
			t.Errorf("AlarmByChat outside period = (ok=%v, err=%v), want absent", ok, err)
		}
	})

	t.Run("first_and_all_regression", func(t *testing.T) {
		semNow := t7Time(2026, 12, 18, 12, 10, 0)
		for _, mode := range []string{"first", "all"} {
			t.Run(mode, func(t *testing.T) {
				st := t7NewStore(t)
				send := &t7Sender{}
				eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
				u := t7User(mode, 10)

				t7Tick(t, eng, u, sched, false, time.Time{}, semNow)
				if msgs := send.forChat(u.ChatID); len(msgs) != 1 {
					t.Errorf("mode %s messages outside session = %d, want 1", mode, len(msgs))
				}
				if _, ok, err := st.AlarmByChat(u.ChatID); err != nil || !ok {
					t.Errorf("mode %s AlarmByChat = (ok=%v, err=%v), want active cycle", mode, ok, err)
				}
			})
		}
	})
}

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "schedule", "testdata", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return b
}
