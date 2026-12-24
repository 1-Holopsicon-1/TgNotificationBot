package telegram

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/holopsicon/tgnotifbot/internal/alarm"
	"github.com/holopsicon/tgnotifbot/internal/schedule"
	"github.com/holopsicon/tgnotifbot/internal/store"
)

var testMSK = time.FixedZone("MSK", 3*60*60)

func testTime(y int, m time.Month, d, hh, mm int) time.Time {
	return time.Date(y, m, d, hh, mm, 0, 0, testMSK)
}

type testClock struct {
	now time.Time
}

func (c *testClock) Now() time.Time { return c.now }

type sentMessage struct {
	chatID   int64
	threadID int64
	text     string
	kb       *InlineKB
}

type callbackAnswer struct {
	id   string
	text string
}

type deletedMessage struct {
	chatID    int64
	messageID int
}

type commandRegistration struct {
	languageCode string
	commands     []BotCommand
}

type fakeAPI struct {
	mu              sync.Mutex
	msgs            []sentMessage
	answers         []callbackAnswer
	deletes         []deletedMessage
	deleteErr       error
	registrations   []commandRegistration
	commandsErr     error
	setCommandsCall int
	menuButtonErr   error
	menuButtonCall  int
	callOrder       []string
	updatesFn       func(ctx context.Context, timeout int) (<-chan Update, error)
	updatesCalls    int
}

func (f *fakeAPI) SetMyCommands(cmds []BotCommand, languageCode string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setCommandsCall++
	f.callOrder = append(f.callOrder, "setMyCommands")
	f.registrations = append(f.registrations, commandRegistration{
		languageCode: languageCode,
		commands:     append([]BotCommand(nil), cmds...),
	})
	return f.commandsErr
}

func (f *fakeAPI) SetChatMenuButton() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.menuButtonCall++
	f.callOrder = append(f.callOrder, "setChatMenuButton")
	return f.menuButtonErr
}

func (f *fakeAPI) menuButtonCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.menuButtonCall
}

func (f *fakeAPI) callsOrder() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.callOrder...)
}

func (f *fakeAPI) commandRegistrations() []commandRegistration {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]commandRegistration, len(f.registrations))
	copy(out, f.registrations)
	return out
}

func (f *fakeAPI) setCommandsCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.setCommandsCall
}

func (f *fakeAPI) SendMessage(chatID, threadID int64, text string, kb *InlineKB) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var kbCopy *InlineKB
	if kb != nil {
		rows := make(InlineKB, len(*kb))
		for i, row := range *kb {
			rows[i] = append([]Btn(nil), row...)
		}
		kbCopy = &rows
	}
	f.msgs = append(f.msgs, sentMessage{chatID: chatID, threadID: threadID, text: text, kb: kbCopy})
	return nil
}

func (f *fakeAPI) AnswerCallback(id, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = append(f.answers, callbackAnswer{id: id, text: text})
	return nil
}

func (f *fakeAPI) DeleteMessage(chatID int64, messageID int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, deletedMessage{chatID: chatID, messageID: messageID})
	return f.deleteErr
}

func (f *fakeAPI) deletedMessages() []deletedMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]deletedMessage(nil), f.deletes...)
}

func (f *fakeAPI) lastDeleted(t *testing.T) deletedMessage {
	t.Helper()
	ds := f.deletedMessages()
	if len(ds) == 0 {
		t.Fatal("no messages deleted")
	}
	return ds[len(ds)-1]
}

func (f *fakeAPI) Updates(ctx context.Context, timeout int) (<-chan Update, error) {
	f.mu.Lock()
	f.updatesCalls++
	fn := f.updatesFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, timeout)
	}
	ch := make(chan Update)
	close(ch)
	return ch, nil
}

func (f *fakeAPI) messages() []sentMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentMessage(nil), f.msgs...)
}

func (f *fakeAPI) lastMessage(t *testing.T) sentMessage {
	t.Helper()
	msgs := f.messages()
	if len(msgs) == 0 {
		t.Fatal("no messages sent")
	}
	return msgs[len(msgs)-1]
}

func (f *fakeAPI) allAnswers() []callbackAnswer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]callbackAnswer(nil), f.answers...)
}

func (f *fakeAPI) lastAnswer(t *testing.T) callbackAnswer {
	t.Helper()
	as := f.allAnswers()
	if len(as) == 0 {
		t.Fatal("no callback answers")
	}
	return as[len(as)-1]
}

func (f *fakeAPI) updateCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.updatesCalls
}

type testFetcher struct {
	mu    sync.Mutex
	sem   []byte
	ses   []byte
	calls map[string]int
	err   error
}

func (f *testFetcher) Fetch(_ context.Context, group string) ([]byte, []byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = make(map[string]int)
	}
	f.calls[group]++
	if f.err != nil {
		return nil, nil, f.err
	}
	if group == "241-337" {
		return f.sem, f.ses, nil
	}
	// Unknown groups resolve to a parsed but invalid schedule (status != ok).
	return []byte(`{"status":"err","grid":{},"group":{"title":""}}`),
		[]byte(`{"status":"err","grid":{},"group":{"title":""},"isSession":true}`), nil
}

func (f *testFetcher) callCount(group string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[group]
}

// totalCalls counts Fetch calls over all groups.
func (f *testFetcher) totalCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := 0
	for _, n := range f.calls {
		total += n
	}
	return total
}

type handlerEnv struct {
	api     *fakeAPI
	st      *store.Store
	clk     *testClock
	cache   *schedule.Cache
	eng     *alarm.Engine
	bot     *Bot
	fetcher *testFetcher
}

func newHandlerEnv(t *testing.T, now time.Time) *handlerEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "tg.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})

	sem, err := os.ReadFile(filepath.Join("..", "schedule", "testdata", "semester.json"))
	if err != nil {
		t.Fatalf("read semester fixture: %v", err)
	}
	ses, err := os.ReadFile(filepath.Join("..", "schedule", "testdata", "session.json"))
	if err != nil {
		t.Fatalf("read session fixture: %v", err)
	}
	fetcher := &testFetcher{sem: sem, ses: ses, calls: make(map[string]int)}
	clk := &testClock{now: now}
	cache := schedule.NewCache(fetcher, st, clk)
	api := &fakeAPI{}
	eng := &alarm.Engine{St: st, Send: NewSender(api), Cl: clk}
	bot := NewBot(api, st, cache, eng)
	bot.Cl = clk
	return &handlerEnv{api: api, st: st, clk: clk, cache: cache, eng: eng, bot: bot, fetcher: fetcher}
}

func (e *handlerEnv) seedUser(t *testing.T, u store.User) {
	t.Helper()
	if err := e.st.UpsertUser(u); err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}
}

func (e *handlerEnv) defaultUser() store.User {
	return store.User{
		ChatID:      1001,
		GroupCode:   "241-337",
		OffsetMin:   10,
		Mode:        "first",
		DiffEnabled: true,
		CreatedAt:   e.clk.now.Add(-24 * time.Hour),
	}
}

func (e *handlerEnv) sendText(t *testing.T, chatID int64, text string) {
	t.Helper()
	err := e.bot.Handle(context.Background(), Update{
		ChatID:     chatID,
		FromChatID: chatID,
		MsgID:      1,
		Text:       text,
		FirstName:  "Test",
		UserName:   "test",
	})
	if err != nil {
		t.Fatalf("Handle(text=%q) error = %v", text, err)
	}
}

func (e *handlerEnv) sendCallback(t *testing.T, chatID, fromChatID int64, id, data string) {
	t.Helper()
	e.sendCallbackThread(t, chatID, fromChatID, 0, id, data)
}

func (e *handlerEnv) sendCallbackThread(t *testing.T, chatID, fromChatID, threadID int64, id, data string) {
	t.Helper()
	err := e.bot.Handle(context.Background(), Update{
		ChatID:       chatID,
		ThreadID:     threadID,
		FromChatID:   fromChatID,
		MsgID:        1,
		CallbackID:   id,
		CallbackData: data,
		FirstName:    "Test",
		UserName:     "test",
	})
	if err != nil {
		t.Fatalf("Handle(callback=%q) error = %v", data, err)
	}
}

func (e *handlerEnv) sendTextThread(t *testing.T, chatID, threadID int64, text string) {
	t.Helper()
	err := e.bot.Handle(context.Background(), Update{
		ChatID:     chatID,
		ThreadID:   threadID,
		FromChatID: 1001,
		MsgID:      1,
		Text:       text,
		FirstName:  "Test",
		UserName:   "test",
	})
	if err != nil {
		t.Fatalf("Handle(text=%q, thread=%d) error = %v", text, threadID, err)
	}
}

func (e *handlerEnv) groupUser(threadID int64) store.User {
	return store.User{
		ChatID:      -100200,
		ThreadID:    threadID,
		GroupCode:   "241-337",
		OffsetMin:   10,
		Mode:        "all",
		DiffEnabled: true,
		CreatedAt:   e.clk.now.Add(-24 * time.Hour),
	}
}

func flattenKB(kb *InlineKB) []Btn {
	if kb == nil {
		return nil
	}
	var out []Btn
	for _, row := range *kb {
		out = append(out, row...)
	}
	return out
}

func findButton(kb *InlineKB, data string) (Btn, bool) {
	for _, b := range flattenKB(kb) {
		if b.Data == data {
			return b, true
		}
	}
	return Btn{}, false
}

func (e *handlerEnv) user(t *testing.T, chatID int64) store.User {
	t.Helper()
	u, ok, err := e.st.UserByChatID(chatID)
	if err != nil {
		t.Fatalf("UserByChatID: %v", err)
	}
	if !ok {
		t.Fatalf("user %d not found", chatID)
	}
	return u
}

func TestStartCreatesDialogAndValidGroupSavesDefaults(t *testing.T) {
	now := testTime(2027, 1, 11, 10, 0)
	env := newHandlerEnv(t, now)

	env.sendText(t, 1001, "/start")

	step, _, ok, err := env.st.DialogByChat(1001)
	if err != nil {
		t.Fatalf("DialogByChat: %v", err)
	}
	if !ok || step != "await_group" {
		t.Fatalf("dialog after /start = (%q, ok=%v), want (await_group, true)", step, ok)
	}
	msg := env.api.lastMessage(t)
	if msg.chatID != 1001 {
		t.Errorf("start message chatID = %d, want 1001", msg.chatID)
	}
	if !strings.Contains(msg.text, "Введите код группы (например 241-337)") {
		t.Errorf("start message = %q, want group-code prompt", msg.text)
	}
	if msg.kb != nil {
		t.Errorf("start message kb = %+v, want nil", msg.kb)
	}

	env.sendText(t, 1001, "241-337")

	u := env.user(t, 1001)
	if u.GroupCode != "241-337" {
		t.Errorf("GroupCode = %q, want 241-337", u.GroupCode)
	}
	if u.OffsetMin != 10 {
		t.Errorf("OffsetMin = %d, want 10", u.OffsetMin)
	}
	if u.Mode != "first" {
		t.Errorf("Mode = %q, want first", u.Mode)
	}
	if !u.DiffEnabled {
		t.Error("DiffEnabled = false, want true")
	}
	if !u.CreatedAt.Equal(now) {
		t.Errorf("CreatedAt = %v, want %v", u.CreatedAt, now)
	}
	if step, _, ok, err := env.st.DialogByChat(1001); err != nil || !ok || step != "ask_session" {
		t.Errorf("dialog after valid group = (%q, ok=%v, err=%v), want ask_session", step, ok, err)
	}
	msgs := env.api.messages()
	if len(msgs) != 3 {
		t.Fatalf("messages after personal binding = %d, want 3 (prompt + confirmation + question)", len(msgs))
	}
	if !strings.Contains(msgs[1].text, "✅ Группа 241-337 сохранена") {
		t.Errorf("saved message = %q, want saved confirmation", msgs[1].text)
	}
	if !strings.Contains(msgs[1].text, "/settings") {
		t.Errorf("saved message = %q, want /settings hint", msgs[1].text)
	}
	msg = env.api.lastMessage(t)
	if msg.text != "Включить только для сессии уведомления?" {
		t.Errorf("question message = %q, want session question", msg.text)
	}
	if got := env.fetcher.callCount("241-337"); got != 1 {
		t.Errorf("cache fetch calls for 241-337 = %d, want 1", got)
	}
}

func TestStartWithExistingUserPreservesSettingsAndCreatedAt(t *testing.T) {
	now := testTime(2027, 1, 11, 10, 0)
	env := newHandlerEnv(t, now)
	created := testTime(2026, 9, 1, 12, 30)
	env.seedUser(t, store.User{
		ChatID:      1001,
		GroupCode:   "111-222",
		OffsetMin:   60,
		Mode:        "all",
		DiffEnabled: false,
		CreatedAt:   created,
	})

	env.sendText(t, 1001, "/start")
	u := env.user(t, 1001)
	if u.GroupCode != "111-222" || u.OffsetMin != 60 || u.Mode != "all" || u.DiffEnabled {
		t.Fatalf("user after repeated /start = %+v, want settings unchanged", u)
	}
	if !u.CreatedAt.Equal(created) {
		t.Fatalf("CreatedAt after repeated /start = %v, want %v", u.CreatedAt, created)
	}

	env.sendText(t, 1001, "241-337")
	u = env.user(t, 1001)
	if u.GroupCode != "241-337" {
		t.Errorf("GroupCode = %q, want 241-337", u.GroupCode)
	}
	if u.OffsetMin != 60 || u.Mode != "all" || u.DiffEnabled {
		t.Errorf("settings after group change = %+v, want preserved (60/all/false)", u)
	}
	if !u.CreatedAt.Equal(created) {
		t.Errorf("CreatedAt after group change = %v, want %v", u.CreatedAt, created)
	}
}

func TestAwaitGroupInvalidGroupKeepsStep(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))

	env.sendText(t, 1001, "/start")
	env.sendText(t, 1001, "000-000")

	if got := env.fetcher.callCount("000-000"); got != 1 {
		t.Errorf("cache fetch calls for 000-000 = %d, want 1", got)
	}
	msg := env.api.lastMessage(t)
	if !strings.Contains(msg.text, "Группа не найдена, проверь код (например 241-337)") {
		t.Errorf("invalid group message = %q, want not-found error", msg.text)
	}
	step, _, ok, err := env.st.DialogByChat(1001)
	if err != nil {
		t.Fatalf("DialogByChat: %v", err)
	}
	if !ok || step != "await_group" {
		t.Errorf("dialog after invalid group = (%q, ok=%v), want (await_group, true)", step, ok)
	}
	if _, found, err := env.st.UserByChatID(1001); err != nil || found {
		t.Errorf("user after invalid group = (found=%v, err=%v), want absent", found, err)
	}
}

func TestSettingsShowsBoundGroupLastLine(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.seedUser(t, env.defaultUser())

	env.sendText(t, 1001, "/settings")

	msg := env.api.lastMessage(t)
	want := "⚙️ Настройки\n\n⏰ Интервал (текущий: 10)\n⏱ Повтор: раз в 1 мин\n🔔 Режим (текущий: только 1-я пара)\n📨 Изменения расписания: вкл\n📎 Группа: 241-337"
	if msg.text != want {
		t.Errorf("settings text = %q, want %q", msg.text, want)
	}
	lines := strings.Split(msg.text, "\n")
	if len(lines) == 0 || lines[0] != "⚙️ Настройки" {
		t.Errorf("settings first line = %q, want %q", lines[0], "⚙️ Настройки")
	}
	if lines[len(lines)-1] != "📎 Группа: 241-337" {
		t.Errorf("settings last line = %q, want group line", lines[len(lines)-1])
	}
}

func TestSettingsMenuAndSetCallbacks(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.seedUser(t, env.defaultUser())

	env.sendText(t, 1001, "/settings")

	msg := env.api.lastMessage(t)
	if msg.kb == nil {
		t.Fatal("settings message kb = nil, want inline menu")
	}
	if !strings.Contains(msg.text, "⏰ Интервал (текущий: 10)") {
		t.Errorf("settings text = %q, want interval 10", msg.text)
	}
	buttons := flattenKB(msg.kb)
	wantButtons := []Btn{
		{Text: "5 мин", Data: "set:offset:5"},
		{Text: "10 мин", Data: "set:offset:10"},
		{Text: "60 мин", Data: "set:offset:60"},
		{Text: "Только 1-я пара", Data: "set:mode:first"},
		{Text: "Все пары", Data: "set:mode:all"},
		{Text: "🔁 Сменить группу", Data: "grp:ask"},
		{Text: "🧪 Тест", Data: "test:ask"},
	}
	for _, want := range wantButtons {
		found := false
		for _, got := range buttons {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("settings keyboard missing button %+v; have %+v", want, buttons)
		}
	}
	diffBtn, ok := findButton(msg.kb, "set:diff:0")
	if !ok {
		t.Fatal("settings keyboard missing diff toggle set:diff:0")
	}
	if !strings.Contains(diffBtn.Text, "вкл") {
		t.Errorf("diff toggle text = %q, want вкл", diffBtn.Text)
	}

	// A settings change must cancel an active alarm cycle.
	if err := env.st.SaveAlarm(store.Alarm{
		ChatID:     1001,
		NextFireAt: env.clk.now,
		Deadline:   env.clk.now.Add(time.Hour),
		AckToken:   "a-active",
	}); err != nil {
		t.Fatalf("SaveAlarm: %v", err)
	}
	env.sendCallback(t, 1001, 1001, "cb-offset", "set:offset:60")
	if u := env.user(t, 1001); u.OffsetMin != 60 {
		t.Errorf("OffsetMin after set:offset:60 = %d, want 60", u.OffsetMin)
	}
	if _, ok, err := env.st.AlarmByChat(1001); err != nil || ok {
		t.Errorf("alarm after set:offset:60 = (ok=%v, err=%v), want cancelled", ok, err)
	}
	msg = env.api.lastMessage(t)
	if !strings.Contains(msg.text, "⏰ Интервал (текущий: 60)") {
		t.Errorf("resent menu text = %q, want interval 60", msg.text)
	}
	if msg.kb == nil {
		t.Error("resent menu kb = nil, want inline menu")
	}
	if ans := env.api.lastAnswer(t); ans.id != "cb-offset" {
		t.Errorf("answer callback id = %q, want cb-offset", ans.id)
	}

	env.sendCallback(t, 1001, 1001, "cb-mode", "set:mode:all")
	if u := env.user(t, 1001); u.Mode != "all" {
		t.Errorf("Mode after set:mode:all = %q, want all", u.Mode)
	}
	msg = env.api.lastMessage(t)
	if !strings.Contains(msg.text, "🔔 Режим (текущий: все пары)") {
		t.Errorf("resent menu text = %q, want all mode", msg.text)
	}

	env.sendCallback(t, 1001, 1001, "cb-diff", "set:diff:0")
	if u := env.user(t, 1001); u.DiffEnabled {
		t.Error("DiffEnabled after set:diff:0 = true, want false")
	}
	msg = env.api.lastMessage(t)
	if !strings.Contains(msg.text, "📨 Изменения расписания: выкл") {
		t.Errorf("resent menu text = %q, want diff off", msg.text)
	}
	diffBtn, ok = findButton(msg.kb, "set:diff:1")
	if !ok {
		t.Fatal("disabled menu missing re-enable toggle set:diff:1")
	}
	if !strings.Contains(diffBtn.Text, "выкл") {
		t.Errorf("disabled diff toggle text = %q, want выкл", diffBtn.Text)
	}

	env.sendCallback(t, 1001, 1001, "cb-diff-on", "set:diff:1")
	if u := env.user(t, 1001); !u.DiffEnabled {
		t.Error("DiffEnabled after set:diff:1 = false, want true")
	}
}

func TestSettingsSessionModeAndUnknownValue(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.seedUser(t, env.defaultUser())

	env.sendText(t, 1001, "/settings")
	msg := env.api.lastMessage(t)
	btn, ok := findButton(msg.kb, "set:mode:session")
	if !ok {
		t.Fatalf("/settings keyboard missing set:mode:session; have %+v", flattenKB(msg.kb))
	}
	if btn.Text != "Только сессия" {
		t.Errorf("session mode button text = %q, want %q", btn.Text, "Только сессия")
	}

	env.sendCallback(t, 1001, 1001, "cb-mode-session", "set:mode:session")
	if u := env.user(t, 1001); u.Mode != "session" {
		t.Errorf("Mode after set:mode:session = %q, want session", u.Mode)
	}
	msg = env.api.lastMessage(t)
	if !strings.Contains(msg.text, "🔔 Режим (текущий: только сессия)") {
		t.Errorf("resent menu text = %q, want session mode label", msg.text)
	}
	if ans := env.api.lastAnswer(t); ans.id != "cb-mode-session" {
		t.Errorf("answer callback id = %q, want cb-mode-session", ans.id)
	}

	// Unknown mode values are acknowledged silently and do not change state.
	before := len(env.api.messages())
	env.sendCallback(t, 1001, 1001, "cb-mode-unknown", "set:mode:xxx")
	if u := env.user(t, 1001); u.Mode != "session" {
		t.Errorf("Mode after set:mode:xxx = %q, want session unchanged", u.Mode)
	}
	if after := len(env.api.messages()); after != before {
		t.Errorf("messages after set:mode:xxx = %d, want %d", after, before)
	}
	ans := env.api.lastAnswer(t)
	if ans.id != "cb-mode-unknown" || ans.text != "" {
		t.Errorf("unknown mode answer = %+v, want id cb-mode-unknown and empty text", ans)
	}
}

func TestSettingsRepeatPeriodMenuAndCallbacks(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	u := env.defaultUser()
	u.CreatedAt = testTime(2026, 9, 1, 12, 0)
	u.RepeatSec = 60
	env.seedUser(t, u)

	env.sendText(t, 1001, "/settings")
	msg := env.api.lastMessage(t)
	if msg.kb == nil {
		t.Fatal("settings message kb = nil, want inline menu")
	}
	if !strings.Contains(msg.text, "⏱ Повтор: раз в 1 мин") {
		t.Errorf("settings text = %q, want repeat 1 min", msg.text)
	}
	for _, want := range []Btn{
		{Text: "1 мин", Data: "set:repeat:60"},
		{Text: "2 мин", Data: "set:repeat:120"},
		{Text: "3 мин", Data: "set:repeat:180"},
	} {
		found := false
		for _, got := range flattenKB(msg.kb) {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("settings keyboard missing repeat button %+v; have %+v", want, flattenKB(msg.kb))
		}
	}

	env.sendCallback(t, 1001, 1001, "cb-repeat-120", "set:repeat:120")
	got := env.user(t, 1001)
	if got.RepeatSec != 120 {
		t.Errorf("RepeatSec after set:repeat:120 = %d, want 120", got.RepeatSec)
	}
	if !got.CreatedAt.Equal(u.CreatedAt) {
		t.Errorf("CreatedAt after set:repeat:120 = %v, want %v", got.CreatedAt, u.CreatedAt)
	}
	if got.OffsetMin != u.OffsetMin || got.Mode != u.Mode || got.DiffEnabled != u.DiffEnabled {
		t.Errorf("user after set:repeat:120 = %+v, want other settings preserved", got)
	}
	msg = env.api.lastMessage(t)
	if !strings.Contains(msg.text, "⏱ Повтор: раз в 2 мин") {
		t.Errorf("resent menu text = %q, want repeat 2 min", msg.text)
	}
	if ans := env.api.lastAnswer(t); ans.id != "cb-repeat-120" {
		t.Errorf("answer callback id = %q, want cb-repeat-120", ans.id)
	}

	env.sendCallback(t, 1001, 1001, "cb-repeat-180", "set:repeat:180")
	if got := env.user(t, 1001); got.RepeatSec != 180 {
		t.Errorf("RepeatSec after set:repeat:180 = %d, want 180", got.RepeatSec)
	}
	msg = env.api.lastMessage(t)
	if !strings.Contains(msg.text, "⏱ Повтор: раз в 3 мин") {
		t.Errorf("resent menu text = %q, want repeat 3 min", msg.text)
	}

	env.sendCallback(t, 1001, 1001, "cb-repeat-60", "set:repeat:60")
	if got := env.user(t, 1001); got.RepeatSec != 60 {
		t.Errorf("RepeatSec after set:repeat:60 = %d, want 60", got.RepeatSec)
	}
	msg = env.api.lastMessage(t)
	if !strings.Contains(msg.text, "⏱ Повтор: раз в 1 мин") {
		t.Errorf("resent menu text = %q, want repeat 1 min", msg.text)
	}

	// Unknown repeat values are acknowledged silently and do not change state.
	before := len(env.api.messages())
	env.sendCallback(t, 1001, 1001, "cb-repeat-unknown", "set:repeat:77")
	if got := env.user(t, 1001); got.RepeatSec != 60 {
		t.Errorf("RepeatSec after set:repeat:77 = %d, want 60 unchanged", got.RepeatSec)
	}
	if after := len(env.api.messages()); after != before {
		t.Errorf("messages after set:repeat:77 = %d, want %d", after, before)
	}
	ans := env.api.lastAnswer(t)
	if ans.id != "cb-repeat-unknown" || ans.text != "" {
		t.Errorf("unknown repeat answer = %+v, want id cb-repeat-unknown and empty text", ans)
	}
}

func TestPostBindSessionQuestionPersonal(t *testing.T) {
	t.Run("yes_sets_session_mode", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))

		env.sendText(t, 1001, "/start")
		env.sendText(t, 1001, "241-337")

		step, _, ok, err := env.st.DialogByChat(1001)
		if err != nil {
			t.Fatalf("DialogByChat: %v", err)
		}
		if !ok || step != "ask_session" {
			t.Fatalf("dialog after personal binding = (%q, ok=%v), want (ask_session, true)", step, ok)
		}
		msgs := env.api.messages()
		if len(msgs) != 3 {
			t.Fatalf("messages after personal binding = %d, want 3 (prompt + confirmation + question)", len(msgs))
		}
		if !strings.Contains(msgs[1].text, "✅ Группа 241-337 сохранена") {
			t.Errorf("confirmation = %q, want saved confirmation", msgs[1].text)
		}
		q := msgs[2]
		if q.text != "Включить только для сессии уведомления?" {
			t.Errorf("question text = %q, want session question", q.text)
		}
		if q.chatID != 1001 || q.threadID != 0 {
			t.Errorf("question destination = (chat=%d, thread=%d), want (1001, 0)", q.chatID, q.threadID)
		}
		for _, want := range []Btn{
			{Text: "Да — только сессия", Data: "fs:session:1"},
			{Text: "Нет, как настроено", Data: "fs:session:0"},
		} {
			found := false
			for _, got := range flattenKB(q.kb) {
				if got == want {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("question keyboard missing %+v; have %+v", want, flattenKB(q.kb))
			}
		}

		env.sendCallback(t, 1001, 1001, "cb-fs-yes", "fs:session:1")
		u := env.user(t, 1001)
		if u.Mode != "session" {
			t.Errorf("Mode after fs:session:1 = %q, want session", u.Mode)
		}
		if u.GroupCode != "241-337" || u.OffsetMin != 10 || !u.DiffEnabled || u.RepeatSec != 60 {
			t.Errorf("user after fs:session:1 = %+v, want other settings preserved with default repeat 60", u)
		}
		if _, _, ok, err := env.st.DialogByChat(1001); err != nil || ok {
			t.Errorf("dialog after fs:session:1 = (ok=%v, err=%v), want deleted", ok, err)
		}
		ans := env.api.lastAnswer(t)
		if ans.id != "cb-fs-yes" || ans.text != "Готово: уведомления только по сессии" {
			t.Errorf("answer after fs:session:1 = %+v, want confirmation", ans)
		}
	})

	t.Run("no_keeps_mode", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))

		env.sendText(t, 1001, "/start")
		env.sendText(t, 1001, "241-337")
		env.sendCallback(t, 1001, 1001, "cb-fs-no", "fs:session:0")

		u := env.user(t, 1001)
		if u.Mode != "first" {
			t.Errorf("Mode after fs:session:0 = %q, want first", u.Mode)
		}
		if _, _, ok, err := env.st.DialogByChat(1001); err != nil || ok {
			t.Errorf("dialog after fs:session:0 = (ok=%v, err=%v), want deleted", ok, err)
		}
		ans := env.api.lastAnswer(t)
		if ans.id != "cb-fs-no" || ans.text != "Готово: режим без изменений" {
			t.Errorf("answer after fs:session:0 = %+v, want unchanged confirmation", ans)
		}
	})

	t.Run("no_preserves_existing_mode", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.seedUser(t, store.User{
			ChatID:      1001,
			GroupCode:   "111-222",
			OffsetMin:   60,
			RepeatSec:   120,
			Mode:        "all",
			DiffEnabled: false,
			CreatedAt:   testTime(2026, 9, 1, 12, 0),
		})

		env.sendText(t, 1001, "/start")
		env.sendText(t, 1001, "241-337")
		env.sendCallback(t, 1001, 1001, "cb-fs-no-existing", "fs:session:0")

		u := env.user(t, 1001)
		if u.Mode != "all" {
			t.Errorf("Mode after fs:session:0 for existing user = %q, want all preserved", u.Mode)
		}
		if u.OffsetMin != 60 || u.DiffEnabled || u.RepeatSec != 120 {
			t.Errorf("user after fs:session:0 = %+v, want settings preserved", u)
		}
	})

	t.Run("repeated_start_asks_again", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.seedUser(t, env.defaultUser())

		env.sendText(t, 1001, "/start")
		env.sendText(t, 1001, "241-337")
		step, _, ok, err := env.st.DialogByChat(1001)
		if err != nil || !ok || step != "ask_session" {
			t.Fatalf("dialog after repeated /start binding = (%q, ok=%v, err=%v), want ask_session", step, ok, err)
		}
	})
}

func TestGroupAskCallbackCreatesDialog(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.seedUser(t, env.defaultUser())

	env.sendCallback(t, 1001, 1001, "cb-grp", "grp:ask")

	step, _, ok, err := env.st.DialogByChat(1001)
	if err != nil {
		t.Fatalf("DialogByChat: %v", err)
	}
	if !ok || step != "await_group" {
		t.Fatalf("dialog after grp:ask = (%q, ok=%v), want (await_group, true)", step, ok)
	}
	msg := env.api.lastMessage(t)
	if !strings.Contains(msg.text, "Введите код группы (например 241-337)") {
		t.Errorf("grp:ask message = %q, want group prompt", msg.text)
	}
	if ans := env.api.lastAnswer(t); ans.id != "cb-grp" {
		t.Errorf("answer callback id = %q, want cb-grp", ans.id)
	}
}

func TestTestCallbackStartsCycle(t *testing.T) {
	cases := []struct {
		delay int
		data  string
	}{
		{60, "test:60"},
		{120, "test:120"},
		{300, "test:300"},
	}
	for _, tc := range cases {
		t.Run(tc.data, func(t *testing.T) {
			now := testTime(2027, 1, 11, 10, 0)
			env := newHandlerEnv(t, now)
			env.seedUser(t, env.defaultUser())

			env.sendCallback(t, 1001, 1001, "cb-test", tc.data)

			a, ok, err := env.st.AlarmByChat(1001)
			if err != nil {
				t.Fatalf("AlarmByChat: %v", err)
			}
			if !ok {
				t.Fatal("alarm after test callback = absent, want active test cycle")
			}
			if !a.Test {
				t.Error("alarm.Test = false, want true")
			}
			wantFire := now.Add(time.Duration(tc.delay) * time.Second)
			if !a.NextFireAt.Equal(wantFire) {
				t.Errorf("alarm.NextFireAt = %v, want %v", a.NextFireAt, wantFire)
			}
			if ans := env.api.lastAnswer(t); ans.id != "cb-test" {
				t.Errorf("answer callback id = %q, want cb-test", ans.id)
			}
		})
	}
}

func TestTestCommandShowsDelayButtons(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.seedUser(t, env.defaultUser())

	env.sendText(t, 1001, "/test")

	msg := env.api.lastMessage(t)
	if msg.kb == nil {
		t.Fatal("/test message kb = nil, want delay buttons")
	}
	want := []Btn{
		{Text: "Через 1 мин", Data: "test:60"},
		{Text: "Через 2 мин", Data: "test:120"},
		{Text: "Через 5 мин", Data: "test:300"},
	}
	for _, w := range want {
		found := false
		for _, got := range flattenKB(msg.kb) {
			if got == w {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("/test keyboard missing %+v; have %+v", w, flattenKB(msg.kb))
		}
	}
}

func TestTestCallbackRefusesActiveAlarm(t *testing.T) {
	now := testTime(2027, 1, 11, 10, 0)
	env := newHandlerEnv(t, now)
	env.seedUser(t, env.defaultUser())
	if err := env.st.SaveAlarm(store.Alarm{
		ChatID:     1001,
		NextFireAt: now,
		Deadline:   now.Add(time.Hour),
		AckToken:   "a-active",
	}); err != nil {
		t.Fatalf("SaveAlarm: %v", err)
	}

	env.sendCallback(t, 1001, 1001, "cb-busy", "test:60")

	a, ok, err := env.st.AlarmByChat(1001)
	if err != nil {
		t.Fatalf("AlarmByChat: %v", err)
	}
	if !ok {
		t.Fatal("alarm after refused test = absent, want original active alarm kept")
	}
	if a.Test || a.AckToken != "a-active" {
		t.Errorf("alarm after refused test = %+v, want unchanged real alarm", a)
	}
	msg := env.api.lastMessage(t)
	if msg.text != "Сейчас идёт будильник, попробуй после него" {
		t.Errorf("busy test message = %q, want refusal", msg.text)
	}
	if ans := env.api.lastAnswer(t); ans.id != "cb-busy" {
		t.Errorf("answer callback id = %q, want cb-busy", ans.id)
	}
}

func TestCommandsAndTestCallbackWithoutUser(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))

	for _, cmd := range []string{"/settings", "/today", "/tomorrow", "/week", "/session", "/diff", "/test"} {
		env.sendText(t, 1001, cmd)
		msg := env.api.lastMessage(t)
		if msg.text != "Сначала введи группу через /start" {
			t.Errorf("%s without user message = %q, want need-group prompt", cmd, msg.text)
		}
	}

	env.sendCallback(t, 1001, 1001, "cb-nouser", "test:60")
	msg := env.api.lastMessage(t)
	if msg.text != "Сначала введи группу через /start" {
		t.Errorf("test:60 without user message = %q, want need-group prompt", msg.text)
	}
	if ans := env.api.lastAnswer(t); ans.id != "cb-nouser" {
		t.Errorf("answer callback id = %q, want cb-nouser", ans.id)
	}
	if _, ok, err := env.st.AlarmByChat(1001); err != nil || ok {
		t.Errorf("alarm without user = (ok=%v, err=%v), want absent", ok, err)
	}
}

func TestAckOwnDeletesAndForeignIsIgnored(t *testing.T) {
	now := testTime(2027, 1, 11, 10, 0)
	env := newHandlerEnv(t, now)
	active := store.Alarm{
		ChatID:     1001,
		DayDate:    testTime(2027, 1, 11, 0, 0),
		Slot:       3,
		NextFireAt: now,
		Deadline:   now.Add(time.Hour),
		AckToken:   "a-1001-3-1",
		Test:       false,
	}
	if err := env.st.SaveAlarm(active); err != nil {
		t.Fatalf("SaveAlarm: %v", err)
	}

	assertStillActive := func(t *testing.T) {
		t.Helper()
		a, ok, err := env.st.AlarmByChat(1001)
		if err != nil {
			t.Fatalf("AlarmByChat: %v", err)
		}
		if !ok {
			t.Fatal("alarm deleted, want still active")
		}
		if a.AckToken != active.AckToken {
			t.Fatalf("alarm AckToken = %q, want %q", a.AckToken, active.AckToken)
		}
	}

	t.Run("foreign chat id ignored silently", func(t *testing.T) {
		env.sendCallback(t, 2002, 2002, "cb-foreign-chat", "ack:a-1001-3-1")
		assertStillActive(t)
		ans := env.api.lastAnswer(t)
		if ans.id != "cb-foreign-chat" {
			t.Errorf("answer callback id = %q, want cb-foreign-chat", ans.id)
		}
		if ans.text != "" {
			t.Errorf("foreign ack answer text = %q, want empty", ans.text)
		}
	})

	t.Run("foreign sender in same chat ignored silently", func(t *testing.T) {
		env.sendCallback(t, 1001, 2002, "cb-foreign-from", "ack:a-1001-3-1")
		assertStillActive(t)
		ans := env.api.lastAnswer(t)
		if ans.id != "cb-foreign-from" {
			t.Errorf("answer callback id = %q, want cb-foreign-from", ans.id)
		}
		if ans.text != "" {
			t.Errorf("foreign sender ack answer text = %q, want empty", ans.text)
		}
	})

	t.Run("token mismatch ignored silently", func(t *testing.T) {
		env.sendCallback(t, 1001, 1001, "cb-wrong-token", "ack:wrong-token")
		assertStillActive(t)
		ans := env.api.lastAnswer(t)
		if ans.id != "cb-wrong-token" {
			t.Errorf("answer callback id = %q, want cb-wrong-token", ans.id)
		}
		if ans.text != "" {
			t.Errorf("wrong token ack answer text = %q, want empty", ans.text)
		}
	})

	if msgs := env.api.messages(); len(msgs) != 0 {
		t.Errorf("ack callbacks sent %d messages, want 0", len(msgs))
	}

	t.Run("own ack deletes alarm", func(t *testing.T) {
		env.sendCallback(t, 1001, 1001, "cb-own", "ack:a-1001-3-1")
		if _, ok, err := env.st.AlarmByChat(1001); err != nil {
			t.Fatalf("AlarmByChat: %v", err)
		} else if ok {
			t.Fatal("alarm after own ack = present, want deleted")
		}
		ans := env.api.lastAnswer(t)
		if ans.id != "cb-own" {
			t.Errorf("answer callback id = %q, want cb-own", ans.id)
		}
		if ans.text != "Готово" {
			t.Errorf("own ack answer text = %q, want Готово", ans.text)
		}
	})
}

func TestTodayAndTomorrow(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.seedUser(t, env.defaultUser())

	env.sendText(t, 1001, "/today")
	msg := env.api.lastMessage(t)
	for _, want := range []string{
		"📅 Расписание 241-337\nПонедельник, 11 января 2027",
		"12:20–13:50 · 3 пара",
		"Проектная деятельность",
		"Зачет",
		"📍 СДО (LMS)",
	} {
		if !strings.Contains(msg.text, want) {
			t.Errorf("/today text = %q, want it to contain %q", msg.text, want)
		}
	}
	if msg.kb != nil {
		t.Errorf("/today kb = %+v, want nil", msg.kb)
	}
	if strings.Contains(msg.text, "──────────────") {
		t.Errorf("/today text = %q, want no dividers in a single-day view", msg.text)
	}

	env.sendText(t, 1001, "/tomorrow")
	msg = env.api.lastMessage(t)
	if !strings.Contains(msg.text, "Вторник, 12 января 2027") {
		t.Errorf("/tomorrow text = %q, want 12 января 2027 header", msg.text)
	}
	if !strings.Contains(msg.text, "Цифровые методы обработки информации") {
		t.Errorf("/tomorrow text = %q, want lesson of 12 Jan", msg.text)
	}
	if strings.Contains(msg.text, "──────────────") {
		t.Errorf("/tomorrow text = %q, want no dividers in a single-day view", msg.text)
	}
}

func TestTodayCacheError(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.fetcher.err = errors.New("dmami down")
	env.seedUser(t, env.defaultUser())

	env.sendText(t, 1001, "/today")
	msg := env.api.lastMessage(t)
	if msg.text != "⚠ Не удалось получить расписание, попробуй позже" {
		t.Errorf("/today cache error message = %q, want schedule error", msg.text)
	}
}

func TestHelpUnknownTextAndCommandArgs(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))

	env.sendText(t, 1001, "/help")
	msg := env.api.lastMessage(t)
	for _, cmd := range []string{"/start", "/settings", "/today", "/tomorrow", "/week", "/session", "/diff", "/test", "/help"} {
		if !strings.Contains(msg.text, cmd) {
			t.Errorf("/help text = %q, missing %s", msg.text, cmd)
		}
	}

	env.sendText(t, 1001, "просто текст")
	msg = env.api.lastMessage(t)
	if !strings.Contains(msg.text, "/help") {
		t.Errorf("unknown text message = %q, want /help hint", msg.text)
	}

	env.sendText(t, 1001, "/unknown")
	msg = env.api.lastMessage(t)
	if !strings.Contains(msg.text, "/help") {
		t.Errorf("unknown command message = %q, want /help hint", msg.text)
	}

	env.sendText(t, 1001, "/start extra args")
	step, _, ok, err := env.st.DialogByChat(1001)
	if err != nil {
		t.Fatalf("DialogByChat: %v", err)
	}
	if !ok || step != "await_group" {
		t.Errorf("dialog after '/start extra args' = (%q, ok=%v), want (await_group, true)", step, ok)
	}
}

func TestSettingsNoopCallbacksKeepAlarm(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.seedUser(t, env.defaultUser())
	active := store.Alarm{
		ChatID:     1001,
		NextFireAt: env.clk.now,
		Deadline:   env.clk.now.Add(time.Hour),
		AckToken:   "a-keep",
	}
	if err := env.st.SaveAlarm(active); err != nil {
		t.Fatalf("SaveAlarm: %v", err)
	}

	for _, data := range []string{"set:offset:10", "set:mode:first", "set:diff:1"} {
		env.sendCallback(t, 1001, 1001, "cb-"+data, data)
		a, ok, err := env.st.AlarmByChat(1001)
		if err != nil {
			t.Fatalf("AlarmByChat after no-op %s: %v", data, err)
		}
		if !ok || a.AckToken != "a-keep" {
			t.Fatalf("alarm after no-op %s = (ok=%v, %+v), want kept", data, ok, a)
		}
		msg := env.api.lastMessage(t)
		if msg.kb == nil {
			t.Errorf("menu after no-op %s kb = nil, want resent menu", data)
		}
		if ans := env.api.lastAnswer(t); ans.id != "cb-"+data {
			t.Errorf("answer callback id after no-op %s = %q, want cb-%s", data, ans.id, data)
		}
	}
}

func TestTodayTomorrowInvalidScheduleError(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	u := env.defaultUser()
	u.GroupCode = "000-000"
	env.seedUser(t, u)

	for _, cmd := range []string{"/today", "/tomorrow", "/week", "/session"} {
		env.sendText(t, 1001, cmd)
		msg := env.api.lastMessage(t)
		if msg.text != "⚠ Не удалось получить расписание, попробуй позже" {
			t.Errorf("%s with invalid schedule message = %q, want schedule error", cmd, msg.text)
		}
	}
}

func TestStartInGroupWithoutTopicSendsHintAndDoesNotBind(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	const group = int64(-100200)

	env.sendTextThread(t, group, 0, "/start")

	if _, ok, err := env.st.UserByChatID(group); err != nil || ok {
		t.Fatalf("user after /start outside topic = (ok=%v, err=%v), want absent", ok, err)
	}
	if _, _, ok, err := env.st.DialogByChat(group); err != nil || ok {
		t.Fatalf("dialog after /start outside topic = (ok=%v, err=%v), want absent", ok, err)
	}
	if got := env.fetcher.totalCalls(); got != 0 {
		t.Errorf("schedule fetch calls after /start outside topic = %d, want 0", got)
	}
	msg := env.api.lastMessage(t)
	if msg.chatID != group || msg.threadID != 0 {
		t.Errorf("hint destination = (chat=%d, thread=%d), want (%d, 0)", msg.chatID, msg.threadID, group)
	}
	if msg.kb != nil {
		t.Errorf("hint kb = %+v, want nil", msg.kb)
	}
	if want := "напишите /start внутри той ветки (темы), куда слать уведомления"; msg.text != want {
		t.Errorf("hint text = %q, want %q", msg.text, want)
	}
}

func TestStartInGroupTopicBindsGroupWithFixedSettings(t *testing.T) {
	now := testTime(2027, 1, 11, 10, 0)
	env := newHandlerEnv(t, now)
	const group = int64(-100200)

	env.sendTextThread(t, group, 7, "/start")

	step, tmp, ok, err := env.st.DialogByChat(group)
	if err != nil {
		t.Fatalf("DialogByChat: %v", err)
	}
	if !ok || step != "await_group" {
		t.Fatalf("dialog after group /start = (%q, tmp=%q, ok=%v), want (await_group, ok=true)", step, tmp, ok)
	}
	msg := env.api.lastMessage(t)
	if msg.chatID != group || msg.threadID != 7 {
		t.Errorf("prompt destination = (chat=%d, thread=%d), want (%d, 7)", msg.chatID, msg.threadID, group)
	}
	if !strings.Contains(msg.text, "Введите код группы (например 241-337)") {
		t.Errorf("prompt text = %q, want group-code prompt", msg.text)
	}
	if msg.kb != nil {
		t.Errorf("prompt kb = %+v, want nil", msg.kb)
	}

	env.sendTextThread(t, group, 7, "241-337")

	u := env.user(t, group)
	if u.ChatID != group {
		t.Errorf("ChatID = %d, want %d", u.ChatID, group)
	}
	if u.ThreadID != 7 {
		t.Errorf("ThreadID = %d, want 7", u.ThreadID)
	}
	if u.GroupCode != "241-337" {
		t.Errorf("GroupCode = %q, want 241-337", u.GroupCode)
	}
	if u.OffsetMin != 10 {
		t.Errorf("OffsetMin = %d, want 10", u.OffsetMin)
	}
	if u.Mode != "all" {
		t.Errorf("Mode = %q, want all", u.Mode)
	}
	if !u.DiffEnabled {
		t.Error("DiffEnabled = false, want true")
	}
	if u.RepeatSec != 60 {
		t.Errorf("RepeatSec = %d, want 60", u.RepeatSec)
	}
	if !u.CreatedAt.Equal(now) {
		t.Errorf("CreatedAt = %v, want %v", u.CreatedAt, now)
	}
	if _, _, ok, err := env.st.DialogByChat(group); err != nil || ok {
		t.Errorf("dialog after group binding = (ok=%v, err=%v), want cleared", ok, err)
	}
	msg = env.api.lastMessage(t)
	if msg.chatID != group || msg.threadID != 7 {
		t.Errorf("confirmation destination = (chat=%d, thread=%d), want (%d, 7)", msg.chatID, msg.threadID, group)
	}
	if msg.kb != nil {
		t.Errorf("confirmation kb = %+v, want nil", msg.kb)
	}
	want := "✅ Группа 241-337 сохранена — уведомления придут сюда за 10 мин до каждого события (пара или экзамен)"
	if msg.text != want {
		t.Errorf("confirmation text = %q, want %q", msg.text, want)
	}

	// Repeated /start in another topic rewrites the topic without questions
	// and keeps the fixed group settings.
	env.sendTextThread(t, group, 9, "/start")
	env.sendTextThread(t, group, 9, "241-337")
	u = env.user(t, group)
	if u.ThreadID != 9 {
		t.Errorf("ThreadID after re-bind = %d, want 9", u.ThreadID)
	}
	if u.OffsetMin != 10 || u.Mode != "all" || !u.DiffEnabled || u.RepeatSec != 60 {
		t.Errorf("settings after re-bind = %+v, want fixed 10/all/diff-on/repeat-60", u)
	}
	if !u.CreatedAt.Equal(now) {
		t.Errorf("CreatedAt after re-bind = %v, want %v", u.CreatedAt, now)
	}
	if msg := env.api.lastMessage(t); msg.threadID != 9 {
		t.Errorf("re-bind confirmation thread = %d, want 9", msg.threadID)
	}
}

func TestGroupBindInvalidCodeKeepsDialogAndPreviousError(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	const group = int64(-100200)

	env.sendTextThread(t, group, 7, "/start")
	env.sendTextThread(t, group, 7, "000-000")

	if _, ok, err := env.st.UserByChatID(group); err != nil || ok {
		t.Errorf("user after invalid group code = (ok=%v, err=%v), want absent", ok, err)
	}
	step, _, ok, err := env.st.DialogByChat(group)
	if err != nil {
		t.Fatalf("DialogByChat: %v", err)
	}
	if !ok || step != "await_group" {
		t.Errorf("dialog after invalid code = (%q, ok=%v), want (await_group, true)", step, ok)
	}
	msg := env.api.lastMessage(t)
	if msg.chatID != group || msg.threadID != 7 {
		t.Errorf("error destination = (chat=%d, thread=%d), want (%d, 7)", msg.chatID, msg.threadID, group)
	}
	if msg.text != "Группа не найдена, проверь код (например 241-337)" {
		t.Errorf("invalid code text = %q, want previous error text", msg.text)
	}
}

func TestGroupSettingsModeMenu(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	const group = int64(-100200)
	gu := env.groupUser(7)
	gu.RepeatSec = 60
	env.seedUser(t, gu)

	env.sendTextThread(t, group, 9, "/settings")

	msg := env.api.lastMessage(t)
	if msg.chatID != group || msg.threadID != 9 {
		t.Errorf("settings destination = (chat=%d, thread=%d), want (%d, 9)", msg.chatID, msg.threadID, group)
	}
	wantText := settingsText(gu) + "\n\nВ группах меняется только режим"
	if msg.text != wantText {
		t.Errorf("group settings text = %q, want %q", msg.text, wantText)
	}
	for _, want := range []string{"⚙️ Настройки", "все пары", "В группах меняется только режим", "📎 Группа: 241-337"} {
		if !strings.Contains(msg.text, want) {
			t.Errorf("group settings text = %q, want substring %q", msg.text, want)
		}
	}
	if strings.Contains(msg.text, "только 1-я пара") {
		t.Errorf("group settings text = %q, must not contain first-pair mode", msg.text)
	}
	if msg.kb == nil {
		t.Fatal("group settings kb = nil, want mode menu")
	}
	wantKB := InlineKB{{
		{Text: "Все пары", Data: "set:mode:all"},
		{Text: "Только сессия", Data: "set:mode:session"},
	}}
	if len(*msg.kb) != len(wantKB) {
		t.Fatalf("group settings kb rows = %d, want %d; have %+v", len(*msg.kb), len(wantKB), *msg.kb)
	}
	for i := range wantKB {
		if len((*msg.kb)[i]) != len(wantKB[i]) {
			t.Fatalf("group settings kb row %d = %+v, want %+v", i, (*msg.kb)[i], wantKB[i])
		}
		for j := range wantKB[i] {
			if (*msg.kb)[i][j] != wantKB[i][j] {
				t.Errorf("group settings kb[%d][%d] = %+v, want %+v", i, j, (*msg.kb)[i][j], wantKB[i][j])
			}
		}
	}
}

func TestGroupSettingsUnboundNeedGroup(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	const group = int64(-100200)

	env.sendTextThread(t, group, 7, "/settings")
	msg := env.api.lastMessage(t)
	if msg.chatID != group || msg.threadID != 7 {
		t.Errorf("settings destination = (chat=%d, thread=%d), want (%d, 7)", msg.chatID, msg.threadID, group)
	}
	if msg.text != msgNeedGroup {
		t.Errorf("unbound group settings text = %q, want %q", msg.text, msgNeedGroup)
	}
	if msg.kb != nil {
		t.Errorf("unbound group settings kb = %+v, want nil", msg.kb)
	}

	// A row without a bound group code also gets the need-group reply.
	env.seedUser(t, store.User{ChatID: group, ThreadID: 7, Mode: "all", OffsetMin: 10})
	env.sendTextThread(t, group, 7, "/settings")
	msg = env.api.lastMessage(t)
	if msg.text != msgNeedGroup || msg.kb != nil {
		t.Errorf("empty-group-code settings = (%q, kb=%+v), want (%q, nil)", msg.text, msg.kb, msgNeedGroup)
	}
}

func (e *handlerEnv) sendCallbackMsgID(t *testing.T, chatID, fromChatID int64, msgID int, id, data string) error {
	t.Helper()
	return e.bot.Handle(context.Background(), Update{
		ChatID:       chatID,
		FromChatID:   fromChatID,
		MsgID:        msgID,
		CallbackID:   id,
		CallbackData: data,
		FirstName:    "Test",
		UserName:     "test",
	})
}

func TestGroupModeChangeSession(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	const group = int64(-100200)
	env.seedUser(t, env.groupUser(7))
	if err := env.st.SaveAlarm(store.Alarm{
		ChatID:     group,
		NextFireAt: env.clk.now,
		Deadline:   env.clk.now.Add(time.Hour),
		AckToken:   "a-grp",
	}); err != nil {
		t.Fatalf("SaveAlarm: %v", err)
	}
	beforeMsgs := len(env.api.messages())

	if err := env.sendCallbackMsgID(t, group, 1001, 77, "cb-mode-session", "set:mode:session"); err != nil {
		t.Fatalf("Handle(callback=set:mode:session) error = %v", err)
	}
	if u := env.user(t, group); u.Mode != "session" {
		t.Errorf("Mode = %q, want session", u.Mode)
	}
	// Changing settings cancels any active alarm cycle for the chat.
	if _, ok, err := env.st.AlarmByChat(group); err != nil || ok {
		t.Errorf("alarm after mode change = (ok=%v, err=%v), want cancelled", ok, err)
	}
	if ans := env.api.lastAnswer(t); ans.id != "cb-mode-session" || ans.text != "Режим: только сессия" {
		t.Errorf("answer = %+v, want id cb-mode-session and session label", ans)
	}
	if del := env.api.lastDeleted(t); del.chatID != group || del.messageID != 77 {
		t.Errorf("deleted message = %+v, want chat %d msg 77", del, group)
	}
	if after := len(env.api.messages()); after != beforeMsgs {
		t.Errorf("messages after group mode change = %d, want %d (no menu re-send)", after, beforeMsgs)
	}
}

func TestGroupModeSameNoSideEffects(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	const group = int64(-100200)
	gu := env.groupUser(7)
	env.seedUser(t, gu)
	if err := env.st.SaveAlarm(store.Alarm{
		ChatID:     group,
		NextFireAt: env.clk.now,
		Deadline:   env.clk.now.Add(time.Hour),
		AckToken:   "a-grp-keep",
	}); err != nil {
		t.Fatalf("SaveAlarm: %v", err)
	}

	env.sendCallbackThread(t, group, 1001, 7, "cb-mode-all", "set:mode:all")
	u := env.user(t, group)
	if u.Mode != "all" || u.ThreadID != 7 || u.GroupCode != "241-337" || u.OffsetMin != 10 || !u.CreatedAt.Equal(gu.CreatedAt) {
		t.Errorf("user after same-mode press = %+v, want untouched settings of %+v", u, gu)
	}
	a, ok, err := env.st.AlarmByChat(group)
	if err != nil {
		t.Fatalf("AlarmByChat: %v", err)
	}
	if !ok || a.AckToken != "a-grp-keep" {
		t.Errorf("alarm after same-mode press = (ok=%v, %+v), want kept", ok, a)
	}
	if ans := env.api.lastAnswer(t); ans.id != "cb-mode-all" || ans.text != "Режим: все пары" {
		t.Errorf("answer = %+v, want id cb-mode-all and all-pairs label", ans)
	}
	if del := env.api.lastDeleted(t); del.chatID != group || del.messageID != 1 {
		t.Errorf("deleted message = %+v, want chat %d msg 1", del, group)
	}
}

func TestGroupModeFirstRejected(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	const group = int64(-100200)
	env.seedUser(t, env.groupUser(7))

	env.sendCallbackThread(t, group, 1001, 7, "cb-mode-first", "set:mode:first")
	if u := env.user(t, group); u.Mode != "all" {
		t.Errorf("Mode = %q, want all unchanged", u.Mode)
	}
	if ans := env.api.lastAnswer(t); ans.id != "cb-mode-first" || ans.text != "" {
		t.Errorf("answer = %+v, want cb-mode-first and empty text", ans)
	}
	if n := len(env.api.deletedMessages()); n != 0 {
		t.Errorf("deletes = %d, want 0", n)
	}
}

func TestGroupLegacySetIgnored(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	const group = int64(-100200)
	gu := env.groupUser(7)
	gu.RepeatSec = 60
	env.seedUser(t, gu)

	env.sendCallbackThread(t, group, 1001, 7, "cb-grp-offset", "set:offset:5")
	u := env.user(t, group)
	if u.OffsetMin != 10 || u.RepeatSec != 60 || u.Mode != "all" || !u.CreatedAt.Equal(gu.CreatedAt) {
		t.Errorf("user after group set:offset:5 = %+v, want untouched settings of %+v", u, gu)
	}
	if ans := env.api.lastAnswer(t); ans.id != "cb-grp-offset" || ans.text != "" {
		t.Errorf("answer = %+v, want cb-grp-offset and empty text", ans)
	}
	if n := len(env.api.deletedMessages()); n != 0 {
		t.Errorf("deletes = %d, want 0", n)
	}
	if n := len(env.api.messages()); n != 0 {
		t.Errorf("messages = %d, want 0", n)
	}
}

func TestGroupModeDeleteFailureKeepsState(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	const group = int64(-100200)
	env.seedUser(t, env.groupUser(7))
	env.api.deleteErr = errors.New("delete failed")

	if err := env.sendCallbackMsgID(t, group, 1001, 77, "cb-mode-fail", "set:mode:session"); err != nil {
		t.Fatalf("Handle(callback=set:mode:session) error = %v, want nil", err)
	}
	if u := env.user(t, group); u.Mode != "session" {
		t.Errorf("Mode = %q, want session saved", u.Mode)
	}
	if ans := env.api.lastAnswer(t); ans.id != "cb-mode-fail" || ans.text != "Режим: только сессия" {
		t.Errorf("answer = %+v, want toast despite delete failure", ans)
	}
	if len(env.api.deletedMessages()) != 1 {
		t.Errorf("delete attempts = %d, want 1", len(env.api.deletedMessages()))
	}
	if n := len(env.api.messages()); n != 0 {
		t.Errorf("messages = %d, want 0 (no re-send)", n)
	}
}

func TestGroupRebindPreservesMode(t *testing.T) {
	now := testTime(2027, 1, 11, 10, 0)
	env := newHandlerEnv(t, now)
	const group = int64(-100200)
	created := testTime(2026, 9, 1, 12, 30)
	env.seedUser(t, store.User{
		ChatID:      group,
		ThreadID:    55,
		GroupCode:   "241-337",
		OffsetMin:   60,
		RepeatSec:   120,
		Mode:        "session",
		DiffEnabled: false,
		CreatedAt:   created,
	})

	env.sendTextThread(t, group, 66, "/start")
	env.sendTextThread(t, group, 66, "241-337")

	u := env.user(t, group)
	if u.ThreadID != 66 {
		t.Errorf("ThreadID = %d, want 66", u.ThreadID)
	}
	if u.Mode != "session" {
		t.Errorf("Mode = %q, want session preserved", u.Mode)
	}
	if u.OffsetMin != 10 || u.RepeatSec != 60 || !u.DiffEnabled {
		t.Errorf("fixed settings = (offset=%d, repeat=%d, diff=%v), want (10, 60, true)", u.OffsetMin, u.RepeatSec, u.DiffEnabled)
	}
	if !u.CreatedAt.Equal(created) {
		t.Errorf("CreatedAt = %v, want %v", u.CreatedAt, created)
	}

	// A fresh group bind defaults to mode all.
	const fresh = int64(-100300)
	env.sendTextThread(t, fresh, 5, "/start")
	env.sendTextThread(t, fresh, 5, "241-337")
	if fu := env.user(t, fresh); fu.Mode != "all" {
		t.Errorf("fresh group Mode = %q, want all", fu.Mode)
	}
}

func TestPrivateModeChangeDoesNotDelete(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.seedUser(t, env.defaultUser())

	env.sendCallback(t, 1001, 1001, "cb-priv-mode", "set:mode:session")
	if u := env.user(t, 1001); u.Mode != "session" {
		t.Errorf("Mode = %q, want session", u.Mode)
	}
	if n := len(env.api.deletedMessages()); n != 0 {
		t.Errorf("deletes in private chat = %d, want 0", n)
	}
	msg := env.api.lastMessage(t)
	if msg.kb == nil || !strings.Contains(msg.text, "только сессия") {
		t.Errorf("resent private menu = %+v, want menu with session mode", msg)
	}
}

func TestGroupTestFlowUsesThreadAndPlainAlarmSend(t *testing.T) {
	now := testTime(2027, 1, 11, 10, 0)
	env := newHandlerEnv(t, now)
	const group = int64(-100200)
	env.seedUser(t, env.groupUser(7))

	env.sendTextThread(t, group, 7, "/test")
	msg := env.api.lastMessage(t)
	if msg.chatID != group || msg.threadID != 7 {
		t.Errorf("/test menu destination = (chat=%d, thread=%d), want (%d, 7)", msg.chatID, msg.threadID, group)
	}
	if msg.kb == nil {
		t.Fatal("/test group menu kb = nil, want delay buttons")
	}
	for _, wantData := range []string{"test:60", "test:120", "test:300"} {
		if _, ok := findButton(msg.kb, wantData); !ok {
			t.Errorf("/test group menu missing button %s", wantData)
		}
	}

	env.sendCallbackThread(t, group, 1001, 7, "cb-test", "test:60")
	a, ok, err := env.st.AlarmByChat(group)
	if err != nil {
		t.Fatalf("AlarmByChat: %v", err)
	}
	if !ok || !a.Test {
		t.Fatalf("alarm after group test callback = (ok=%v, %+v), want active test cycle", ok, a)
	}
	if wantFire := now.Add(time.Minute); !a.NextFireAt.Equal(wantFire) {
		t.Errorf("NextFireAt = %v, want %v", a.NextFireAt, wantFire)
	}
	if ans := env.api.lastAnswer(t); ans.id != "cb-test" {
		t.Errorf("answer callback id = %q, want cb-test", ans.id)
	}

	// At fire time the alarm path sends the plain test message into thread 7.
	env.clk.now = now.Add(time.Minute)
	u := env.user(t, group)
	if err := env.eng.TickUser(context.Background(), u, nil, false, time.Time{}, env.clk.now); err != nil {
		t.Fatalf("TickUser(test): %v", err)
	}
	msg = env.api.lastMessage(t)
	if msg.chatID != group || msg.threadID != 7 {
		t.Errorf("test alarm destination = (chat=%d, thread=%d), want (%d, 7)", msg.chatID, msg.threadID, group)
	}
	if msg.kb != nil {
		t.Errorf("group test alarm kb = %+v, want nil (plain, no ack button)", msg.kb)
	}
	if !strings.Contains(msg.text, "🧪 Тест TgNotifBot") {
		t.Errorf("group test alarm text = %q, want test text", msg.text)
	}
}

func TestGroupAlarmTickSendsToThreadWithoutButton(t *testing.T) {
	now := testTime(2027, 1, 11, 12, 10)
	env := newHandlerEnv(t, now)
	const group = int64(-100200)
	env.seedUser(t, env.groupUser(7))
	u := env.user(t, group)
	sched, _, err := env.cache.Get(context.Background(), "241-337")
	if err != nil {
		t.Fatalf("cache.Get: %v", err)
	}

	if err := env.eng.TickUser(context.Background(), u, sched, false, time.Time{}, now); err != nil {
		t.Fatalf("TickUser: %v", err)
	}
	msgs := env.api.messages()
	if len(msgs) != 1 {
		t.Fatalf("messages after group alarm tick = %d, want 1", len(msgs))
	}
	msg := msgs[0]
	if msg.chatID != group || msg.threadID != 7 {
		t.Errorf("group alarm destination = (chat=%d, thread=%d), want (%d, 7)", msg.chatID, msg.threadID, group)
	}
	if msg.kb != nil {
		t.Errorf("group alarm kb = %+v, want nil", msg.kb)
	}
	if !strings.Contains(msg.text, "🔔 241-337, сессия:") {
		t.Errorf("group alarm text = %q, want session cycle text (fixture now is inside the session period)", msg.text)
	}
	if !strings.HasSuffix(msg.text, "\n") || strings.HasSuffix(msg.text, "\n\n") {
		t.Errorf("group alarm text = %q, want exactly one trailing newline", msg.text)
	}
}

func TestGroupDayAndHelpCommands(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	const group = int64(-100200)
	env.seedUser(t, env.groupUser(7))

	for _, cmd := range []string{"/today", "/tomorrow", "/week", "/session", "/help"} {
		env.sendTextThread(t, group, 7, cmd)
		msg := env.api.lastMessage(t)
		if msg.chatID != group || msg.threadID != 7 {
			t.Errorf("%s destination = (chat=%d, thread=%d), want (%d, 7)", cmd, msg.chatID, msg.threadID, group)
		}
		if msg.kb != nil {
			t.Errorf("%s kb = %+v, want nil", cmd, msg.kb)
		}
		if cmd == "/help" && !strings.Contains(msg.text, "/settings") {
			t.Errorf("/help group text = %q, want command list", msg.text)
		}
	}

	// Without a bound group the previous need-group text is sent in the topic.
	env2 := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env2.sendTextThread(t, group, 7, "/today")
	msg := env2.api.lastMessage(t)
	if msg.threadID != 7 || msg.text != "Сначала введи группу через /start" {
		t.Errorf("unbound group /today = (thread=%d, text=%q), want need-group prompt in thread 7", msg.threadID, msg.text)
	}
}

func TestGroupRepliesUseOriginThreadNotBoundTopic(t *testing.T) {
	const group = int64(-100200)
	const bound = int64(7)
	const origin = int64(3)

	t.Run("commands", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.seedUser(t, env.groupUser(bound))

		for _, cmd := range []string{"/today", "/tomorrow", "/week", "/session", "/diff", "/help", "/settings", "/test"} {
			env.sendTextThread(t, group, origin, cmd)
			msg := env.api.lastMessage(t)
			if msg.chatID != group || msg.threadID != origin {
				t.Errorf("%s from topic %d = (chat=%d, thread=%d), want (%d, %d)", cmd, origin, msg.chatID, msg.threadID, group, origin)
			}
		}
	})

	t.Run("callbacks", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.seedUser(t, env.groupUser(bound))

		env.sendCallbackThread(t, group, 1001, origin, "cb-test-ask", "test:ask")
		msg := env.api.lastMessage(t)
		if msg.chatID != group || msg.threadID != origin || msg.kb == nil {
			t.Errorf("test:ask from topic %d = (chat=%d, thread=%d, kb=%v), want (%d, %d, menu)", origin, msg.chatID, msg.threadID, msg.kb, group, origin)
		}

		env.sendCallbackThread(t, group, 1001, origin, "cb-session-list", "session:list")
		msg = env.api.lastMessage(t)
		if msg.chatID != group || msg.threadID != origin {
			t.Errorf("session:list from topic %d = (chat=%d, thread=%d), want (%d, %d)", origin, msg.chatID, msg.threadID, group, origin)
		}
	})

	t.Run("errors", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		gu := env.groupUser(bound)
		gu.GroupCode = "000-000"
		env.seedUser(t, gu)

		for _, cmd := range []string{"/today", "/week", "/session"} {
			env.sendTextThread(t, group, origin, cmd)
			msg := env.api.lastMessage(t)
			if msg.chatID != group || msg.threadID != origin || msg.text != "⚠ Не удалось получить расписание, попробуй позже" {
				t.Errorf("%s error from topic %d = (chat=%d, thread=%d, text=%q), want (%d, %d)", cmd, origin, msg.chatID, msg.threadID, msg.text, group, origin)
			}
		}
	})

	t.Run("start hint in topic", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.seedUser(t, env.groupUser(bound))

		env.sendTextThread(t, group, origin, "/start")
		msg := env.api.lastMessage(t)
		if msg.chatID != group || msg.threadID != origin {
			t.Errorf("/start prompt from topic %d = (chat=%d, thread=%d), want (%d, %d)", origin, msg.chatID, msg.threadID, group, origin)
		}
	})

	t.Run("private chat stays thread 0", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.seedUser(t, env.defaultUser())

		for _, cmd := range []string{"/today", "/tomorrow", "/week", "/session", "/diff", "/help", "/settings", "/test"} {
			env.sendText(t, 1001, cmd)
			msg := env.api.lastMessage(t)
			if msg.chatID != 1001 || msg.threadID != 0 {
				t.Errorf("private %s = (chat=%d, thread=%d), want (1001, 0)", cmd, msg.chatID, msg.threadID)
			}
		}
	})
}

func TestAckCallbackMutesTargetOnNextTick(t *testing.T) {
	now := testTime(2027, 1, 11, 12, 10)
	env := newHandlerEnv(t, now)
	env.seedUser(t, env.defaultUser())
	ctx := context.Background()

	sched, _, err := env.cache.Get(ctx, "241-337")
	if err != nil {
		t.Fatalf("cache.Get: %v", err)
	}
	u := env.user(t, 1001)
	if err := env.eng.TickUser(ctx, u, sched, false, time.Time{}, now); err != nil {
		t.Fatalf("TickUser: %v", err)
	}
	if msgs := env.api.messages(); len(msgs) != 1 {
		t.Fatalf("messages after alarm send = %d, want 1", len(msgs))
	}
	active, ok, err := env.st.AlarmByChat(1001)
	if err != nil || !ok {
		t.Fatalf("AlarmByChat after send = (ok=%v, err=%v), want active", ok, err)
	}

	env.sendCallback(t, 1001, 1001, "cb-ack", "ack:"+active.AckToken)
	ans := env.api.lastAnswer(t)
	if ans.id != "cb-ack" || ans.text != "Готово" {
		t.Fatalf("own ack answer = %+v, want id cb-ack text Готово", ans)
	}
	if _, ok, err := env.st.AlarmByChat(1001); err != nil || ok {
		t.Fatalf("AlarmByChat after ack = (ok=%v, err=%v), want deleted", ok, err)
	}
	if msgs := env.api.messages(); len(msgs) != 1 {
		t.Fatalf("messages after ack = %d, want 1", len(msgs))
	}

	// Advance 30 s and tick inside the same lesson window: the acked target
	// must stay muted, so no message is sent and no row is recreated.
	env.clk.now = now.Add(30 * time.Second)
	if err := env.eng.TickUser(ctx, u, sched, false, time.Time{}, env.clk.now); err != nil {
		t.Fatalf("TickUser after ack: %v", err)
	}
	if msgs := env.api.messages(); len(msgs) != 1 {
		t.Fatalf("messages after acked tick = %d, want 1 (muted)", len(msgs))
	}
	if _, ok, err := env.st.AlarmByChat(1001); err != nil || ok {
		t.Fatalf("AlarmByChat after acked tick = (ok=%v, err=%v), want absent", ok, err)
	}
}
