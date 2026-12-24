package config

import (
	"os"
	"testing"
)

func unsetenv(t *testing.T, key string) {
	t.Helper()
	old, ok := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
	t.Cleanup(func() {
		if ok {
			_ = os.Setenv(key, old)
		} else {
			_ = os.Unsetenv(key)
		}
	})
}

func TestLoadRequiresBotToken(t *testing.T) {
	unsetenv(t, "BOT_TOKEN")
	unsetenv(t, "NOTIF_DB")
	unsetenv(t, "NOTIF_LOG_LEVEL")

	if _, err := Load(); err == nil {
		t.Fatal("Load() without BOT_TOKEN: got nil error, want error")
	}
}

func TestLoadTokenAndDB(t *testing.T) {
	t.Setenv("BOT_TOKEN", "t")
	t.Setenv("NOTIF_DB", "/tmp/x.db")
	unsetenv(t, "NOTIF_LOG_LEVEL")

	got, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	want := Config{Token: "t", DBPath: "/tmp/x.db", LogLevel: "info"}
	if got != want {
		t.Fatalf("Load() = %+v, want %+v", got, want)
	}
}

func TestLoadLogLevel(t *testing.T) {
	t.Setenv("BOT_TOKEN", "t")
	t.Setenv("NOTIF_LOG_LEVEL", "debug")
	unsetenv(t, "NOTIF_DB")

	got, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	want := Config{Token: "t", DBPath: "./tgnotifbot.db", LogLevel: "debug"}
	if got != want {
		t.Fatalf("Load() = %+v, want %+v", got, want)
	}
}
