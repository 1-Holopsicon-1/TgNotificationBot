package schedule

import (
	"strings"
	"testing"
	"time"
)

func TestSessionActive(t *testing.T) {
	sched := fixtureSchedule(t)
	cases := []struct {
		name string
		now  time.Time
		want bool
	}{
		{"start_of_period", time.Date(2027, 1, 11, 0, 0, 0, 0, mskTestZone), true},
		{"middle_of_period", time.Date(2027, 1, 15, 12, 0, 0, 0, mskTestZone), true},
		{"end_of_period", time.Date(2027, 1, 23, 23, 59, 0, 0, mskTestZone), true},
		{"day_before_period", time.Date(2027, 1, 10, 23, 59, 0, 0, mskTestZone), false},
		{"day_after_period", time.Date(2027, 1, 24, 0, 0, 0, 0, mskTestZone), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sched.SessionActive(tc.now); got != tc.want {
				t.Errorf("SessionActive(%v) = %v, want %v", tc.now, got, tc.want)
			}
		})
	}

	t.Run("msk_boundary_from_utc", func(t *testing.T) {
		// 2027-01-10 21:00 UTC is 2027-01-11 00:00 MSK: inside the period.
		utc := time.Date(2027, 1, 10, 21, 0, 0, 0, time.UTC)
		if !sched.SessionActive(utc) {
			t.Errorf("SessionActive(%v) = false, want true (MSK date is 2027-01-11)", utc)
		}
	})

	t.Run("is_session_false", func(t *testing.T) {
		s := fixtureSchedule(t)
		s.Ses.IsSession = false
		if s.SessionActive(time.Date(2027, 1, 15, 12, 0, 0, 0, mskTestZone)) {
			t.Error("SessionActive() = true with Ses.IsSession=false, want false")
		}
	})

	t.Run("broken_dates", func(t *testing.T) {
		for name, mutate := range map[string]func(group map[string]any){
			"bad_from": func(g map[string]any) { g["dateFrom"] = "not-a-date" },
			"bad_to":   func(g map[string]any) { g["dateTo"] = "2027-13-40" },
			"empty":    func(g map[string]any) { g["dateFrom"] = ""; g["dateTo"] = "" },
		} {
			t.Run(name, func(t *testing.T) {
				ses := mutateSessionGroup(t, loadFixture(t, "session.json"), mutate)
				s := mustSchedule(t, loadFixture(t, "semester.json"), ses)
				if s.SessionActive(time.Date(2027, 1, 15, 12, 0, 0, 0, mskTestZone)) {
					t.Error("SessionActive() = true with broken dates, want false")
				}
			})
		}
	})

	t.Run("nil_receiver", func(t *testing.T) {
		var s *Schedule
		if s.SessionActive(time.Date(2027, 1, 15, 12, 0, 0, 0, mskTestZone)) {
			t.Error("nil.SessionActive() = true, want false")
		}
		if got := s.SessionList(); len(got) != 0 {
			t.Errorf("nil.SessionList() len = %d, want 0", len(got))
		}
	})
}

func TestSessionListFixture(t *testing.T) {
	sched := fixtureSchedule(t)
	ls := sched.SessionList()
	if len(ls) != 19 {
		t.Fatalf("SessionList() len = %d, want 19", len(ls))
	}

	first := ls[0]
	if got := first.Date.Format("2006-01-02"); got != "2027-01-11" {
		t.Errorf("first.Date = %s, want 2027-01-11", got)
	}
	if first.Slot != 3 {
		t.Errorf("first.Slot = %d, want 3", first.Slot)
	}
	wantStart := time.Date(2027, 1, 11, 12, 20, 0, 0, mskTestZone)
	wantEnd := time.Date(2027, 1, 11, 13, 50, 0, 0, mskTestZone)
	if !first.Start.Equal(wantStart) {
		t.Errorf("first.Start = %v, want %v", first.Start, wantStart)
	}
	if !first.End.Equal(wantEnd) {
		t.Errorf("first.End = %v, want %v", first.End, wantEnd)
	}
	url, has := first.Lesson.Link()
	if !has || !strings.Contains(url, "online.mospolytech.ru") {
		t.Errorf("first.Lesson.Link() = (%q, %v), want online.mospolytech.ru link", url, has)
	}

	// Sorted by (date, slot): 12 Jan has slots 3 then 4.
	if got := ls[1].Date.Format("2006-01-02"); got != "2027-01-12" || ls[1].Slot != 3 {
		t.Errorf("second lesson = (%s, slot %d), want (2027-01-12, 3)", got, ls[1].Slot)
	}
	if got := ls[2].Date.Format("2006-01-02"); got != "2027-01-12" || ls[2].Slot != 4 {
		t.Errorf("third lesson = (%s, slot %d), want (2027-01-12, 4)", got, ls[2].Slot)
	}
	for i := 1; i < len(ls); i++ {
		prev, cur := ls[i-1], ls[i]
		if cur.Date.Before(prev.Date) {
			t.Errorf("lesson %d date %s precedes previous %s", i, cur.Date.Format("2006-01-02"), prev.Date.Format("2006-01-02"))
		}
		if cur.Date.Equal(prev.Date) && cur.Slot < prev.Slot {
			t.Errorf("lesson %d slot %d < previous slot %d on %s", i, cur.Slot, prev.Slot, cur.Date.Format("2006-01-02"))
		}
	}
}

func TestSessionListNilAndEmptyGrids(t *testing.T) {
	for name, s := range map[string]*Schedule{
		"nil_schedule": nil,
		"nil_grid": {Ses: Response{
			IsSession: true,
			Grid:      nil,
			Group:     GroupInfo{Title: "241-337", DateFrom: "2027-01-11", DateTo: "2027-01-23", Evening: 0},
		}},
		"empty_slots": {Ses: Response{
			IsSession: true,
			Grid: map[string]map[string][]Lesson{
				"2027-01-11": {"1": {}, "3": {}},
				"bad-date":   {"1": {{Sbj: "x"}}},
			},
			Group: GroupInfo{Title: "241-337", Evening: 0},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := s.SessionList(); len(got) != 0 {
				t.Errorf("SessionList() = %v, want empty", got)
			}
		})
	}
}
