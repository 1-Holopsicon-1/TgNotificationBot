package schedule

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return raw
}

func removeJSONField(t *testing.T, raw []byte, field string) []byte {
	t.Helper()
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("decode fixture as object: %v", err)
	}
	delete(obj, field)
	out, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("re-encode fixture: %v", err)
	}
	return out
}

func TestParseFixtures(t *testing.T) {
	sem := loadFixture(t, "semester.json")
	ses := loadFixture(t, "session.json")

	sched, err := Parse("241-337", sem, ses)
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	if sched == nil {
		t.Fatal("Parse() = nil, want non-nil schedule")
	}

	if got := sched.Ses.Group.Title; got != "241-337" {
		t.Errorf("Ses.Group.Title = %q, want %q", got, "241-337")
	}
	if !sched.Ses.IsSession {
		t.Error("Ses.IsSession = false, want true")
	}
	if sched.Sem.IsSession {
		t.Error("Sem.IsSession = true, want false")
	}

	sesSlot := sched.Ses.Grid["2027-01-11"]["3"]
	if len(sesSlot) == 0 {
		t.Fatalf("Ses.Grid[2027-01-11][3] is empty, want lesson")
	}
	if got := sesSlot[0].Sbj; got != "Проектная деятельность" {
		t.Errorf("Ses lesson sbj = %q, want %q", got, "Проектная деятельность")
	}

	semSlot := sched.Sem.Grid["1"]["3"]
	if len(semSlot) == 0 {
		t.Fatalf("Sem.Grid[1][3] is empty, want lesson")
	}
	if got := semSlot[0].Type; got != "Практика" {
		t.Errorf("Sem lesson type = %q, want %q", got, "Практика")
	}
	if got := sched.Sem.Group.Evening; got != 0 {
		t.Errorf("Sem.Group.Evening = %d, want 0", got)
	}
}

func TestParseTeachersFromObjects(t *testing.T) {
	sem := loadFixture(t, "semester.json")
	ses := loadFixture(t, "session.json")

	sched, err := Parse("241-337", sem, ses)
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}

	lessons := sched.Sem.Grid["2"]["5"]
	if len(lessons) == 0 {
		t.Fatalf("Sem.Grid[2][5] is empty, want lesson")
	}
	want := []string{"Семёнов Денис Владимирович", "Трунина Оксана Анатольевна"}
	if !slices.Equal(lessons[0].Teachers, want) {
		t.Errorf("lesson teachers = %v, want %v", lessons[0].Teachers, want)
	}
}

func TestParseBothInvalidJSON(t *testing.T) {
	sched, err := Parse("g", []byte("not json"), []byte("not json"))
	if err == nil {
		t.Fatal("Parse() error = nil, want error for two invalid payloads")
	}
	if sched != nil {
		t.Errorf("Parse() schedule = %+v, want nil on error", sched)
	}
}

func TestParseStatusOnly(t *testing.T) {
	payload := []byte(`{"status":"ok"}`)
	sched, err := Parse("g", payload, payload)
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	if sched == nil {
		t.Fatal("Parse() = nil, want non-nil schedule")
	}
	if sched.Sem.Grid == nil {
		t.Error("Sem.Grid = nil, want non-nil empty map")
	}
	if sched.Ses.Grid == nil {
		t.Error("Ses.Grid = nil, want non-nil empty map")
	}
	if len(sched.Sem.Grid) != 0 || len(sched.Ses.Grid) != 0 {
		t.Errorf("grids = %d/%d entries, want 0/0", len(sched.Sem.Grid), len(sched.Ses.Grid))
	}
}

func TestParseMissingGrid(t *testing.T) {
	sem := removeJSONField(t, loadFixture(t, "semester.json"), "grid")
	ses := loadFixture(t, "session.json")

	sched, err := Parse("241-337", sem, ses)
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	if sched.Sem.Grid == nil {
		t.Fatal("Sem.Grid = nil, want non-nil empty map")
	}
	if len(sched.Sem.Grid) != 0 {
		t.Errorf("Sem.Grid has %d entries, want 0", len(sched.Sem.Grid))
	}
	if got := sched.Sem.Group.Title; got != "241-337" {
		t.Errorf("Sem.Group.Title = %q, want %q", got, "241-337")
	}
}

func TestParseEmptyParts(t *testing.T) {
	cases := []struct {
		name     string
		sem, ses []byte
	}{
		{name: "nil both", sem: nil, ses: nil},
		{name: "empty both", sem: []byte{}, ses: []byte("  \n\t")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sched, err := Parse("g", tc.sem, tc.ses)
			if err != nil {
				t.Fatalf("Parse() error = %v, want nil", err)
			}
			if sched == nil {
				t.Fatal("Parse() = nil, want non-nil schedule")
			}
			if sched.Sem.Grid == nil || sched.Ses.Grid == nil {
				t.Fatalf("grids = %v/%v, want non-nil empty maps", sched.Sem.Grid, sched.Ses.Grid)
			}
		})
	}
}

func TestParseOneBrokenPartIsTolerated(t *testing.T) {
	ses := loadFixture(t, "session.json")
	sched, err := Parse("241-337", []byte("not json"), ses)
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil when one payload is valid", err)
	}
	if sched.Sem.Grid == nil || len(sched.Sem.Grid) != 0 {
		t.Errorf("Sem.Grid = %v, want non-nil empty map", sched.Sem.Grid)
	}
	slot := sched.Ses.Grid["2027-01-11"]["3"]
	if len(slot) == 0 {
		t.Fatalf("Ses.Grid[2027-01-11][3] is empty, want decoded session payload")
	}
}
