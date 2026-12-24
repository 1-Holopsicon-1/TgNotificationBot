package schedule

import (
	"fmt"
	"testing"
	"time"
)

var mskTestZone = time.FixedZone("MSK", 3*60*60)

func TestBellTable(t *testing.T) {
	day := time.Date(2026, 12, 23, 0, 0, 0, 0, mskTestZone)
	tests := []struct {
		evening int
		slot    int
		start   string
		end     string
	}{
		{0, 1, "9:00", "10:30"},
		{0, 2, "10:40", "12:10"},
		{0, 3, "12:20", "13:50"},
		{0, 4, "14:30", "16:00"},
		{0, 5, "16:10", "17:40"},
		{0, 6, "17:50", "19:20"},
		{0, 7, "19:30", "21:00"},
		{1, 1, "9:00", "10:30"},
		{1, 2, "10:40", "12:10"},
		{1, 3, "12:20", "13:50"},
		{1, 4, "14:30", "16:00"},
		{1, 5, "16:10", "17:40"},
		{1, 6, "18:20", "19:40"},
		{1, 7, "19:50", "21:10"},
		{2, 1, "9:00", "10:30"},
		{2, 2, "10:40", "12:10"},
		{2, 3, "12:20", "13:50"},
		{2, 4, "14:30", "16:00"},
		{2, 5, "16:10", "17:40"},
		{2, 6, "18:30", "20:00"},
		{2, 7, "20:10", "21:40"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("evening=%d/slot=%d", tt.evening, tt.slot), func(t *testing.T) {
			got, ok := Bell(tt.evening, tt.slot, day)
			if !ok {
				t.Fatalf("Bell(%d, %d, day) = false, want true", tt.evening, tt.slot)
			}

			wantStart := wantMoscow(t, tt.start)
			wantEnd := wantMoscow(t, tt.end)

			if !got.Start.Equal(wantStart) {
				t.Errorf("Start = %v, want %v", got.Start, wantStart)
			}
			if !got.End.Equal(wantEnd) {
				t.Errorf("End = %v, want %v", got.End, wantEnd)
			}
			if got.Start.Format("15:04") != wantStart.Format("15:04") {
				t.Errorf("Start wall clock = %s, want %s", got.Start.Format("15:04"), wantStart.Format("15:04"))
			}
			if _, offset := got.Start.Zone(); offset != 3*60*60 {
				t.Errorf("Start zone offset = %ds, want MSK (+10800s)", offset)
			}
		})
	}
}

func TestBellCommonSlotsAcrossEvenings(t *testing.T) {
	day := time.Date(2026, 12, 23, 0, 0, 0, 0, mskTestZone)
	for slot := 1; slot <= 5; slot++ {
		base, ok := Bell(0, slot, day)
		if !ok {
			t.Fatalf("Bell(0, %d, day) = false, want true", slot)
		}
		for evening := 1; evening <= 2; evening++ {
			got, ok := Bell(evening, slot, day)
			if !ok {
				t.Fatalf("Bell(%d, %d, day) = false, want true", evening, slot)
			}
			if !got.Start.Equal(base.Start) || !got.End.Equal(base.End) {
				t.Errorf("Bell(%d, %d) = %v–%v, want same as evening 0: %v–%v",
					evening, slot, got.Start, got.End, base.Start, base.End)
			}
		}
	}
}

func TestBellRejectsInvalidArguments(t *testing.T) {
	day := time.Date(2026, 12, 23, 0, 0, 0, 0, mskTestZone)
	tests := []struct {
		evening int
		slot    int
	}{
		{0, 0},
		{0, 8},
		{0, -1},
		{3, 1},
		{-1, 1},
	}
	for _, tt := range tests {
		if _, ok := Bell(tt.evening, tt.slot, day); ok {
			t.Errorf("Bell(%d, %d, day) = true, want false", tt.evening, tt.slot)
		}
	}
}

func TestBellConvertsDayToMoscow(t *testing.T) {
	// 2026-12-22 21:30 UTC is 2026-12-23 00:30 MSK.
	day := time.Date(2026, 12, 22, 21, 30, 0, 0, time.UTC)
	got, ok := Bell(0, 1, day)
	if !ok {
		t.Fatal("Bell(0, 1, day) = false, want true")
	}
	want := time.Date(2026, 12, 23, 9, 0, 0, 0, mskTestZone)
	if !got.Start.Equal(want) {
		t.Errorf("Start = %v, want %v (MSK date of day)", got.Start, want)
	}
}

func wantMoscow(t *testing.T, hhmm string) time.Time {
	t.Helper()
	parsed, err := time.ParseInLocation("15:04", hhmm, mskTestZone)
	if err != nil {
		t.Fatalf("parse %q: %v", hhmm, err)
	}
	return time.Date(2026, 12, 23, parsed.Hour(), parsed.Minute(), 0, 0, mskTestZone)
}
