package config

import (
	"errors"
	"os"
)

const (
	defaultDBPath   = "./tgnotifbot.db"
	defaultLogLevel = "info"
)

// Config holds runtime settings loaded from the environment.
type Config struct {
	Token    string
	DBPath   string
	LogLevel string
}

// Load reads BOT_TOKEN (required), NOTIF_DB (default ./tgnotifbot.db) and
// NOTIF_LOG_LEVEL (default info) from the environment.
func Load() (Config, error) {
	token, ok := os.LookupEnv("BOT_TOKEN")
	if !ok || token == "" {
		return Config{}, errors.New("BOT_TOKEN is required")
	}

	dbPath, ok := os.LookupEnv("NOTIF_DB")
	if !ok || dbPath == "" {
		dbPath = defaultDBPath
	}

	logLevel, ok := os.LookupEnv("NOTIF_LOG_LEVEL")
	if !ok || logLevel == "" {
		logLevel = defaultLogLevel
	}

	return Config{
		Token:    token,
		DBPath:   dbPath,
		LogLevel: logLevel,
	}, nil
}
