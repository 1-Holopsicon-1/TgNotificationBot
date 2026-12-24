package main

import (
	"log/slog"
	"testing"
)

func TestParseLogLevel(t *testing.T) {
	cases := []struct {
		in    string
		level slog.Level
		ok    bool
	}{
		{"info", slog.LevelInfo, true},
		{"debug", slog.LevelDebug, true},
		{"warn", slog.LevelWarn, true},
		{"error", slog.LevelError, true},
		{"verbose", slog.LevelWarn, false},
		{"", slog.LevelWarn, false},
	}
	for _, tc := range cases {
		level, ok := parseLogLevel(tc.in)
		if level != tc.level || ok != tc.ok {
			t.Errorf("parseLogLevel(%q) = (%v, %v), want (%v, %v)", tc.in, level, ok, tc.level, tc.ok)
		}
	}
}
