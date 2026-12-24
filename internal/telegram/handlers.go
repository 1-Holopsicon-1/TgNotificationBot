package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/alarm"
	"github.com/holopsicon/tgnotifbot/internal/schedule"
	"github.com/holopsicon/tgnotifbot/internal/store"
)

// moscowLoc is the Moscow time zone used for /diff report timestamps.
var moscowLoc = func() *time.Location {
	if loc, err := time.LoadLocation("Europe/Moscow"); err == nil {
		return loc
	}
	return time.FixedZone("MSK", 3*60*60)
}()

const (
	stepAwaitGroup = "await_group"
	stepAskSession = "ask_session"
	msgAskSession  = "Включить только для сессии уведомления?"
	msgSessionYes  = "Готово: уведомления только по сессии"
	msgSessionNo   = "Готово: режим без изменений"
	btnSessionYes  = "Да — только сессия"
	btnSessionNo   = "Нет, как настроено"

	msgNeedGroup         = "Сначала введи группу через /start"
	msgGroupPrompt       = "Введите код группы (например 241-337)"
	msgGroupNotFound     = "Группа не найдена, проверь код (например 241-337)"
	msgGroupTopicPrompt  = "напишите /start внутри той ветки (темы), куда слать уведомления"
	msgGroupFixedSetting = "в группах настройки фиксированные: за 10 мин до каждого события (пара или экзамен)"
	msgScheduleError     = "⚠ Не удалось получить расписание, попробуй позже"
	msgWeekEmpty         = "На этой неделе пар нет 🌴"
	msgAlarmActive       = "Сейчас идёт будильник, попробуй после него"
	msgAckDone           = "Готово"
	msgUnknown           = "Не понял команду. Список команд: /help"
	msgNoDiff            = "Изменений с последнего опроса не зафиксировано 🤷"
	helpText             = `ℹ️ Доступные команды:
/start — указать группу
/settings — настройки уведомлений
/today — пары сегодня
/tomorrow — пары завтра
/week — расписание на неделю
/session — расписание сессии
/diff — последние изменения расписания
/test — тестовое уведомление
/help — эта справка`
)

// replyOrigin sends a direct reply into the chat/thread where the update came
// from. The bound topic is reserved for alarms and diff notifications; bot
// replies always answer where the command was issued (private chats use
// thread 0).
func (b *Bot) replyOrigin(u Update, text string, kb *InlineKB) error {
	return b.a.SendMessage(u.ChatID, u.ThreadID, text, kb)
}

func (b *Bot) handleCommand(ctx context.Context, u Update, cmd string) error {
	switch cmd {
	case "/start":
		return b.handleStart(u)
	case "/settings":
		return b.handleSettings(u)
	case "/today":
		return b.handleDay(ctx, u, 0)
	case "/tomorrow":
		return b.handleDay(ctx, u, 1)
	case "/week":
		return b.handleWeek(ctx, u)
	case "/session":
		return b.handleSession(ctx, u)
	case "/diff":
		return b.handleDiff(u)
	case "/test":
		return b.handleTestCommand(u)
	case "/help":
		return b.a.SendMessage(u.ChatID, u.ThreadID, helpText, nil)
	default:
		return b.a.SendMessage(u.ChatID, u.ThreadID, msgUnknown, nil)
	}
}

func (b *Bot) handleCallback(ctx context.Context, u Update) error {
	switch {
	case strings.HasPrefix(u.CallbackData, "fs:session:"):
		return b.handleSessionChoice(u)
	case strings.HasPrefix(u.CallbackData, "ack:"):
		return b.handleAck(u)
	case strings.HasPrefix(u.CallbackData, "set:"):
		return b.handleSetCallback(u)
	case u.CallbackData == "grp:ask":
		return b.handleGroupAsk(u)
	case strings.HasPrefix(u.CallbackData, "test:"):
		return b.handleTestCallback(ctx, u)
	case u.CallbackData == "session:list":
		if err := b.a.AnswerCallback(u.CallbackID, ""); err != nil {
			return err
		}
		return b.handleSession(ctx, u)
	default:
		return b.a.AnswerCallback(u.CallbackID, "")
	}
}

func (b *Bot) handleStart(u Update) error {
	if alarm.IsGroupChat(u.ChatID) {
		if u.ThreadID <= 0 {
			// Group binding happens only inside a forum topic (spec §12
			// ruling): never bind silently and never start a dialog here.
			return b.a.SendMessage(u.ChatID, 0, msgGroupTopicPrompt, nil)
		}
		// Remember the /start topic so the group-code message binds the
		// chat to the topic where /start was posted.
		if err := b.st.SetDialog(u.ChatID, stepAwaitGroup, strconv.FormatInt(u.ThreadID, 10)); err != nil {
			return err
		}
		return b.a.SendMessage(u.ChatID, u.ThreadID, msgGroupPrompt, nil)
	}
	if err := b.st.SetDialog(u.ChatID, stepAwaitGroup, ""); err != nil {
		return err
	}
	text := "Здарова, заебал. Я присылаю уведомления о парах или сессии.\n" + msgGroupPrompt
	usr, ok, err := b.st.UserByChatID(u.ChatID)
	if err != nil {
		return err
	}
	if ok {
		text = fmt.Sprintf("Текущая группа: %s.\n%s", usr.GroupCode, msgGroupPrompt)
	}
	return b.a.SendMessage(u.ChatID, 0, text, nil)
}

func (b *Bot) handleGroupText(ctx context.Context, u Update) error {
	group := alarm.IsGroupChat(u.ChatID)
	threadID := int64(0)
	if group {
		_, tmp, ok, err := b.st.DialogByChat(u.ChatID)
		if err != nil {
			return err
		}
		if ok {
			if n, perr := strconv.ParseInt(tmp, 10, 64); perr == nil && n > 0 {
				threadID = n
			}
		}
		if threadID == 0 {
			threadID = u.ThreadID
		}
		if threadID <= 0 {
			// A group without a topic must never be bound (spec §12).
			return b.a.SendMessage(u.ChatID, 0, msgGroupTopicPrompt, nil)
		}
	}
	code := strings.TrimSpace(u.Text)
	if code != "" {
		sched, _, err := b.cache.Get(ctx, code)
		if err == nil && sched != nil && sched.Valid() {
			if group {
				if err := b.saveGroupUser(u.ChatID, threadID, code); err != nil {
					return err
				}
			} else {
				if err := b.saveGroup(u.ChatID, code); err != nil {
					return err
				}
			}
			if err := b.eng.Cancel(u.ChatID); err != nil {
				return err
			}
			if group {
				if err := b.st.DeleteDialog(u.ChatID); err != nil {
					return err
				}
				text := fmt.Sprintf("✅ Группа %s сохранена — уведомления придут сюда за 10 мин до каждого события (пара или экзамен)", code)
				return b.a.SendMessage(u.ChatID, threadID, text, nil)
			}
			if err := b.st.SetDialog(u.ChatID, stepAskSession, ""); err != nil {
				return err
			}
			text := fmt.Sprintf("✅ Группа %s сохранена\nНастроить уведомления: /settings", code)
			if err := b.a.SendMessage(u.ChatID, 0, text, nil); err != nil {
				return err
			}
			kb := InlineKB{{
				{Text: btnSessionYes, Data: "fs:session:1"},
				{Text: btnSessionNo, Data: "fs:session:0"},
			}}
			return b.a.SendMessage(u.ChatID, 0, msgAskSession, &kb)
		}
	}
	return b.a.SendMessage(u.ChatID, threadID, msgGroupNotFound, nil)
}

// handleSessionChoice handles the post-binding question buttons fs:session:1
// (switch to session-only mode) and fs:session:0 (keep the current mode).
// Both branches end the dialog; in groups the question is never asked, so
// stale callbacks are acknowledged silently.
func (b *Bot) handleSessionChoice(u Update) error {
	choice := strings.TrimPrefix(u.CallbackData, "fs:session:")
	if choice != "0" && choice != "1" {
		return b.a.AnswerCallback(u.CallbackID, "")
	}
	if alarm.IsGroupChat(u.ChatID) {
		return b.a.AnswerCallback(u.CallbackID, "")
	}
	usr, ok, err := b.st.UserByChatID(u.ChatID)
	if err != nil {
		return err
	}
	if !ok {
		return b.a.AnswerCallback(u.CallbackID, "")
	}
	answer := msgSessionNo
	if choice == "1" {
		if usr.Mode != "session" {
			usr.Mode = "session"
			if err := b.st.UpsertUser(usr); err != nil {
				return err
			}
		}
		answer = msgSessionYes
	}
	if err := b.st.DeleteDialog(u.ChatID); err != nil {
		return err
	}
	return b.a.AnswerCallback(u.CallbackID, answer)
}

// saveGroup creates a user with defaults for a new chat, or updates only the
// group code of an existing user. UpsertUser replaces the whole row, so the
// existing row is always read first to preserve settings and CreatedAt.
func (b *Bot) saveGroup(chatID int64, code string) error {
	usr, ok, err := b.st.UserByChatID(chatID)
	if err != nil {
		return err
	}
	if !ok {
		usr = store.User{
			ChatID:      chatID,
			OffsetMin:   10,
			RepeatSec:   60,
			Mode:        "first",
			DiffEnabled: true,
			CreatedAt:   b.now(),
		}
	}
	usr.ChatID = chatID
	usr.GroupCode = code
	return b.st.UpsertUser(usr)
}

// saveGroupUser upserts a group chat bound to a forum topic with the fixed
// group settings (spec §12: offset 10, mode all, diff on). Repeated /start in
// another topic rewrites the topic without questions; CreatedAt is preserved.
func (b *Bot) saveGroupUser(chatID, threadID int64, code string) error {
	usr, ok, err := b.st.UserByChatID(chatID)
	if err != nil {
		return err
	}
	if !ok {
		usr = store.User{
			ChatID:    chatID,
			RepeatSec: 60,
			CreatedAt: b.now(),
		}
	}
	usr.ChatID = chatID
	usr.ThreadID = threadID
	usr.GroupCode = code
	usr.OffsetMin = 10
	usr.RepeatSec = 60
	usr.Mode = "all"
	usr.DiffEnabled = true
	return b.st.UpsertUser(usr)
}

func (b *Bot) handleDay(ctx context.Context, u Update, offsetDays int) error {
	usr, ok, err := b.st.UserByChatID(u.ChatID)
	if err != nil {
		return err
	}
	if !ok || usr.GroupCode == "" {
		return b.replyOrigin(u, msgNeedGroup, nil)
	}
	sched, _, err := b.cache.Get(ctx, usr.GroupCode)
	if err != nil || sched == nil || !sched.Valid() {
		return b.replyOrigin(u, msgScheduleError, nil)
	}
	day := b.now().AddDate(0, 0, offsetDays)
	lessons := sched.LessonsOn(day)
	return b.replyOrigin(u, schedule.RenderDayDetailed(usr.GroupCode, day, lessons), nil)
}

// handleWeek sends the current Moscow week (Monday..Sunday) for the user's
// group: only days with lessons, joined by a blank line and split into plain
// chunks when long. It works in private chats and in group topics.
func (b *Bot) handleWeek(ctx context.Context, u Update) error {
	usr, ok, err := b.st.UserByChatID(u.ChatID)
	if err != nil {
		return err
	}
	if !ok || usr.GroupCode == "" {
		return b.replyOrigin(u, msgNeedGroup, nil)
	}
	sched, _, err := b.cache.Get(ctx, usr.GroupCode)
	if err != nil || sched == nil || !sched.Valid() {
		return b.replyOrigin(u, msgScheduleError, nil)
	}
	start := schedule.WeekStartMSK(b.now())
	days := make([]string, 0, 7)
	for i := 0; i < 7; i++ {
		day := start.AddDate(0, 0, i)
		ls := sched.LessonsOn(day)
		if len(ls) == 0 {
			continue
		}
		days = append(days, schedule.RenderDaySection(day, ls))
	}
	if len(days) == 0 {
		return b.replyOrigin(u, msgWeekEmpty, nil)
	}
	text := "📅 Расписание " + usr.GroupCode + "\n\n" + strings.Join(days, "\n\n──────────────\n\n")
	for _, part := range splitMessage(text) {
		if err := b.replyOrigin(u, part, nil); err != nil {
			return err
		}
	}
	return nil
}

// handleSession sends the full session listing for the user's group, split
// into plain chunks when it exceeds one Telegram message. It works in private
// chats and in group topics (without a keyboard).
func (b *Bot) handleSession(ctx context.Context, u Update) error {
	usr, ok, err := b.st.UserByChatID(u.ChatID)
	if err != nil {
		return err
	}
	if !ok || usr.GroupCode == "" {
		return b.replyOrigin(u, msgNeedGroup, nil)
	}
	sched, _, err := b.cache.Get(ctx, usr.GroupCode)
	if err != nil || sched == nil || !sched.Valid() {
		return b.replyOrigin(u, msgScheduleError, nil)
	}
	text := schedule.RenderSessionDetailed(usr.GroupCode, sched.SessionList())
	for _, part := range splitMessage(text) {
		if err := b.replyOrigin(u, part, nil); err != nil {
			return err
		}
	}
	return nil
}

// handleDiff shows the last delivered schedule change report for the user's
// group. It replies where the command was issued and chunks long reports.
func (b *Bot) handleDiff(u Update) error {
	usr, ok, err := b.st.UserByChatID(u.ChatID)
	if err != nil {
		return err
	}
	if !ok || usr.GroupCode == "" {
		return b.replyOrigin(u, msgNeedGroup, nil)
	}
	text, at, ok, err := b.st.LastDiff(usr.GroupCode)
	if err != nil {
		return err
	}
	if !ok || strings.TrimSpace(text) == "" {
		return b.replyOrigin(u, msgNoDiff, nil)
	}
	local := at.In(moscowLoc)
	msg := fmt.Sprintf("🕓 Обновлено %s МСК %s\n\n%s", local.Format("15:04"), local.Format("02.01"), text)
	for _, part := range splitMessage(msg) {
		if err := b.replyOrigin(u, part, nil); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bot) handleAck(u Update) error {
	token := strings.TrimPrefix(u.CallbackData, "ack:")
	active, ok, err := b.st.AlarmByChat(u.ChatID)
	if err != nil {
		return err
	}
	if token == "" || !ok || active.AckToken != token || u.FromChatID != active.ChatID {
		// Foreign chat or mismatched token: acknowledge the callback silently
		// and leave the alarm untouched.
		return b.a.AnswerCallback(u.CallbackID, "")
	}
	if err := b.eng.Cancel(active.ChatID); err != nil {
		return err
	}
	return b.a.AnswerCallback(u.CallbackID, msgAckDone)
}
