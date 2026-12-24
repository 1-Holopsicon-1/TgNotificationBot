package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata"

	"github.com/holopsicon/tgnotifbot/internal/alarm"
	"github.com/holopsicon/tgnotifbot/internal/clock"
	"github.com/holopsicon/tgnotifbot/internal/config"
	"github.com/holopsicon/tgnotifbot/internal/diff"
	"github.com/holopsicon/tgnotifbot/internal/schedule"
	"github.com/holopsicon/tgnotifbot/internal/store"
	"github.com/holopsicon/tgnotifbot/internal/telegram"
)

// parseLogLevel maps NOTIF_LOG_LEVEL onto a slog level. Unknown values fall
// back to warn with ok=false so the caller can log a warning.
func parseLogLevel(s string) (slog.Level, bool) {
	switch s {
	case "info":
		return slog.LevelInfo, true
	case "debug":
		return slog.LevelDebug, true
	case "warn":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	default:
		return slog.LevelWarn, false
	}
}

func main() {
	os.Exit(run())
}

func run() int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	level, known := parseLogLevel(cfg.LogLevel)
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
	if !known {
		slog.Warn("unknown NOTIF_LOG_LEVEL, falling back to warn", "value", cfg.LogLevel)
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		slog.Error("open store", "db", cfg.DBPath, "err", err)
		return 1
	}
	defer func() {
		if err := st.Close(); err != nil {
			slog.Error("close store", "err", err)
		}
	}()

	cl := clock.RealClock{}
	cli := schedule.NewClient()
	cache := schedule.NewCache(cli, st, cl)

	api, err := telegram.NewAPI(cfg.Token)
	if err != nil {
		slog.Error("telegram api init failed", "err", err)
		return 1
	}

	sender := telegram.NewSender(api)
	eng := alarm.Engine{St: st, Send: sender, Cl: cl}
	bot := telegram.NewBot(api, st, cache, &eng)

	runner := alarm.NewRunner(&eng, cache, st, cl)
	poller := diff.NewPoller(cli, st, sender, cl)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if err := runner.Recover(ctx); err != nil {
		slog.Warn("recover alarms: partial", "err", err)
	}

	go runner.Run(ctx)
	go poller.Run(ctx)

	slog.Info("tgnotifbot started")
	bot.Run(ctx)

	runner.Stop()
	poller.Stop()
	slog.Info("shutdown complete")
	return 0
}
