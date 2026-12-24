package schedule

import (
	"testing"
	"time"
)

func TestWeekStartMSK(t *testing.T) {
	msk := time.FixedZone("MSK", 3*60*60)
	utc := time.UTC

	cases := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{
			name: "wednesday afternoon",
			now:  time.Date(2026, 12, 23, 15, 0, 0, 0, msk),
			want: time.Date(2026, 12, 21, 0, 0, 0, 0, msk),
		},
		{
			name: "sunday last minute",
			now:  time.Date(2026, 12, 27, 23, 59, 0, 0, msk),
			want: time.Date(2026, 12, 21, 0, 0, 0, 0, msk),
		},
		{
			name: "monday midnight",
			now:  time.Date(2026, 12, 21, 0, 0, 0, 0, msk),
			want: time.Date(2026, 12, 21, 0, 0, 0, 0, msk),
		},
		{
			name: "UTC sunday evening is already monday in MSK",
			now:  time.Date(2026, 12, 27, 22, 30, 0, 0, utc),
			want: time.Date(2026, 12, 28, 0, 0, 0, 0, msk),
		},
		{
			name: "UTC sunday 20:59 is still sunday 23:59 MSK",
			now:  time.Date(2026, 12, 20, 20, 59, 0, 0, utc),
			want: time.Date(2026, 12, 14, 0, 0, 0, 0, msk),
		},
		{
			name: "UTC sunday 21:30 is monday 00:30 MSK",
			now:  time.Date(2026, 12, 20, 21, 30, 0, 0, utc),
			want: time.Date(2026, 12, 21, 0, 0, 0, 0, msk),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := WeekStartMSK(tc.now)
			if !got.Equal(tc.want) {
				t.Errorf("WeekStartMSK(%v) = %v, want %v", tc.now, got, tc.want)
			}
			if got.Format("2006-01-02 15:04 -0700") != tc.want.Format("2006-01-02 15:04 -0700") {
				t.Errorf("WeekStartMSK(%v) wall time = %q, want MSK Monday midnight %q",
					tc.now, got.Format("2006-01-02 15:04 -0700"), tc.want.Format("2006-01-02 15:04 -0700"))
			}
		})
	}
}
