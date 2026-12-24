package telegram

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDiffCommandShowsSavedReport(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.seedUser(t, env.defaultUser())
	report := "📋 Изменения в расписании\nГруппа 241-337\n\n📝 Изменены занятия\n\n📅 11 янв · Пара 3\nПроектная деятельность"
	at := testTime(2027, 1, 11, 10, 30)
	if err := env.st.SaveLastDiff("241-337", report, at); err != nil {
		t.Fatalf("SaveLastDiff: %v", err)
	}

	env.sendText(t, 1001, "/diff")
	msg := env.api.lastMessage(t)
	if msg.chatID != 1001 || msg.threadID != 0 {
		t.Errorf("/diff destination = (chat=%d, thread=%d), want (1001, 0)", msg.chatID, msg.threadID)
	}
	if msg.kb != nil {
		t.Errorf("/diff kb = %+v, want nil", msg.kb)
	}
	want := "🕓 Обновлено 10:30 МСК 11.01\n\n" + report
	if msg.text != want {
		t.Errorf("/diff text = %q, want %q", msg.text, want)
	}
}

func TestDiffCommandNoChanges(t *testing.T) {
	t.Run("no saved row", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.seedUser(t, env.defaultUser())

		env.sendText(t, 1001, "/diff")
		msg := env.api.lastMessage(t)
		if want := "Изменений с последнего опроса не зафиксировано 🤷"; msg.text != want {
			t.Errorf("/diff without saved report = %q, want %q", msg.text, want)
		}
	})

	t.Run("saved empty text", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.seedUser(t, env.defaultUser())
		if err := env.st.SaveLastDiff("241-337", "", testTime(2027, 1, 11, 10, 0)); err != nil {
			t.Fatalf("SaveLastDiff: %v", err)
		}

		env.sendText(t, 1001, "/diff")
		msg := env.api.lastMessage(t)
		if want := "Изменений с последнего опроса не зафиксировано 🤷"; msg.text != want {
			t.Errorf("/diff with cleared report = %q, want %q", msg.text, want)
		}
	})
}

func TestDiffCommandRequiresUser(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))

	env.sendText(t, 1001, "/diff")
	msg := env.api.lastMessage(t)
	if msg.text != "Сначала введи группу через /start" {
		t.Errorf("/diff without user = %q, want need-group prompt", msg.text)
	}
}

func TestDiffCommandGroupUsesOriginThread(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	const group = int64(-100200)
	const bound = int64(7)
	const origin = int64(3)
	env.seedUser(t, env.groupUser(bound))
	at := testTime(2027, 1, 11, 9, 5)
	if err := env.st.SaveLastDiff("241-337", "📋 Изменения в расписании\nГруппа 241-337", at); err != nil {
		t.Fatalf("SaveLastDiff: %v", err)
	}

	env.sendTextThread(t, group, origin, "/diff")
	msg := env.api.lastMessage(t)
	if msg.chatID != group || msg.threadID != origin {
		t.Errorf("/diff destination = (chat=%d, thread=%d), want (%d, %d)", msg.chatID, msg.threadID, group, origin)
	}
	want := "🕓 Обновлено 09:05 МСК 11.01\n\n📋 Изменения в расписании\nГруппа 241-337"
	if msg.text != want {
		t.Errorf("/diff group text = %q, want %q", msg.text, want)
	}
}

func TestDiffCommandLongReportIsChunked(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.seedUser(t, env.defaultUser())
	at := testTime(2027, 1, 11, 10, 30)
	line := "📅 11 янв · Пара 3 · Очень длинный предмет\n"
	report := "📋 Изменения в расписании\nГруппа 241-337\n\n" + strings.Repeat(line, 200)
	if err := env.st.SaveLastDiff("241-337", report, at); err != nil {
		t.Fatalf("SaveLastDiff: %v", err)
	}

	env.sendText(t, 1001, "/diff")
	msgs := env.api.messages()
	if len(msgs) < 2 {
		t.Fatalf("/diff long report messages = %d, want more than 1 chunk", len(msgs))
	}
	var joined strings.Builder
	for i, msg := range msgs {
		if msg.chatID != 1001 || msg.threadID != 0 {
			t.Errorf("chunk %d destination = (chat=%d, thread=%d), want (1001, 0)", i, msg.chatID, msg.threadID)
		}
		if msg.kb != nil {
			t.Errorf("chunk %d kb = %+v, want nil", i, msg.kb)
		}
		if n := utf8.RuneCountInString(msg.text); n > maxMessageRunes {
			t.Errorf("chunk %d runes = %d, want <= %d", i, n, maxMessageRunes)
		}
		joined.WriteString(msg.text)
		joined.WriteByte('\n')
	}
	if !strings.Contains(joined.String(), "🕓 Обновлено 10:30 МСК 11.01") {
		t.Errorf("joined chunks missing header")
	}
	if !strings.Contains(joined.String(), "📋 Изменения в расписании") {
		t.Errorf("joined chunks missing report")
	}
}

func TestDiffHelpAndHints(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.sendText(t, 1001, "/help")
	msg := env.api.lastMessage(t)
	if !strings.Contains(msg.text, "/diff") {
		t.Errorf("/help text = %q, want it to mention /diff", msg.text)
	}
	if !strings.Contains(msg.text, "/diff — последние изменения расписания") {
		t.Errorf("/help text = %q, want /diff description", msg.text)
	}

	if err := env.bot.registerCommands(context.Background()); err != nil {
		t.Fatalf("registerCommands: %v", err)
	}
	regs := env.api.commandRegistrations()
	if len(regs) != 2 {
		t.Fatalf("SetMyCommands calls = %d, want 2", len(regs))
	}
	for i, reg := range regs {
		if len(reg.commands) != 9 {
			t.Fatalf("scope %d commands = %d, want 9", i, len(reg.commands))
		}
		found := false
		for _, c := range reg.commands {
			if c.Command == "diff" && c.Description == "последние изменения расписания" {
				found = true
			}
		}
		if !found {
			t.Errorf("scope %d missing diff hint: %+v", i, reg.commands)
		}
	}
}
