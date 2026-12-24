package alarm

import (
	"testing"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/schedule"
)

func TestEngineConfigurableRepeatPeriod(t *testing.T) {
	sched := t7Sched(map[string]map[string]schedule.Lesson{
		"3": {"3": t7Lesson("Проектная деятельность", "ПД")},
	})

	t.Run("repeat_120_creation_and_repeat", func(t *testing.T) {
		st := t7NewStore(t)
		send := &t7Sender{}
		eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
		u := t7User("first", 10)
		u.RepeatSec = 120

		// Creation at window open 12:10:00.
		t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 10, 0))
		if n := len(send.forChat(u.ChatID)); n != 1 {
			t.Fatalf("messages after creation = %d, want 1", n)
		}
		a, ok, err := st.AlarmByChat(u.ChatID)
		if err != nil || !ok {
			t.Fatalf("AlarmByChat after creation = (ok=%v, err=%v)", ok, err)
		}
		if !a.NextFireAt.Equal(t7Time(2026, 12, 23, 12, 12, 0)) {
			t.Errorf("NextFireAt after creation = %v, want 12:12:00", a.NextFireAt)
		}

		// 119 s later (old 60 s point) must not repeat yet.
		t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 11, 59))
		if n := len(send.forChat(u.ChatID)); n != 1 {
			t.Fatalf("messages at +119s = %d, want 1", n)
		}

		// Second send at +120 s.
		t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 12, 0))
		if n := len(send.forChat(u.ChatID)); n != 2 {
			t.Fatalf("messages at +120s = %d, want 2", n)
		}
		a, ok, err = st.AlarmByChat(u.ChatID)
		if err != nil || !ok {
			t.Fatalf("AlarmByChat after second send = (ok=%v, err=%v)", ok, err)
		}
		if !a.NextFireAt.Equal(t7Time(2026, 12, 23, 12, 14, 0)) {
			t.Errorf("NextFireAt after second send = %v, want 12:14:00", a.NextFireAt)
		}

		// No repeat at 12:13:59, third send at 12:14:00.
		t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 13, 59))
		if n := len(send.forChat(u.ChatID)); n != 2 {
			t.Fatalf("messages at 12:13:59 = %d, want 2", n)
		}
		t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 14, 0))
		if n := len(send.forChat(u.ChatID)); n != 3 {
			t.Fatalf("messages at 12:14:00 = %d, want 3", n)
		}
	})

	t.Run("zero_repeat_defaults_to_60", func(t *testing.T) {
		st := t7NewStore(t)
		send := &t7Sender{}
		eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
		u := t7User("first", 10)
		u.RepeatSec = 0

		t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 10, 0))
		a, ok, err := st.AlarmByChat(u.ChatID)
		if err != nil || !ok {
			t.Fatalf("AlarmByChat after creation = (ok=%v, err=%v)", ok, err)
		}
		if !a.NextFireAt.Equal(t7Time(2026, 12, 23, 12, 11, 0)) {
			t.Errorf("NextFireAt after creation = %v, want 12:11:00", a.NextFireAt)
		}

		t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 10, 59))
		if n := len(send.forChat(u.ChatID)); n != 1 {
			t.Fatalf("messages at +59s = %d, want 1", n)
		}
		t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 11, 0))
		if n := len(send.forChat(u.ChatID)); n != 2 {
			t.Fatalf("messages at +60s = %d, want 2", n)
		}
		a, ok, err = st.AlarmByChat(u.ChatID)
		if err != nil || !ok {
			t.Fatalf("AlarmByChat after second send = (ok=%v, err=%v)", ok, err)
		}
		if !a.NextFireAt.Equal(t7Time(2026, 12, 23, 12, 12, 0)) {
			t.Errorf("NextFireAt after second send = %v, want 12:12:00", a.NextFireAt)
		}
	})

	t.Run("group_cycle_still_single_send_to_start", func(t *testing.T) {
		st := t7NewStore(t)
		send := &t7Sender{}
		eng := &Engine{St: st, Send: send, Cl: &t7Clock{}}
		u := t7User("all", 10)
		u.ChatID = -100500
		u.ThreadID = 7
		u.RepeatSec = 180

		t7Tick(t, eng, u, sched, false, time.Time{}, t7Time(2026, 12, 23, 12, 10, 0))
		if n := len(send.forChat(u.ChatID)); n != 1 {
			t.Fatalf("group messages after creation = %d, want 1", n)
		}
		a, ok, err := st.AlarmByChat(u.ChatID)
		if err != nil || !ok {
			t.Fatalf("AlarmByChat(group) = (ok=%v, err=%v)", ok, err)
		}
		wantStart := t7Time(2026, 12, 23, 12, 20, 0)
		if !a.NextFireAt.Equal(wantStart) || !a.Deadline.Equal(wantStart) {
			t.Errorf("group alarm = (next=%v, deadline=%v), want both %v", a.NextFireAt, a.Deadline, wantStart)
		}
	})
}
