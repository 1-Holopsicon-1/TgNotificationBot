package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/alarm"
	"github.com/holopsicon/tgnotifbot/internal/store"
)

func (b *Bot) handleSettings(u Update) error {
	if alarm.IsGroupChat(u.ChatID) {
		usr, ok, err := b.st.UserByChatID(u.ChatID)
		if err != nil {
			return err
		}
		if !ok || usr.GroupCode == "" {
			return b.replyOrigin(u, msgNeedGroup, nil)
		}
		return b.replyOrigin(u, settingsText(usr)+"\n\nВ группах меняется только режим", groupModeKB())
	}
	usr, ok, err := b.st.UserByChatID(u.ChatID)
	if err != nil {
		return err
	}
	if !ok || usr.GroupCode == "" {
		return b.a.SendMessage(u.ChatID, 0, msgNeedGroup, nil)
	}
	return b.sendSettings(u.ChatID, usr)
}

func (b *Bot) sendSettings(chatID int64, usr store.User) error {
	return b.a.SendMessage(chatID, 0, settingsText(usr), settingsKB(usr))
}

func groupLine(code string) string {
	if code == "" {
		return ""
	}
	return "\n📎 Группа: " + code
}

func settingsText(u store.User) string {
	return fmt.Sprintf("⚙️ Настройки\n\n⏰ Интервал (текущий: %d)\n⏱ Повтор: раз в %d мин\n🔔 Режим (текущий: %s)\n📨 Изменения расписания: %s",
		u.OffsetMin, repeatMinutes(u.RepeatSec), modeLabel(u.Mode), onOff(u.DiffEnabled)) + groupLine(u.GroupCode)
}

func repeatMinutes(sec int64) int64 {
	switch sec {
	case 120:
		return 2
	case 180:
		return 3
	default:
		return 1
	}
}

func modeLabel(mode string) string {
	switch mode {
	case "all":
		return "все пары"
	case "session":
		return "только сессия"
	default:
		return "только 1-я пара"
	}
}

func onOff(v bool) string {
	if v {
		return "вкл"
	}
	return "выкл"
}

func settingsKB(u store.User) *InlineKB {
	diffNext := "1"
	if u.DiffEnabled {
		diffNext = "0"
	}
	kb := InlineKB{
		{
			{Text: "5 мин", Data: "set:offset:5"},
			{Text: "10 мин", Data: "set:offset:10"},
			{Text: "60 мин", Data: "set:offset:60"},
		},
		{
			{Text: "1 мин", Data: "set:repeat:60"},
			{Text: "2 мин", Data: "set:repeat:120"},
			{Text: "3 мин", Data: "set:repeat:180"},
		},
		{
			{Text: "Только 1-я пара", Data: "set:mode:first"},
			{Text: "Все пары", Data: "set:mode:all"},
			{Text: "Только сессия", Data: "set:mode:session"},
		},
		{
			{Text: "📨 Изменения расписания: " + onOff(u.DiffEnabled), Data: "set:diff:" + diffNext},
		},
		{
			{Text: "🔁 Сменить группу", Data: "grp:ask"},
		},
		{
			{Text: "🧪 Тест", Data: "test:ask"},
		},
		{
			{Text: "📅 Сессия", Data: "session:list"},
		},
	}
	return &kb
}

func groupModeKB() *InlineKB {
	return &InlineKB{{
		{Text: "Все пары", Data: "set:mode:all"},
		{Text: "Только сессия", Data: "set:mode:session"},
	}}
}

func (b *Bot) handleSetCallback(u Update) error {
	if alarm.IsGroupChat(u.ChatID) {
		// In groups only the alarm mode is changeable (spec §12). Anything
		// else (stale offset/repeat/diff/first callbacks) is acknowledged
		// silently without changing state or touching the menu.
		data := u.CallbackData
		if data != "set:mode:all" && data != "set:mode:session" {
			return b.a.AnswerCallback(u.CallbackID, "")
		}
		usr, ok, err := b.st.UserByChatID(u.ChatID)
		if err != nil {
			return err
		}
		if !ok || usr.GroupCode == "" {
			return b.a.AnswerCallback(u.CallbackID, "")
		}
		chosen := strings.TrimPrefix(data, "set:mode:")
		if usr.Mode != chosen {
			usr.Mode = chosen
			if err := b.st.UpsertUser(usr); err != nil {
				return err
			}
			if err := b.eng.Cancel(usr.ChatID); err != nil {
				return err
			}
		}
		if err := b.a.AnswerCallback(u.CallbackID, "Режим: "+modeLabel(usr.Mode)); err != nil {
			return err
		}
		// The menu message delete is the press acknowledgment; no re-send.
		if err := b.a.DeleteMessage(u.ChatID, u.MsgID); err != nil {
			slog.Warn("telegram: delete settings menu failed", "chat", u.ChatID, "err", err)
		}
		return nil
	}
	usr, ok, err := b.st.UserByChatID(u.ChatID)
	if err != nil {
		return err
	}
	if !ok || usr.GroupCode == "" {
		if err := b.a.AnswerCallback(u.CallbackID, ""); err != nil {
			return err
		}
		return b.a.SendMessage(u.ChatID, 0, msgNeedGroup, nil)
	}

	data := u.CallbackData
	changed := false
	switch {
	case strings.HasPrefix(data, "set:offset:"):
		n, err := strconv.Atoi(strings.TrimPrefix(data, "set:offset:"))
		if err != nil || (n != 5 && n != 10 && n != 60) {
			return b.a.AnswerCallback(u.CallbackID, "")
		}
		if usr.OffsetMin != n {
			usr.OffsetMin = n
			changed = true
		}
	case strings.HasPrefix(data, "set:repeat:"):
		n, err := strconv.ParseInt(strings.TrimPrefix(data, "set:repeat:"), 10, 64)
		if err != nil || (n != 60 && n != 120 && n != 180) {
			return b.a.AnswerCallback(u.CallbackID, "")
		}
		if usr.RepeatSec != n {
			usr.RepeatSec = n
			changed = true
		}
	case strings.HasPrefix(data, "set:mode:"):
		mode := strings.TrimPrefix(data, "set:mode:")
		if mode != "first" && mode != "all" && mode != "session" {
			return b.a.AnswerCallback(u.CallbackID, "")
		}
		if usr.Mode != mode {
			usr.Mode = mode
			changed = true
		}
	case strings.HasPrefix(data, "set:diff:"):
		enabled := false
		switch strings.TrimPrefix(data, "set:diff:") {
		case "1":
			enabled = true
		case "0":
			enabled = false
		default:
			return b.a.AnswerCallback(u.CallbackID, "")
		}
		if usr.DiffEnabled != enabled {
			usr.DiffEnabled = enabled
			changed = true
		}
	default:
		return b.a.AnswerCallback(u.CallbackID, "")
	}

	if changed {
		if err := b.st.UpsertUser(usr); err != nil {
			return err
		}
		// Changing settings cancels any active alarm cycle for the user.
		if err := b.eng.Cancel(usr.ChatID); err != nil {
			return err
		}
	}
	if err := b.a.AnswerCallback(u.CallbackID, ""); err != nil {
		return err
	}
	return b.sendSettings(u.ChatID, usr)
}

func (b *Bot) handleGroupAsk(u Update) error {
	tmp := ""
	if alarm.IsGroupChat(u.ChatID) && u.ThreadID > 0 {
		tmp = strconv.FormatInt(u.ThreadID, 10)
	}
	if err := b.st.SetDialog(u.ChatID, stepAwaitGroup, tmp); err != nil {
		return err
	}
	if err := b.a.AnswerCallback(u.CallbackID, ""); err != nil {
		return err
	}
	return b.a.SendMessage(u.ChatID, u.ThreadID, msgGroupPrompt, nil)
}

func (b *Bot) handleTestCommand(u Update) error {
	usr, ok, err := b.st.UserByChatID(u.ChatID)
	if err != nil {
		return err
	}
	if !ok || usr.GroupCode == "" {
		return b.replyOrigin(u, msgNeedGroup, nil)
	}
	return b.sendTestMenu(u.ChatID, u.ThreadID)
}

func (b *Bot) sendTestMenu(chatID, threadID int64) error {
	kb := InlineKB{
		{
			{Text: "Через 1 мин", Data: "test:60"},
			{Text: "Через 2 мин", Data: "test:120"},
			{Text: "Через 5 мин", Data: "test:300"},
		},
	}
	return b.a.SendMessage(chatID, threadID, "🧪 Тест уведомления\nВыбери задержку:", &kb)
}

func (b *Bot) handleTestCallback(_ context.Context, u Update) error {
	rest := strings.TrimPrefix(u.CallbackData, "test:")
	if rest == "ask" {
		if err := b.a.AnswerCallback(u.CallbackID, ""); err != nil {
			return err
		}
		usr, ok, err := b.st.UserByChatID(u.ChatID)
		if err != nil {
			return err
		}
		if !ok || usr.GroupCode == "" {
			return b.replyOrigin(u, msgNeedGroup, nil)
		}
		return b.sendTestMenu(u.ChatID, u.ThreadID)
	}

	seconds, err := strconv.Atoi(rest)
	if err != nil || (seconds != 60 && seconds != 120 && seconds != 300) {
		return b.a.AnswerCallback(u.CallbackID, "")
	}
	usr, ok, err := b.st.UserByChatID(u.ChatID)
	if err != nil {
		return err
	}
	if !ok || usr.GroupCode == "" {
		if err := b.a.AnswerCallback(u.CallbackID, ""); err != nil {
			return err
		}
		return b.replyOrigin(u, msgNeedGroup, nil)
	}
	if err := b.eng.StartTestCycle(usr, time.Duration(seconds)*time.Second, b.now()); err != nil {
		if errors.Is(err, alarm.ErrCycleActive) {
			if aerr := b.a.AnswerCallback(u.CallbackID, ""); aerr != nil {
				return aerr
			}
			return b.replyOrigin(u, msgAlarmActive, nil)
		}
		if aerr := b.a.AnswerCallback(u.CallbackID, ""); aerr != nil {
			return aerr
		}
		return err
	}
	return b.a.AnswerCallback(u.CallbackID, "Запущено")
}
