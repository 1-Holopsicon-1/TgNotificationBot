package telegram

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/alarm"
	"github.com/holopsicon/tgnotifbot/internal/clock"
	"github.com/holopsicon/tgnotifbot/internal/schedule"
	"github.com/holopsicon/tgnotifbot/internal/store"
)

const (
	defaultPollTimeout = 8
	defaultRetryDelay  = 3 * time.Second
)

// Bot routes Telegram updates to commands, callbacks and the group-input FSM.
type Bot struct {
	a     API
	st    *store.Store
	cache *schedule.Cache
	eng   *alarm.Engine

	// Cl supplies the current time for FSM timestamps, /today, /tomorrow, /week
	// and test-cycle starts. NewBot initializes it to clock.RealClock{}; tests may
	// replace it with a fake clock.
	Cl clock.Clock

	pollTimeout int
	retryDelay  time.Duration
}

// NewBot wires a Bot to the Telegram API, store, schedule cache and shared
// alarm engine.
func NewBot(a API, st *store.Store, cache *schedule.Cache, eng *alarm.Engine) *Bot {
	return &Bot{
		a:           a,
		st:          st,
		cache:       cache,
		eng:         eng,
		Cl:          clock.RealClock{},
		pollTimeout: defaultPollTimeout,
		retryDelay:  defaultRetryDelay,
	}
}

func (b *Bot) now() time.Time {
	if b.Cl == nil {
		return time.Now()
	}
	return b.Cl.Now()
}

// Handle dispatches one normalized update: callbacks to callback handlers,
// slash commands to command handlers, text while in await_group to the FSM,
// and any other text to the /help hint. Private chats and group chats/forum
// topics share the same routing; group-specific flows live in handlers.go
// and settings.go. Channel posts are never converted into updates (see
// api.go), so they never reach Handle. Unknown plain text in a group without
// an active dialog is ignored silently to avoid answering every group
// message.
func (b *Bot) Handle(ctx context.Context, u Update) error {
	if u.CallbackID != "" || u.CallbackData != "" {
		return b.handleCallback(ctx, u)
	}
	if cmd := commandOf(u.Text); cmd != "" {
		return b.handleCommand(ctx, u, cmd)
	}
	step, _, ok, err := b.st.DialogByChat(u.ChatID)
	if err != nil {
		return err
	}
	if ok && step == stepAwaitGroup {
		return b.handleGroupText(ctx, u)
	}
	if alarm.IsGroupChat(u.ChatID) {
		return nil
	}
	return b.a.SendMessage(u.ChatID, 0, msgUnknown, nil)
}

func commandOf(text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return ""
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return ""
	}
	cmd := fields[0]
	if i := strings.IndexByte(cmd, '@'); i >= 0 {
		cmd = cmd[:i]
	}
	return cmd
}

// commandHints is the Russian slash-command list registered on startup in
// both the default and "ru" scopes.
var commandHints = []BotCommand{
	{Command: "start", Description: "привязать чат к группе расписания"},
	{Command: "settings", Description: "интервал тревоги, режим, диф"},
	{Command: "today", Description: "пары сегодня"},
	{Command: "tomorrow", Description: "пары завтра"},
	{Command: "week", Description: "расписание на неделю"},
	{Command: "session", Description: "полный список сессии с ссылками"},
	{Command: "diff", Description: "последние изменения расписания"},
	{Command: "test", Description: "тестовое уведомление (1/2/5 мин)"},
	{Command: "help", Description: "справка"},
}

// registerCommands registers the slash-command hints in both the default and
// "ru" scopes with the same list (so ru clients do not keep a stale list from
// an older build). Each scope error is logged and does not abort startup. If
// at least one scope succeeds, the chat menu button is replaced with the
// commands menu; a menu button failure is logged as well.
func (b *Bot) registerCommands(ctx context.Context) error {
	_ = ctx
	registered := false
	for _, lang := range []string{"", "ru"} {
		if err := b.a.SetMyCommands(commandHints, lang); err != nil {
			slog.Warn("set my commands", "err", err)
			continue
		}
		registered = true
	}
	if registered {
		if err := b.a.SetChatMenuButton(); err != nil {
			slog.Warn("set chat menu button", "err", err)
		}
	}
	return nil
}

// Run consumes updates until ctx is canceled. Poll errors and handler errors
// are logged and never terminate the loop.
func (b *Bot) Run(ctx context.Context) {
	if err := b.registerCommands(ctx); err != nil {
		slog.Warn("set my commands", "err", err)
	}
	for {
		if ctx.Err() != nil {
			return
		}
		updates, err := b.a.Updates(ctx, b.pollTimeoutSeconds())
		if err != nil {
			slog.Error("telegram: updates failed", "err", err)
			if !sleepCtx(ctx, b.retryDelayValue()) {
				return
			}
			continue
		}
		if updates == nil {
			slog.Error("telegram: updates channel is nil")
			if !sleepCtx(ctx, b.retryDelayValue()) {
				return
			}
			continue
		}

		closed := false
		for !closed {
			select {
			case <-ctx.Done():
				return
			case u, ok := <-updates:
				if !ok {
					closed = true
					break
				}
				if err := b.Handle(ctx, u); err != nil {
					slog.Error("telegram: handle update failed", "chat_id", u.ChatID, "err", err)
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		slog.Warn("telegram: updates channel closed, restarting polling")
		if !sleepCtx(ctx, b.retryDelayValue()) {
			return
		}
	}
}

func (b *Bot) pollTimeoutSeconds() int {
	if b.pollTimeout <= 0 {
		return defaultPollTimeout
	}
	return b.pollTimeout
}

func (b *Bot) retryDelayValue() time.Duration {
	if b.retryDelay <= 0 {
		return defaultRetryDelay
	}
	return b.retryDelay
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
