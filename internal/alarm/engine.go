package alarm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/clock"
	"github.com/holopsicon/tgnotifbot/internal/schedule"
	"github.com/holopsicon/tgnotifbot/internal/store"
)

// Sender sends an alarm message to a chat/thread with an optional inline
// acknowledgement button (empty ackLabel means a plain group message).
// The telegram layer implements it in Task 11.
type Sender interface {
	SendAlarm(chatID, threadID int64, text, ackToken, ackLabel string) error
}

// ErrCycleActive is returned by StartTestCycle when the user already has an
// active alarm cycle.
var ErrCycleActive = errors.New("cycle already active")

// Engine is the pure alarm-cycle state machine. All times are passed
// explicitly so the engine is deterministic and easy to test.
type Engine struct {
	St   *store.Store
	Send Sender
	Cl   clock.Clock

	mu sync.Mutex
	// suppressed holds the single muted cycle key per chat. While a real cycle
	// is active, TickUser tracks its key here so an external deletion still
	// mutes that target; Cancel also stores the cancelled target's key here.
	// A muted target is skipped until its End. Test cycles are never stored or
	// matched.
	suppressed map[int64]cycleKey
}

// cycleKey identifies one muted alarm target by pair identity (slot + Start)
// and its End. Test cycles are never stored in suppressed and therefore are
// never muted or matched.
type cycleKey struct {
	slot  int
	start time.Time
	end   time.Time
}

func (k cycleKey) matches(dl schedule.DayLesson) bool {
	if k.slot != dl.Slot {
		return false
	}
	if !k.start.IsZero() {
		return k.start.Equal(dl.Start)
	}
	if !k.end.IsZero() {
		return k.end.Equal(dl.End)
	}
	return false
}

// moscow is the time zone used for all schedule and alarm wall-clock times.
// Moscow is UTC+3 all year, so the fixed zone fallback is always correct.
var moscow = func() *time.Location {
	if loc, err := time.LoadLocation("Europe/Moscow"); err == nil {
		return loc
	}
	return time.FixedZone("MSK", 3*60*60)
}()

var ruMonthShort = [...]string{
	"", "янв", "фев", "мар", "апр", "май", "июн",
	"июл", "авг", "сен", "окт", "ноя", "дек",
}

const (
	ackLabelFirst = "Я проснулся 🙌"
	ackLabelOther = "Ок 👌"
	ackLabelTest  = "Тест получен ✅"
)

// IsGroupChat reports whether chatID belongs to a group chat. Group chats get
// a single plain notification per lesson: no acknowledgements, no repeats.
func IsGroupChat(chatID int64) bool {
	return chatID < 0
}

// CycleText renders a real lesson alarm message. M is the whole number of
// minutes remaining until the lesson start, clamped to zero.
func CycleText(session bool, first bool, g string, dl schedule.DayLesson, offsetMin int, now time.Time) string {
	day := dl.Date
	if day.IsZero() {
		day = dl.Start
	}
	day = day.In(moscow)
	start := dl.Start.In(moscow)
	rem := dl.Start.Sub(now)
	if rem < 0 {
		rem = 0
	}
	mins := int(rem / time.Minute)

	if session {
		return fmt.Sprintf("🔔 %s, сессия: %d %s %d, %s — «%s» (%s), %s. До начала %d мин.",
			g,
			day.Day(), ruMonthShort[day.Month()], day.Year(),
			start.Format("15:04"),
			dl.Lesson.Sbj, dl.Lesson.Type, dl.Lesson.Location,
			mins,
		)
	}

	return fmt.Sprintf("🔔 %s: %d %s %d, пара %d в %s — «%s», %s. До начала %d мин.",
		g,
		day.Day(), ruMonthShort[day.Month()], day.Year(),
		dl.Slot, start.Format("15:04"),
		dl.Lesson.Sbj, dl.Lesson.Location,
		mins,
	)
}

// TestText renders a synthetic test-cycle message; M is the whole number of
// minutes remaining until the test deadline, clamped to zero.
func TestText(remaining time.Duration) string {
	if remaining < 0 {
		remaining = 0
	}
	mins := int(remaining / time.Minute)
	return fmt.Sprintf("🧪 Тест TgNotifBot: уведомления доходят, кнопка работает. Осталось %d мин", mins)
}

func withStaleWarning(text string, stale bool, staleFrom time.Time) string {
	if !stale {
		return text
	}
	return text + " ⚠ данные от " + staleFrom.In(moscow).Format("15:04") + " МСК"
}

// withLink appends the lesson's join URL as the last line of an alert text.
func withLink(text string, l schedule.Lesson) string {
	if url, has := l.Link(); has {
		return text + "\n🔗 " + url
	}
	return text
}

// withTrailingNewline terminates a real alert with exactly one newline (an
// empty line after the last content section) without doubling it.
func withTrailingNewline(text string) string {
	if strings.HasSuffix(text, "\n") {
		return text
	}
	return text + "\n"
}

// repeatPeriod returns the alarm repeat interval for a user. A non-positive
// value falls back to the 60 s default, matching the schema default.
func repeatPeriod(u store.User) time.Duration {
	if u.RepeatSec <= 0 {
		return time.Minute
	}
	return time.Duration(u.RepeatSec) * time.Second
}

// TickUser advances the alarm state machine for one user by one tick step.
// now is the tick time; stale reports whether the schedule cache is older
// than 12 hours and staleFrom is its fetch time.
func (e *Engine) TickUser(ctx context.Context, u store.User, sched *schedule.Schedule, stale bool, staleFrom time.Time, now time.Time) error {
	_ = ctx
	e.mu.Lock()
	defer e.mu.Unlock()

	a, hasAlarm, err := e.St.AlarmByChat(u.ChatID)
	if err != nil {
		return err
	}
	repeat := repeatPeriod(u)
	session := sched.SessionActive(now)

	if hasAlarm {
		if !a.Test {
			e.rememberActiveLocked(sched, a)
		}

		// Active cycle: deadline wins over sending. now >= Deadline ends it.
		if !now.Before(a.Deadline) {
			if err := e.St.DeleteAlarm(u.ChatID); err != nil {
				return err
			}
			if !a.Test {
				delete(e.suppressed, u.ChatID)
			}
			return nil
		}

		if !now.Before(a.NextFireAt) {
			var (
				text  string
				label string
			)
			if a.Test {
				text = TestText(a.Deadline.Sub(now))
				if !IsGroupChat(u.ChatID) {
					label = ackLabelTest
				}
			} else {
				dl, ok := lessonForAlarm(sched, a, now)
				if !ok {
					return fmt.Errorf("alarm %d: lesson slot %d not found", u.ChatID, a.Slot)
				}
				today := sched.LessonsOn(dl.Start)
				text = CycleText(session, isFirstOfDay(today, dl), u.GroupCode, dl, u.OffsetMin, now)
				text = withStaleWarning(text, stale, staleFrom)
				text = withLink(text, dl.Lesson)
				text = withTrailingNewline(text)
				if !IsGroupChat(u.ChatID) {
					if session {
						label = ackLabelOther
					} else {
						label = ackLabelFor(today, dl)
					}
				}
				if e.suppressed == nil {
					e.suppressed = map[int64]cycleKey{}
				}
				e.suppressed[u.ChatID] = cycleKey{slot: dl.Slot, start: dl.Start, end: dl.End}
			}

			if err := e.Send.SendAlarm(u.ChatID, u.ThreadID, text, a.AckToken, label); err != nil {
				return err
			}
			if a.Test {
				slog.Debug("alarm test fire", "chat_id", u.ChatID)
			}
			a.NextFireAt = now.Add(repeat)
			if err := e.St.SaveAlarm(a); err != nil {
				return err
			}
		}
		return nil
	}

	// No active alarm. A muted target stays suppressed until its End so an
	// acknowledged or cancelled lesson is not recreated immediately.
	if IsGroupChat(u.ChatID) && u.OffsetMin <= 0 {
		return nil
	}
	sup, hasSup := e.suppressed[u.ChatID]
	if hasSup && now.After(sup.end) {
		delete(e.suppressed, u.ChatID)
		hasSup = false
	}

	lessons := sched.LessonsOn(now)

	var targets []schedule.DayLesson
	switch u.Mode {
	case "all":
		for _, dl := range AllTargets(lessons) {
			if !dl.Start.Before(now) { // Start >= now
				targets = append(targets, dl)
			}
		}
	case "session":
		if session {
			for _, dl := range AllTargets(lessons) {
				if !dl.Start.Before(now) { // Start >= now
					targets = append(targets, dl)
				}
			}
		}
	default:
		if first, ok := FirstTarget(lessons); ok {
			targets = []schedule.DayLesson{first}
		}
	}

	offset := time.Duration(u.OffsetMin) * time.Minute
	var (
		target schedule.DayLesson
		found  bool
	)
	for _, dl := range targets {
		// A cycle must end strictly after now, so a window that is over is
		// never started retroactively. A personal cycle ends at the lesson
		// End; a group cycle ends at the lesson Start (single send).
		if IsGroupChat(u.ChatID) {
			if !now.Before(dl.Start) {
				continue
			}
		} else if !now.Before(dl.End) {
			continue
		}
		if now.Before(dl.Start.Add(-offset)) { // window not open yet
			continue
		}
		if hasSup && sup.matches(dl) {
			continue
		}
		if !found || dl.Start.Before(target.Start) ||
			(dl.Start.Equal(target.Start) && dl.Slot < target.Slot) {
			target = dl
			found = true
		}
	}
	if !found {
		return nil
	}

	dayDate := utcDayDate(target.Start)
	label := ""
	if !IsGroupChat(u.ChatID) {
		if session {
			label = ackLabelOther
		} else {
			label = ackLabelFor(lessons, target)
		}
	}
	text := CycleText(session, isFirstOfDay(lessons, target), u.GroupCode, target, u.OffsetMin, now)
	text = withStaleWarning(text, stale, staleFrom)
	text = withLink(text, target.Lesson)
	text = withTrailingNewline(text)
	nextFireAt := now.Add(repeat)
	deadline := target.End
	if IsGroupChat(u.ChatID) {
		// Group chats get one plain message: no button, no repeats; the cycle
		// expires at the lesson start.
		nextFireAt = target.Start
		deadline = target.Start
	}
	token := fmt.Sprintf("a-%d-%d-%d", u.ChatID, target.Slot, dayDate.Unix())

	if err := e.Send.SendAlarm(u.ChatID, u.ThreadID, text, token, label); err != nil {
		return err
	}
	alarm := store.Alarm{
		ChatID:     u.ChatID,
		DayDate:    dayDate,
		Slot:       target.Slot,
		NextFireAt: nextFireAt,
		Deadline:   deadline,
		AckToken:   token,
		Test:       false,
	}
	if err := e.St.SaveAlarm(alarm); err != nil {
		return err
	}
	if e.suppressed == nil {
		e.suppressed = map[int64]cycleKey{}
	}
	e.suppressed[u.ChatID] = cycleKey{slot: target.Slot, start: target.Start, end: target.End}
	return nil
}

// Cancel atomically removes the active alarm cycle for chatID and mutes its
// target until the target's End. It takes the same mutex as TickUser, so a
// concurrent tick either completes its send and save before Cancel deletes the
// row, or observes the deletion afterwards; the in-flight tick can never
// resurrect the cancelled row. Test cycles are not muted.
func (e *Engine) Cancel(chatID int64) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	active, ok, err := e.St.AlarmByChat(chatID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if err := e.St.DeleteAlarm(chatID); err != nil {
		return err
	}
	if active.Test {
		slog.Debug("alarm test ack", "chat_id", chatID)
		return nil
	}
	key := cycleKey{slot: active.Slot, end: active.Deadline}
	if IsGroupChat(chatID) {
		// A group cycle's Deadline is the lesson Start, which is also the
		// eligibility key's Start; the mute expires right after Start, where
		// the group window filter already blocks re-creation.
		key.start = active.Deadline
	}
	if k, ok := e.suppressed[chatID]; ok &&
		k.slot == active.Slot && k.end.Equal(active.Deadline) {
		key = k
	}
	if e.suppressed == nil {
		e.suppressed = map[int64]cycleKey{}
	}
	e.suppressed[chatID] = key
	return nil
}

// StartTestCycle creates a synthetic test alarm cycle unless the user already
// has an active cycle. The next tick that reaches NextFireAt sends TestText.
func (e *Engine) StartTestCycle(u store.User, delay time.Duration, now time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if _, ok, err := e.St.AlarmByChat(u.ChatID); err != nil {
		return err
	} else if ok {
		return ErrCycleActive
	}

	fireAt := now.Add(delay)
	if err := e.St.SaveAlarm(store.Alarm{
		ChatID:     u.ChatID,
		DayDate:    time.Time{},
		Slot:       0,
		NextFireAt: fireAt,
		Deadline:   fireAt.Add(3 * time.Minute),
		AckToken:   fmt.Sprintf("t-%d", u.ChatID),
		Test:       true,
	}); err != nil {
		return err
	}
	slog.Debug("alarm test start", "chat_id", u.ChatID)
	return nil
}

// utcDayDate builds the UTC-midnight calendar date of the MSK lesson day.
// Calendar fields are derived from the lesson start in Moscow time and never
// read back from the stored UTC instant.
func utcDayDate(start time.Time) time.Time {
	d := start.In(moscow)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
}

func lessonForAlarm(sched *schedule.Schedule, a store.Alarm, now time.Time) (schedule.DayLesson, bool) {
	if sched != nil {
		for _, dl := range sched.LessonsOn(a.DayDate) {
			if dl.Slot == a.Slot {
				return dl, true
			}
		}
		for _, dl := range sched.LessonsOn(now) {
			if dl.Slot == a.Slot {
				return dl, true
			}
		}
	}
	return schedule.DayLesson{}, false
}

func (e *Engine) rememberActiveLocked(sched *schedule.Schedule, a store.Alarm) {
	if e.suppressed == nil {
		e.suppressed = map[int64]cycleKey{}
	}
	k := cycleKey{slot: a.Slot, end: a.Deadline}
	if dl, ok := lessonForAlarm(sched, a, a.Deadline); ok {
		k.start = dl.Start
		k.end = dl.End
	}
	e.suppressed[a.ChatID] = k
}

func isFirstOfDay(lessons []schedule.DayLesson, dl schedule.DayLesson) bool {
	first, ok := FirstTarget(lessons)
	if !ok {
		return false
	}
	return first.Slot == dl.Slot && first.Start.Equal(dl.Start)
}

func ackLabelFor(lessons []schedule.DayLesson, dl schedule.DayLesson) string {
	if isFirstOfDay(lessons, dl) {
		return ackLabelFirst
	}
	return ackLabelOther
}
