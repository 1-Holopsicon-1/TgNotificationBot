package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestHandleRouting(t *testing.T) {
	t.Run("command routes to command handler", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.sendText(t, 1001, "/help")
		msg := env.api.lastMessage(t)
		for _, cmd := range []string{"/start", "/settings", "/today", "/tomorrow", "/week", "/session", "/diff", "/test", "/help"} {
			if !strings.Contains(msg.text, cmd) {
				t.Errorf("help text = %q, missing %s", msg.text, cmd)
			}
		}
		for _, want := range []string{"/today — пары сегодня", "/tomorrow — пары завтра", "/week — расписание на неделю"} {
			if !strings.Contains(msg.text, want) {
				t.Errorf("help text = %q, missing %q", msg.text, want)
			}
		}
	})

	t.Run("callback routes to callback handler", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.seedUser(t, env.defaultUser())
		env.sendCallback(t, 1001, 1001, "cb-route", "set:offset:60")
		if u := env.user(t, 1001); u.OffsetMin != 60 {
			t.Errorf("OffsetMin = %d, want 60", u.OffsetMin)
		}
		msg := env.api.lastMessage(t)
		if !strings.Contains(msg.text, "⏰ Интервал (текущий: 60)") {
			t.Errorf("resent menu = %q, want interval 60", msg.text)
		}
	})

	t.Run("text in await_group routes to FSM", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		if err := env.st.SetDialog(1001, "await_group", ""); err != nil {
			t.Fatalf("SetDialog: %v", err)
		}
		env.sendText(t, 1001, "241-337")
		u := env.user(t, 1001)
		if u.GroupCode != "241-337" {
			t.Errorf("GroupCode = %q, want 241-337", u.GroupCode)
		}
		if step, _, ok, err := env.st.DialogByChat(1001); err != nil || !ok || step != "ask_session" {
			t.Errorf("dialog after FSM step = (%q, ok=%v, err=%v), want ask_session", step, ok, err)
		}
	})

	t.Run("unknown text outside FSM points to help", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.sendText(t, 1001, "hello")
		msg := env.api.lastMessage(t)
		if !strings.Contains(msg.text, "/help") {
			t.Errorf("unknown text message = %q, want /help hint", msg.text)
		}
	})
}

func TestConvertUpdate(t *testing.T) {
	t.Run("message", func(t *testing.T) {
		tu := tgbotapi.Update{
			UpdateID: 7,
			Message: &tgbotapi.Message{
				MessageID: 10,
				From: &tgbotapi.User{
					ID:        42,
					FirstName: "Ivan",
					UserName:  "ivan",
				},
				Chat: &tgbotapi.Chat{ID: 1001},
				Text: "/start arg",
			},
		}
		got, ok := convertUpdate(tu)
		if !ok {
			t.Fatal("convertUpdate(message) ok = false, want true")
		}
		if got.ChatID != 1001 || got.FromChatID != 42 || got.MsgID != 10 {
			t.Errorf("ids = (ChatID=%d, FromChatID=%d, MsgID=%d), want (1001, 42, 10)", got.ChatID, got.FromChatID, got.MsgID)
		}
		if got.Text != "/start arg" {
			t.Errorf("Text = %q, want %q", got.Text, "/start arg")
		}
		if got.FirstName != "Ivan" || got.UserName != "ivan" {
			t.Errorf("names = (%q, %q), want (Ivan, ivan)", got.FirstName, got.UserName)
		}
		if got.CallbackID != "" || got.CallbackData != "" {
			t.Errorf("callback fields = (%q, %q), want empty", got.CallbackID, got.CallbackData)
		}
	})

	t.Run("callback", func(t *testing.T) {
		tu := tgbotapi.Update{
			UpdateID: 8,
			CallbackQuery: &tgbotapi.CallbackQuery{
				ID: "cb-1",
				From: &tgbotapi.User{
					ID:        2002,
					FirstName: "Petr",
					UserName:  "petr",
				},
				Message: &tgbotapi.Message{
					MessageID: 55,
					Chat:      &tgbotapi.Chat{ID: 1001},
				},
				Data: "set:offset:60",
			},
		}
		got, ok := convertUpdate(tu)
		if !ok {
			t.Fatal("convertUpdate(callback) ok = false, want true")
		}
		if got.ChatID != 1001 || got.FromChatID != 2002 || got.MsgID != 55 {
			t.Errorf("ids = (ChatID=%d, FromChatID=%d, MsgID=%d), want (1001, 2002, 55)", got.ChatID, got.FromChatID, got.MsgID)
		}
		if got.CallbackID != "cb-1" || got.CallbackData != "set:offset:60" {
			t.Errorf("callback = (%q, %q), want (cb-1, set:offset:60)", got.CallbackID, got.CallbackData)
		}
		if got.FirstName != "Petr" || got.UserName != "petr" {
			t.Errorf("names = (%q, %q), want (Petr, petr)", got.FirstName, got.UserName)
		}
	})

	t.Run("unsupported update", func(t *testing.T) {
		if _, ok := convertUpdate(tgbotapi.Update{UpdateID: 9}); ok {
			t.Fatal("convertUpdate(empty) ok = true, want false")
		}
	})
}

func TestDecodeRawUpdateThreadAndChannels(t *testing.T) {
	t.Run("message in forum topic", func(t *testing.T) {
		raw := []byte(`{"update_id":11,"message":{"message_id":5,"from":{"id":42,"first_name":"Ivan","username":"ivan"},"chat":{"id":-100200,"type":"supergroup"},"message_thread_id":7,"text":"/start"}}`)
		got, id, ok := decodeRawUpdate(raw)
		if !ok {
			t.Fatal("decodeRawUpdate(message in topic) ok = false, want true")
		}
		if id != 11 {
			t.Errorf("update id = %d, want 11", id)
		}
		if got.ChatID != -100200 || got.FromChatID != 42 || got.ThreadID != 7 {
			t.Errorf("ids = (ChatID=%d, FromChatID=%d, ThreadID=%d), want (-100200, 42, 7)", got.ChatID, got.FromChatID, got.ThreadID)
		}
		if got.Text != "/start" {
			t.Errorf("Text = %q, want /start", got.Text)
		}
	})

	t.Run("message without thread", func(t *testing.T) {
		raw := []byte(`{"update_id":12,"message":{"message_id":6,"from":{"id":42,"first_name":"Ivan"},"chat":{"id":42,"type":"private"},"text":"/help"}}`)
		got, _, ok := decodeRawUpdate(raw)
		if !ok {
			t.Fatal("decodeRawUpdate(private message) ok = false, want true")
		}
		if got.ThreadID != 0 {
			t.Errorf("ThreadID = %d, want 0 when message_thread_id is absent", got.ThreadID)
		}
	})

	t.Run("callback in forum topic", func(t *testing.T) {
		raw := []byte(`{"update_id":13,"callback_query":{"id":"cb-1","from":{"id":2002,"first_name":"Petr"},"message":{"message_id":55,"chat":{"id":-100200,"type":"supergroup"},"message_thread_id":9},"data":"test:60"}}`)
		got, _, ok := decodeRawUpdate(raw)
		if !ok {
			t.Fatal("decodeRawUpdate(callback in topic) ok = false, want true")
		}
		if got.ChatID != -100200 || got.FromChatID != 2002 || got.ThreadID != 9 {
			t.Errorf("ids = (ChatID=%d, FromChatID=%d, ThreadID=%d), want (-100200, 2002, 9)", got.ChatID, got.FromChatID, got.ThreadID)
		}
		if got.CallbackID != "cb-1" || got.CallbackData != "test:60" {
			t.Errorf("callback = (%q, %q), want (cb-1, test:60)", got.CallbackID, got.CallbackData)
		}
	})

	t.Run("channel post is ignored", func(t *testing.T) {
		raw := []byte(`{"update_id":14,"channel_post":{"message_id":7,"chat":{"id":-1000000000001,"type":"channel"},"text":"/start"}}`)
		if _, _, ok := decodeRawUpdate(raw); ok {
			t.Fatal("decodeRawUpdate(channel_post) ok = true, want false (channels are unsupported)")
		}
	})
}

func TestSenderSendAlarmAndPlain(t *testing.T) {
	api := &fakeAPI{}
	sender := NewSender(api)

	if err := sender.SendAlarm(1001, 0, "🔔 alarm text", "a-1001-3-1", "Я проснулся 🙌"); err != nil {
		t.Fatalf("SendAlarm: %v", err)
	}
	msgs := api.messages()
	if len(msgs) != 1 {
		t.Fatalf("messages after SendAlarm = %d, want 1", len(msgs))
	}
	if msgs[0].chatID != 1001 || msgs[0].threadID != 0 || msgs[0].text != "🔔 alarm text" {
		t.Errorf("alarm message = %+v, want chat 1001, thread 0 and alarm text", msgs[0])
	}
	if msgs[0].kb == nil {
		t.Fatal("alarm kb = nil, want ack button")
	}
	buttons := flattenKB(msgs[0].kb)
	if len(buttons) != 1 {
		t.Fatalf("alarm keyboard buttons = %d, want 1", len(buttons))
	}
	wantBtn := Btn{Text: "Я проснулся 🙌", Data: "ack:a-1001-3-1"}
	if buttons[0] != wantBtn {
		t.Errorf("alarm button = %+v, want %+v", buttons[0], wantBtn)
	}

	if err := sender.SendPlain(1001, 0, "plain text"); err != nil {
		t.Fatalf("SendPlain: %v", err)
	}
	msgs = api.messages()
	if len(msgs) != 2 {
		t.Fatalf("messages after SendPlain = %d, want 2", len(msgs))
	}
	if msgs[1].chatID != 1001 || msgs[1].threadID != 0 || msgs[1].text != "plain text" {
		t.Errorf("plain message = %+v, want chat 1001, thread 0 and plain text", msgs[1])
	}
	if msgs[1].kb != nil {
		t.Errorf("plain kb = %+v, want nil", msgs[1].kb)
	}
}

func TestSenderEmptyLabelOmitsKeyboardAndKeepsThread(t *testing.T) {
	api := &fakeAPI{}
	sender := NewSender(api)

	if err := sender.SendAlarm(-100200, 7, "🔔 group alarm", "a--100200-3-1", ""); err != nil {
		t.Fatalf("SendAlarm(group, empty label): %v", err)
	}
	msgs := api.messages()
	if len(msgs) != 1 {
		t.Fatalf("messages after group SendAlarm = %d, want 1", len(msgs))
	}
	if msgs[0].chatID != -100200 || msgs[0].threadID != 7 {
		t.Errorf("group alarm destination = (chat=%d, thread=%d), want (-100200, 7)", msgs[0].chatID, msgs[0].threadID)
	}
	if msgs[0].kb != nil {
		t.Errorf("group alarm kb = %+v, want nil when ackLabel is empty", msgs[0].kb)
	}

	if err := sender.SendPlain(-100200, 7, "diff text"); err != nil {
		t.Fatalf("SendPlain(group, thread 7): %v", err)
	}
	msgs = api.messages()
	if len(msgs) != 2 {
		t.Fatalf("messages after SendPlain = %d, want 2", len(msgs))
	}
	if msgs[1].chatID != -100200 || msgs[1].threadID != 7 || msgs[1].kb != nil {
		t.Errorf("diff message = %+v, want chat -100200, thread 7, nil kb", msgs[1])
	}
}

func TestSenderChunksLongMessages(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&b, "строка %03d: изменение расписания, пара 3, место Прянишникова\n", i)
	}
	longLines := strings.TrimSuffix(b.String(), "\n")

	t.Run("SendPlain splits on line boundaries", func(t *testing.T) {
		api := &fakeAPI{}
		sender := NewSender(api)
		if err := sender.SendPlain(1001, 0, longLines); err != nil {
			t.Fatalf("SendPlain: %v", err)
		}
		msgs := api.messages()
		if len(msgs) < 2 {
			t.Fatalf("chunks = %d, want at least 2", len(msgs))
		}
		parts := make([]string, len(msgs))
		for i, m := range msgs {
			if m.kb != nil {
				t.Errorf("chunk %d kb = %+v, want nil", i, m.kb)
			}
			if n := utf8.RuneCountInString(m.text); n > maxMessageRunes {
				t.Errorf("chunk %d runes = %d, want <= %d", i, n, maxMessageRunes)
			}
			if m.text == "" {
				t.Errorf("chunk %d is empty", i)
			}
			parts[i] = m.text
		}
		if got := strings.Join(parts, "\n"); got != longLines {
			t.Errorf("rejoined chunks differ from original: got %d runes, want %d", utf8.RuneCountInString(got), utf8.RuneCountInString(longLines))
		}
	})

	t.Run("SendAlarm chunks and puts ack button on last chunk", func(t *testing.T) {
		api := &fakeAPI{}
		sender := NewSender(api)
		if err := sender.SendAlarm(1001, 0, longLines, "tok-long", "Ок 👌"); err != nil {
			t.Fatalf("SendAlarm: %v", err)
		}
		msgs := api.messages()
		if len(msgs) < 2 {
			t.Fatalf("chunks = %d, want at least 2", len(msgs))
		}
		parts := make([]string, len(msgs))
		for i, m := range msgs {
			if m.chatID != 1001 {
				t.Errorf("chunk %d chatID = %d, want 1001", i, m.chatID)
			}
			if n := utf8.RuneCountInString(m.text); n > maxMessageRunes {
				t.Errorf("chunk %d runes = %d, want <= %d", i, n, maxMessageRunes)
			}
			parts[i] = m.text
			if i < len(msgs)-1 {
				if m.kb != nil {
					t.Errorf("non-final chunk %d kb = %+v, want nil", i, m.kb)
				}
			} else {
				if m.kb == nil {
					t.Fatal("final chunk kb = nil, want ack button")
				}
				btn, ok := findButton(m.kb, "ack:tok-long")
				if !ok {
					t.Fatalf("final chunk kb missing ack:tok-long: %+v", flattenKB(m.kb))
				}
				if btn.Text != "Ок 👌" {
					t.Errorf("ack button text = %q, want Ок 👌", btn.Text)
				}
			}
		}
		if got := strings.Join(parts, "\n"); got != longLines {
			t.Errorf("rejoined chunks differ from original: got %d runes, want %d", utf8.RuneCountInString(got), utf8.RuneCountInString(longLines))
		}
	})

	t.Run("SendAlarm preserves trailing newline across chunks", func(t *testing.T) {
		api := &fakeAPI{}
		sender := NewSender(api)
		text := longLines + "\n"
		if err := sender.SendAlarm(1001, 0, text, "tok-trail", "Ок 👌"); err != nil {
			t.Fatalf("SendAlarm: %v", err)
		}
		msgs := api.messages()
		if len(msgs) < 2 {
			t.Fatalf("chunks = %d, want at least 2", len(msgs))
		}
		parts := make([]string, len(msgs))
		for i, m := range msgs {
			if n := utf8.RuneCountInString(m.text); n > maxMessageRunes {
				t.Errorf("chunk %d runes = %d, want <= %d", i, n, maxMessageRunes)
			}
			if m.text == "" {
				t.Errorf("chunk %d is empty", i)
			}
			parts[i] = m.text
			if i == len(msgs)-1 && m.kb == nil {
				t.Fatal("final chunk kb = nil, want ack button")
			}
		}
		if got := strings.Join(parts, "\n"); got != text {
			t.Errorf("rejoined chunks differ from original: got %d runes, want %d", utf8.RuneCountInString(got), utf8.RuneCountInString(text))
		}
		if !strings.HasSuffix(msgs[len(msgs)-1].text, "\n") {
			t.Errorf("final chunk = %q, want trailing newline preserved", msgs[len(msgs)-1].text)
		}
	})

	t.Run("hard slice without newlines preserves UTF-8", func(t *testing.T) {
		longLine := strings.Repeat("Ж", 9005)
		api := &fakeAPI{}
		sender := NewSender(api)
		if err := sender.SendPlain(1001, 0, longLine); err != nil {
			t.Fatalf("SendPlain: %v", err)
		}
		msgs := api.messages()
		if len(msgs) != 3 {
			t.Fatalf("chunks = %d, want 3 (4000+4000+1005)", len(msgs))
		}
		var joined strings.Builder
		for i, m := range msgs {
			if !utf8.ValidString(m.text) {
				t.Errorf("chunk %d is not valid UTF-8", i)
			}
			if n := utf8.RuneCountInString(m.text); n > maxMessageRunes {
				t.Errorf("chunk %d runes = %d, want <= %d", i, n, maxMessageRunes)
			}
			joined.WriteString(m.text)
		}
		if got := joined.String(); got != longLine {
			t.Errorf("hard-sliced chunks concatenate to %d runes, want %d", utf8.RuneCountInString(got), utf8.RuneCountInString(longLine))
		}
	})
}

func TestBotRunRetriesPollErrorAndHandlesUpdates(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	updates := make(chan Update, 1)
	var calls atomic.Int32
	env.api.updatesFn = func(ctx context.Context, timeout int) (<-chan Update, error) {
		n := calls.Add(1)
		if n == 1 {
			return nil, errors.New("transient poll failure")
		}
		if n == 2 {
			updates <- Update{ChatID: 1001, FromChatID: 1001, Text: "/help"}
		}
		return updates, nil
	}
	env.bot.retryDelay = time.Millisecond
	env.bot.pollTimeout = 1

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		env.bot.Run(ctx)
		close(done)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for len(env.api.messages()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for update to be handled")
		}
		time.Sleep(time.Millisecond)
	}
	msg := env.api.lastMessage(t)
	if !strings.Contains(msg.text, "/settings") {
		t.Errorf("handled update message = %q, want help text", msg.text)
	}
	if got := env.api.updateCount(); got < 2 {
		t.Errorf("Updates calls = %d, want at least 2 (retry after poll error)", got)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Bot.Run did not return after context cancel")
	}
}

// TestBotRegisterCommands checks the recorded startup list. Registration hits
// both scopes with the same 9 commands: default (language_code "") and "ru",
// so ru clients do not keep a stale list from an older build.
func TestBotRegisterCommands(t *testing.T) {
	want := []BotCommand{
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

	t.Run("success registers the same nine commands for default and ru scopes", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		if err := env.bot.registerCommands(context.Background()); err != nil {
			t.Fatalf("registerCommands() error = %v, want nil", err)
		}
		regs := env.api.commandRegistrations()
		if len(regs) != 2 {
			t.Fatalf("SetMyCommands calls = %d, want 2 (default + ru)", len(regs))
		}
		if regs[0].languageCode != "" {
			t.Errorf("first language code = %q, want empty (default scope)", regs[0].languageCode)
		}
		if regs[1].languageCode != "ru" {
			t.Errorf("second language code = %q, want ru", regs[1].languageCode)
		}
		for i, reg := range regs {
			if len(reg.commands) != len(want) {
				t.Fatalf("call %d: registered commands = %d, want %d", i, len(reg.commands), len(want))
			}
			for j := range want {
				if reg.commands[j] != want[j] {
					t.Errorf("call %d command[%d] = %+v, want %+v", i, j, reg.commands[j], want[j])
				}
			}
		}
		if got := env.api.setCommandsCalls(); got != 2 {
			t.Errorf("SetMyCommands calls = %d, want 2", got)
		}
		if got := env.api.menuButtonCalls(); got != 1 {
			t.Errorf("SetChatMenuButton calls = %d, want 1", got)
		}
		if got := env.api.callsOrder(); len(got) != 3 || got[0] != "setMyCommands" || got[1] != "setMyCommands" || got[2] != "setChatMenuButton" {
			t.Errorf("call order = %v, want [setMyCommands setMyCommands setChatMenuButton]", got)
		}
	})

	t.Run("errors warn once per call and registration continues", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.api.commandsErr = errors.New("setMyCommands failed")

		var logBuf strings.Builder
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
		defer slog.SetDefault(prev)

		if err := env.bot.registerCommands(context.Background()); err != nil {
			t.Fatalf("registerCommands() error = %v, want nil (errors are logged and skipped)", err)
		}
		if got := env.api.setCommandsCalls(); got != 2 {
			t.Errorf("SetMyCommands calls = %d, want 2 (both scopes attempted)", got)
		}
		if got := strings.Count(logBuf.String(), "msg=\"set my commands\""); got != 2 {
			t.Errorf("WARN \"set my commands\" count = %d, want 2; logs = %q", got, logBuf.String())
		}
		if got := env.api.menuButtonCalls(); got != 0 {
			t.Errorf("SetChatMenuButton calls = %d after SetMyCommands errors, want 0", got)
		}
	})

	t.Run("menu button error is logged and not returned", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.api.menuButtonErr = errors.New("setChatMenuButton failed")

		var logBuf strings.Builder
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
		defer slog.SetDefault(prev)

		if err := env.bot.registerCommands(context.Background()); err != nil {
			t.Fatalf("registerCommands() error = %v, want nil", err)
		}
		if got := env.api.menuButtonCalls(); got != 1 {
			t.Errorf("SetChatMenuButton calls = %d, want 1", got)
		}
		logs := logBuf.String()
		if !strings.Contains(logs, "set chat menu button") || !strings.Contains(logs, "level=WARN") {
			t.Errorf("logs = %q, want WARN \"set chat menu button\"", logs)
		}
	})
}

func TestBotRunLogsSetMyCommandsErrorAndKeepsPolling(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.api.commandsErr = errors.New("setMyCommands failed")
	updates := make(chan Update)
	env.api.updatesFn = func(ctx context.Context, timeout int) (<-chan Update, error) {
		return updates, nil
	}
	env.bot.retryDelay = time.Millisecond

	var logBuf strings.Builder
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	defer slog.SetDefault(prev)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		env.bot.Run(ctx)
		close(done)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for env.api.updateCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for polling to start after setMyCommands error")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Bot.Run did not return after context cancel")
	}
	if logs := logBuf.String(); !strings.Contains(logs, "set my commands") || !strings.Contains(logs, "level=WARN") {
		t.Errorf("logs = %q, want WARN \"set my commands\"", logs)
	}
}

func TestBotRunRegistersCommandsOnce(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	updates := make(chan Update)
	env.api.updatesFn = func(ctx context.Context, timeout int) (<-chan Update, error) {
		return updates, nil
	}
	env.bot.retryDelay = time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		env.bot.Run(ctx)
		close(done)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for env.api.updateCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for polling to start")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Bot.Run did not return after context cancel")
	}
	if got := env.api.setCommandsCalls(); got != 2 {
		t.Errorf("SetMyCommands calls = %d, want exactly 2 (default + ru)", got)
	}
	regs := env.api.commandRegistrations()
	if len(regs) != 2 || regs[0].languageCode != "" || regs[1].languageCode != "ru" {
		t.Errorf("registrations = %+v, want language codes [\"\" \"ru\"]", regs)
	}
	for i, reg := range regs {
		if len(reg.commands) != 9 {
			t.Errorf("call %d registered commands = %d, want 9", i, len(reg.commands))
		}
	}
	if got := env.api.menuButtonCalls(); got != 1 {
		t.Errorf("SetChatMenuButton calls = %d, want exactly 1", got)
	}
	if got := env.api.callsOrder(); len(got) != 3 || got[0] != "setMyCommands" || got[1] != "setMyCommands" || got[2] != "setChatMenuButton" {
		t.Errorf("call order = %v, want [setMyCommands setMyCommands setChatMenuButton]", got)
	}
}

func TestBotRunLogsSetChatMenuButtonErrorAndKeepsPolling(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.api.menuButtonErr = errors.New("setChatMenuButton failed")
	updates := make(chan Update)
	env.api.updatesFn = func(ctx context.Context, timeout int) (<-chan Update, error) {
		return updates, nil
	}
	env.bot.retryDelay = time.Millisecond

	var logBuf strings.Builder
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	defer slog.SetDefault(prev)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		env.bot.Run(ctx)
		close(done)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for env.api.updateCount() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for polling to start after setChatMenuButton error")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Bot.Run did not return after context cancel")
	}
	if logs := logBuf.String(); !strings.Contains(logs, "set chat menu button") || !strings.Contains(logs, "level=WARN") {
		t.Errorf("logs = %q, want WARN \"set chat menu button\"", logs)
	}
	if got := env.api.menuButtonCalls(); got != 1 {
		t.Errorf("SetChatMenuButton calls = %d, want exactly 1", got)
	}
}

// Group chats are routed like private chats; group flows are covered in
// handlers_test.go. Without an active dialog, plain group chatter is ignored
// silently instead of spamming the chat with the /help hint.
func TestHandleGroupChatUpdatesAreRouted(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	const group = int64(-100200)

	if err := env.bot.Handle(context.Background(), Update{
		ChatID: group, FromChatID: 1001, MsgID: 1, Text: "просто текст", FirstName: "Test", UserName: "test",
	}); err != nil {
		t.Fatalf("Handle(group chatter) error = %v", err)
	}
	if msgs := env.api.messages(); len(msgs) != 0 {
		t.Fatalf("messages after group chatter = %d, want 0", len(msgs))
	}

	if err := env.bot.Handle(context.Background(), Update{
		ChatID: group, FromChatID: 1001, MsgID: 2, Text: "/help", FirstName: "Test", UserName: "test",
	}); err != nil {
		t.Fatalf("Handle(group /help) error = %v", err)
	}
	msgs := env.api.messages()
	if len(msgs) != 1 {
		t.Fatalf("messages after group /help = %d, want 1", len(msgs))
	}
	if msgs[0].chatID != group || !strings.Contains(msgs[0].text, "/settings") {
		t.Errorf("group /help reply = %+v, want help text in group %d", msgs[0], group)
	}

	if err := env.bot.Handle(context.Background(), Update{
		ChatID: group, FromChatID: 1001, MsgID: 3, Text: "/start", FirstName: "Test", UserName: "test",
	}); err != nil {
		t.Fatalf("Handle(group /start) error = %v", err)
	}
	msgs = env.api.messages()
	if len(msgs) != 2 {
		t.Fatalf("messages after group /start = %d, want 2", len(msgs))
	}
	if !strings.Contains(msgs[1].text, "напишите /start внутри") {
		t.Errorf("group /start thread=0 reply = %q, want topic hint", msgs[1].text)
	}
	if _, ok, err := env.st.UserByChatID(group); err != nil || ok {
		t.Errorf("user after group /start thread=0 = (ok=%v, err=%v), want absent", ok, err)
	}
}

// SendMessage retries a failed request exactly once; the same message goes
// out again and a second failure is reported.
// Envelope test: language_code omitted → default list, applies to all client
// locales.
// Envelope test covers only the first (default) call from registerCommands:
// empty language code omits language_code so the default list applies to all
// client locales.
func TestTgAPISetMyCommandsEnvelope(t *testing.T) {
	var endpoint string
	var got tgbotapi.Params
	api := &tgAPI{request: func(ep string, params tgbotapi.Params) (*tgbotapi.APIResponse, error) {
		endpoint = ep
		got = params
		return &tgbotapi.APIResponse{Ok: true}, nil
	}}
	cmds := []BotCommand{
		{Command: "start", Description: "привязать чат к группе расписания"},
		{Command: "help", Description: "справка"},
	}
	if err := api.SetMyCommands(cmds, ""); err != nil {
		t.Fatalf("SetMyCommands(default): %v", err)
	}
	if endpoint != "setMyCommands" {
		t.Errorf("endpoint = %q, want setMyCommands", endpoint)
	}
	if _, present := got["language_code"]; present {
		t.Errorf("language_code present = %q, want omitted so the default list applies to all client locales", got["language_code"])
	}
	wantJSON, err := json.Marshal([]tgbotapi.BotCommand{
		{Command: "start", Description: "привязать чат к группе расписания"},
		{Command: "help", Description: "справка"},
	})
	if err != nil {
		t.Fatalf("marshal want commands: %v", err)
	}
	if got["commands"] != string(wantJSON) {
		t.Errorf("commands = %q, want %q", got["commands"], wantJSON)
	}
}

func TestTgAPISetMyCommandsRuLanguageCode(t *testing.T) {
	var got tgbotapi.Params
	api := &tgAPI{request: func(ep string, params tgbotapi.Params) (*tgbotapi.APIResponse, error) {
		got = params
		return &tgbotapi.APIResponse{Ok: true}, nil
	}}
	cmds := []BotCommand{{Command: "help", Description: "справка"}}
	if err := api.SetMyCommands(cmds, "ru"); err != nil {
		t.Fatalf("SetMyCommands(ru): %v", err)
	}
	if got["language_code"] != "ru" {
		t.Errorf("language_code = %q, want ru", got["language_code"])
	}
}

// SetChatMenuButton sets the bot-wide commands menu button with raw params
// (no scope: default chat-wide behavior) as a Bot API 6.3+ envelope.
func TestTgAPISetChatMenuButtonEnvelope(t *testing.T) {
	var endpoint string
	var got tgbotapi.Params
	var calls int
	api := &tgAPI{request: func(ep string, params tgbotapi.Params) (*tgbotapi.APIResponse, error) {
		calls++
		endpoint = ep
		got = params
		return &tgbotapi.APIResponse{Ok: true}, nil
	}}
	if err := api.SetChatMenuButton(); err != nil {
		t.Fatalf("SetChatMenuButton: %v", err)
	}
	if calls != 1 {
		t.Errorf("requests = %d, want 1", calls)
	}
	if endpoint != "setChatMenuButton" {
		t.Errorf("endpoint = %q, want setChatMenuButton", endpoint)
	}
	if got["menu_button"] != `{"type":"commands"}` {
		t.Errorf("menu_button = %q, want {\"type\":\"commands\"}", got["menu_button"])
	}
	if _, present := got["scope"]; present {
		t.Errorf("scope present = %q, want omitted", got["scope"])
	}
}

func TestTgAPISendMessageRetriesOnce(t *testing.T) {
	cases := []struct {
		name      string
		failures  int
		wantErr   bool
		wantTries int
	}{
		{"first attempt succeeds", 0, false, 1},
		{"transient failure is retried", 1, false, 2},
		{"both attempts fail", 2, true, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sent []tgbotapi.Params
			api := &tgAPI{request: func(endpoint string, params tgbotapi.Params) (*tgbotapi.APIResponse, error) {
				if endpoint != "sendMessage" {
					t.Fatalf("endpoint = %q, want sendMessage", endpoint)
				}
				sent = append(sent, params)
				if len(sent) <= tc.failures {
					return nil, errors.New("telegram unavailable")
				}
				return &tgbotapi.APIResponse{Ok: true}, nil
			}}

			err := api.SendMessage(1001, 0, "🔔 alarm", nil)
			if (err != nil) != tc.wantErr {
				t.Errorf("SendMessage() error = %v, wantErr %v", err, tc.wantErr)
			}
			if len(sent) != tc.wantTries {
				t.Fatalf("send attempts = %d, want %d", len(sent), tc.wantTries)
			}
			for i, params := range sent {
				if params["chat_id"] != "1001" || params["text"] != "🔔 alarm" {
					t.Errorf("attempt %d = (chat %q, text %q), want the same message every attempt", i+1, params["chat_id"], params["text"])
				}
				if _, ok := params["message_thread_id"]; ok {
					t.Errorf("attempt %d set message_thread_id = %q for thread 0, want omitted", i+1, params["message_thread_id"])
				}
			}
		})
	}
}

// SendMessage builds the wire params: message_thread_id is present only for
// forum topics (threadID > 0) and thread 0 leaves it untouched.
func TestTgAPISendMessageThreadEnvelope(t *testing.T) {
	var got tgbotapi.Params
	var endpoint string
	api := &tgAPI{request: func(ep string, params tgbotapi.Params) (*tgbotapi.APIResponse, error) {
		endpoint = ep
		got = params
		return &tgbotapi.APIResponse{Ok: true}, nil
	}}

	kb := InlineKB{{{Text: "Я проснулся 🙌", Data: "ack:tok"}}}
	if err := api.SendMessage(-100200, 7, "text", &kb); err != nil {
		t.Fatalf("SendMessage(group, thread 7): %v", err)
	}
	if endpoint != "sendMessage" {
		t.Errorf("endpoint = %q, want sendMessage", endpoint)
	}
	if got["chat_id"] != "-100200" || got["text"] != "text" {
		t.Errorf("params = (chat_id=%q, text=%q), want (-100200, text)", got["chat_id"], got["text"])
	}
	if got["message_thread_id"] != "7" {
		t.Errorf("message_thread_id = %q (present=%v), want 7", got["message_thread_id"], got["message_thread_id"] != "")
	}
	if !strings.Contains(got["reply_markup"], "ack:tok") {
		t.Errorf("reply_markup = %q, want ack button data", got["reply_markup"])
	}

	got = nil
	if err := api.SendMessage(123, 0, "private text", nil); err != nil {
		t.Fatalf("SendMessage(private, thread 0): %v", err)
	}
	if _, present := got["message_thread_id"]; present {
		t.Errorf("message_thread_id present = %q for thread 0, want omitted (zero value)", got["message_thread_id"])
	}
	if _, present := got["reply_markup"]; present {
		t.Errorf("reply_markup present = %q for nil kb, want omitted", got["reply_markup"])
	}
}
