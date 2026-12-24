package telegram

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/holopsicon/tgnotifbot/internal/store"
)

func TestSessionCommandPersonalAndGroup(t *testing.T) {
	t.Run("personal", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.seedUser(t, env.defaultUser())

		env.sendText(t, 1001, "/session")
		msg := env.api.lastMessage(t)
		if msg.chatID != 1001 || msg.threadID != 0 {
			t.Errorf("/session destination = (chat=%d, thread=%d), want (1001, 0)", msg.chatID, msg.threadID)
		}
		if msg.kb != nil {
			t.Errorf("/session kb = %+v, want nil", msg.kb)
		}
		for _, want := range []string{
			"📅 Сессия 241-337",
			"· 11 янв (пн):",
			"  12:20–13:50 «Проектная деятельность» (Зачет), СДО (LMS)",
			"   🔗 https://online.mospolytech.ru/",
			"──────────────",
		} {
			if !strings.Contains(msg.text, want) {
				t.Errorf("/session text = %q, want it to contain %q", msg.text, want)
			}
		}
	})

	t.Run("group topic", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		const group = int64(-100200)
		env.seedUser(t, env.groupUser(7))

		env.sendTextThread(t, group, 7, "/session")
		msg := env.api.lastMessage(t)
		if msg.chatID != group || msg.threadID != 7 {
			t.Errorf("group /session destination = (chat=%d, thread=%d), want (%d, 7)", msg.chatID, msg.threadID, group)
		}
		if msg.kb != nil {
			t.Errorf("group /session kb = %+v, want nil", msg.kb)
		}
		if !strings.Contains(msg.text, "📅 Сессия 241-337") {
			t.Errorf("group /session text = %q, want session header", msg.text)
		}
	})
}

func TestSessionHelpAndErrors(t *testing.T) {
	t.Run("help mentions session", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.sendText(t, 1001, "/help")
		msg := env.api.lastMessage(t)
		if !strings.Contains(msg.text, "/session") {
			t.Errorf("/help text = %q, want it to mention /session", msg.text)
		}
	})

	t.Run("without user", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.sendText(t, 1001, "/session")
		if msg := env.api.lastMessage(t); msg.text != "Сначала введи группу через /start" {
			t.Errorf("/session without user = %q, want need-group prompt", msg.text)
		}
		env.sendCallback(t, 1001, 1001, "cb-session-nouser", "session:list")
		if msg := env.api.lastMessage(t); msg.text != "Сначала введи группу через /start" {
			t.Errorf("session:list without user = %q, want need-group prompt", msg.text)
		}
		if ans := env.api.lastAnswer(t); ans.id != "cb-session-nouser" {
			t.Errorf("answer callback id = %q, want cb-session-nouser", ans.id)
		}
	})

	t.Run("cache error", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.fetcher.err = fmt.Errorf("dmami down")
		env.seedUser(t, env.defaultUser())
		env.sendText(t, 1001, "/session")
		msg := env.api.lastMessage(t)
		if msg.text != "⚠ Не удалось получить расписание, попробуй позже" {
			t.Errorf("/session cache error = %q, want schedule error", msg.text)
		}
	})
}

func longSessionPayload() []byte {
	var b strings.Builder
	b.WriteString(`{"status":"ok","grid":{`)
	start := time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)
	subject := strings.Repeat("Очень длинный предмет сессии для проверки чанкования ", 3)
	for i := 0; i < 60; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		date := start.AddDate(0, 0, i).Format("2006-01-02")
		fmt.Fprintf(&b, `%q:{"1":[{"sbj":%q,"location":"Webinar","type":"Зачет","df":%q,"dt":%q}]}`,
			date, subject, date, date)
	}
	b.WriteString(`},"group":{"title":"241-337","course":3,"dateFrom":"2027-01-11","dateTo":"2027-03-31","evening":0},"isSession":true}`)
	return []byte(b.String())
}

func TestSessionLongListingIsChunked(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.fetcher.ses = longSessionPayload()
	env.seedUser(t, env.defaultUser())

	env.sendText(t, 1001, "/session")
	msgs := env.api.messages()
	if len(msgs) < 2 {
		t.Fatalf("/session long listing messages = %d, want more than 1 chunk", len(msgs))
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
	if !strings.Contains(joined.String(), "📅 Сессия 241-337") {
		t.Errorf("joined long listing = %q, want session header", joined.String()[:min(200, joined.Len())])
	}
	if !strings.Contains(joined.String(), "· 11 янв (пн):") {
		t.Errorf("joined long listing = %q, want session date header", joined.String()[:min(200, joined.Len())])
	}
}

func longSessionSeamPayload() []byte {
	var b strings.Builder
	b.WriteString(`{"status":"ok","grid":{`)
	start := time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)
	// 4-rune subject makes the first chunk boundary fall at the day divider,
	// with the next chunk starting cleanly at the next day header.
	subject := strings.Repeat("Ж", 4)
	for i := 0; i < 60; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		date := start.AddDate(0, 0, i).Format("2006-01-02")
		fmt.Fprintf(&b, `%q:{"1":[{"sbj":%q,"location":"Webinar","type":"Зачет","df":%q,"dt":%q}]}`,
			date, subject, date, date)
	}
	b.WriteString(`},"group":{"title":"241-337","course":3,"dateFrom":"2027-01-11","dateTo":"2027-03-31","evening":0},"isSession":true}`)
	return []byte(b.String())
}

func TestSessionLongListingChunkSeamKeepsDaySeparation(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.fetcher.ses = longSessionSeamPayload()
	env.seedUser(t, env.defaultUser())

	env.sendText(t, 1001, "/session")
	msgs := env.api.messages()
	if len(msgs) < 2 {
		t.Fatalf("/session long listing messages = %d, want more than 1 chunk", len(msgs))
	}
	daySeams := 0
	for i := 1; i < len(msgs); i++ {
		prev := msgs[i-1].text
		cur := msgs[i].text
		if !strings.HasPrefix(cur, "· ") {
			if strings.HasPrefix(cur, "\n") {
				t.Errorf("chunk %d starts with leading newline: %q", i, cur[:min(30, len(cur))])
			}
			continue
		}
		daySeams++
		joined := prev + "\n" + cur
		if !strings.Contains(joined, "Webinar\n\n──────────────\n\n· ") {
			t.Errorf("chunk seam %d glues lesson to day header: prev tail %q, next head %q",
				i, prev[max(0, len(prev)-30):], cur[:min(30, len(cur))])
		}
	}
	if daySeams == 0 {
		t.Fatal("no chunk seam before a day header; fixture does not exercise chunk day separation")
	}
}

func TestSessionSettingsRowAndCallback(t *testing.T) {
	t.Run("personal", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.seedUser(t, env.defaultUser())

		env.sendText(t, 1001, "/settings")
		msg := env.api.lastMessage(t)
		btn, ok := findButton(msg.kb, "session:list")
		if !ok {
			t.Fatalf("/settings keyboard missing session:list; have %+v", flattenKB(msg.kb))
		}
		if btn.Text != "📅 Сессия" {
			t.Errorf("session button text = %q, want %q", btn.Text, "📅 Сессия")
		}

		env.sendCallback(t, 1001, 1001, "cb-session", "session:list")
		msg = env.api.lastMessage(t)
		if !strings.Contains(msg.text, "📅 Сессия 241-337") {
			t.Errorf("session:list callback text = %q, want session header", msg.text)
		}
		if msg.kb != nil {
			t.Errorf("session:list kb = %+v, want nil", msg.kb)
		}
		if ans := env.api.lastAnswer(t); ans.id != "cb-session" {
			t.Errorf("answer callback id = %q, want cb-session", ans.id)
		}
	})

	t.Run("group topic", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		const group = int64(-100200)
		env.seedUser(t, env.groupUser(7))

		env.sendCallbackThread(t, group, 1001, 7, "cb-session-grp", "session:list")
		msg := env.api.lastMessage(t)
		if msg.chatID != group || msg.threadID != 7 {
			t.Errorf("group session:list destination = (chat=%d, thread=%d), want (%d, 7)", msg.chatID, msg.threadID, group)
		}
		if !strings.Contains(msg.text, "📅 Сессия 241-337") {
			t.Errorf("group session:list text = %q, want session header", msg.text)
		}
		if ans := env.api.lastAnswer(t); ans.id != "cb-session-grp" {
			t.Errorf("answer callback id = %q, want cb-session-grp", ans.id)
		}
	})
}

// Ensure the session callback keeps the ack state untouched and answers
// promptly like other inline buttons.
func TestSessionCallbackDoesNotTouchAlarm(t *testing.T) {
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

	env.sendCallback(t, 1001, 1001, "cb-session-keep", "session:list")
	a, ok, err := env.st.AlarmByChat(1001)
	if err != nil || !ok || a.AckToken != "a-keep" {
		t.Fatalf("alarm after session:list = (ok=%v, %+v, err=%v), want kept", ok, a, err)
	}
}
