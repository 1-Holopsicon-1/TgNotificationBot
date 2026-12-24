package telegram

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestWeekCommandPersonalAndGroup(t *testing.T) {
	t.Run("personal", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.seedUser(t, env.defaultUser())

		env.sendText(t, 1001, "/week")
		msg := env.api.lastMessage(t)
		if msg.chatID != 1001 || msg.threadID != 0 {
			t.Errorf("/week destination = (chat=%d, thread=%d), want (1001, 0)", msg.chatID, msg.threadID)
		}
		if msg.kb != nil {
			t.Errorf("/week kb = %+v, want nil", msg.kb)
		}
		for _, want := range []string{
			"📅 Расписание 241-337\n\nПонедельник, 11 января 2027",
			"Проектная деятельность",
			"\n\nВторник, 12 января 2027",
			"Цифровые методы обработки информации",
			"\n\nСуббота, 16 января 2027",
			"BackEnd-разработка",
		} {
			if !strings.Contains(msg.text, want) {
				t.Errorf("/week text = %q, want it to contain %q", msg.text, want)
			}
		}
		if got := strings.Count(msg.text, "📅 Расписание 241-337"); got != 1 {
			t.Errorf("/week title count = %d, want 1", got)
		}
		if !strings.HasPrefix(msg.text, "📅 Расписание 241-337\n\nПонедельник, 11 января 2027") {
			t.Errorf("/week text = %q, want single title then blank line then monday", msg.text)
		}
		for _, absent := range []string{"17 января 2027", "18 января 2027", "Пар нет", "📅 Расписание 241-337\n1"} {
			if strings.Contains(msg.text, absent) {
				t.Errorf("/week text = %q, want it not to contain %q", msg.text, absent)
			}
		}
		dayDivider := "\n\n──────────────\n\n"
		if want := dayDivider + "Вторник, 12 января 2027"; !strings.Contains(msg.text, want) {
			t.Errorf("/week text = %q, want day sections joined by divider", msg.text)
		}
		// 6 lesson-bearing days (Mon..Sat) => 5 dividers, all before day headers.
		if got, want := strings.Count(msg.text, dayDivider), 5; got != want {
			t.Errorf("/week dividers = %d, want %d", got, want)
		}
		if got := strings.Count(msg.text, "──────────────"); got != 5 {
			t.Errorf("/week divider glyph count = %d, want 5", got)
		}
		for i, part := range strings.Split(msg.text, dayDivider)[1:] {
			if strings.Contains(part, "📅 Расписание") {
				t.Errorf("/week divider %d section contains title: %q", i+1, part[:min(40, len(part))])
			}
			if !strings.HasPrefix(part, "Понедельник, ") && !strings.HasPrefix(part, "Вторник, ") && !strings.HasPrefix(part, "Среда, ") && !strings.HasPrefix(part, "Четверг, ") && !strings.HasPrefix(part, "Пятница, ") && !strings.HasPrefix(part, "Суббота, ") && !strings.HasPrefix(part, "Воскресенье, ") {
				t.Errorf("/week divider %d is not before a day header: %q", i+1, part[:min(40, len(part))])
			}
		}
		// Inside a day lessons are separated by blank lines, not dividers.
		if !strings.Contains(msg.text, "📍 Webinar\n\n14:30–16:00 · 4 пара") {
			t.Errorf("/week text = %q, want blank line between lessons inside a day", msg.text)
		}
	})

	t.Run("group topic", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		const group = int64(-100200)
		env.seedUser(t, env.groupUser(7))

		env.sendTextThread(t, group, 7, "/week")
		msg := env.api.lastMessage(t)
		if msg.chatID != group || msg.threadID != 7 {
			t.Errorf("group /week destination = (chat=%d, thread=%d), want (%d, 7)", msg.chatID, msg.threadID, group)
		}
		if msg.kb != nil {
			t.Errorf("group /week kb = %+v, want nil", msg.kb)
		}
		if !strings.Contains(msg.text, "📅 Расписание 241-337\n\nПонедельник, 11 января 2027") {
			t.Errorf("group /week text = %q, want monday header", msg.text)
		}
		if got := strings.Count(msg.text, "📅 Расписание 241-337"); got != 1 {
			t.Errorf("group /week title count = %d, want 1", got)
		}
	})
}

func TestWeekHelpAndErrors(t *testing.T) {
	t.Run("help mentions week wording", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.sendText(t, 1001, "/help")
		msg := env.api.lastMessage(t)
		for _, want := range []string{
			"/week — расписание на неделю",
			"/today — пары сегодня",
			"/tomorrow — пары завтра",
		} {
			if !strings.Contains(msg.text, want) {
				t.Errorf("/help text = %q, want it to contain %q", msg.text, want)
			}
		}
	})

	t.Run("without user", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.sendText(t, 1001, "/week")
		if msg := env.api.lastMessage(t); msg.text != "Сначала введи группу через /start" {
			t.Errorf("/week without user = %q, want need-group prompt", msg.text)
		}

		const group = int64(-100200)
		env.sendTextThread(t, group, 7, "/week")
		if msg := env.api.lastMessage(t); msg.chatID != group || msg.threadID != 7 || msg.text != "Сначала введи группу через /start" {
			t.Errorf("unbound group /week = (chat=%d, thread=%d, text=%q), want need-group prompt in thread 7", msg.chatID, msg.threadID, msg.text)
		}
	})

	t.Run("cache error", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.fetcher.err = errors.New("dmami down")
		env.seedUser(t, env.defaultUser())
		env.sendText(t, 1001, "/week")
		msg := env.api.lastMessage(t)
		if msg.text != "⚠ Не удалось получить расписание, попробуй позже" {
			t.Errorf("/week cache error = %q, want schedule error", msg.text)
		}
	})

	t.Run("invalid schedule", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		u := env.defaultUser()
		u.GroupCode = "000-000"
		env.seedUser(t, u)
		env.sendText(t, 1001, "/week")
		msg := env.api.lastMessage(t)
		if msg.text != "⚠ Не удалось получить расписание, попробуй позже" {
			t.Errorf("/week invalid schedule = %q, want schedule error", msg.text)
		}
	})

	t.Run("empty week", func(t *testing.T) {
		env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
		env.fetcher.sem = []byte(`{"status":"ok","grid":{},"group":{"title":"241-337"}}`)
		env.fetcher.ses = []byte(`{"status":"ok","grid":{},"group":{"title":"241-337"},"isSession":false}`)
		env.seedUser(t, env.defaultUser())

		env.sendText(t, 1001, "/week")
		msg := env.api.lastMessage(t)
		if msg.text != "На этой неделе пар нет 🌴" {
			t.Errorf("/week empty week = %q, want %q", msg.text, "На этой неделе пар нет 🌴")
		}
		if msg.kb != nil {
			t.Errorf("/week empty week kb = %+v, want nil", msg.kb)
		}
	})
}

func longWeekPayload() []byte {
	var b strings.Builder
	b.WriteString(`{"status":"ok","grid":{`)
	start := time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)
	subject := strings.Repeat("Очень длинный предмет недели для проверки чанкования ", 10)
	for i := 0; i < 7; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		date := start.AddDate(0, 0, i).Format("2006-01-02")
		fmt.Fprintf(&b, `%q:{"1":[{"sbj":%q,"location":"Webinar","type":"Зачет","df":%q,"dt":%q}]}`,
			date, subject, date, date)
	}
	b.WriteString(`},"group":{"title":"241-337","course":3,"dateFrom":"2027-01-11","dateTo":"2027-01-23","evening":0},"isSession":true}`)
	return []byte(b.String())
}

func TestWeekLongListingIsChunked(t *testing.T) {
	env := newHandlerEnv(t, testTime(2027, 1, 11, 10, 0))
	env.fetcher.ses = longWeekPayload()
	env.seedUser(t, env.defaultUser())

	env.sendText(t, 1001, "/week")
	msgs := env.api.messages()
	if len(msgs) < 2 {
		t.Fatalf("/week long listing messages = %d, want more than 1 chunk", len(msgs))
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
	if got := strings.Count(joined.String(), "📅 Расписание 241-337"); got != 1 {
		t.Errorf("joined long week title count = %d, want 1", got)
	}
	if got := strings.Count(msgs[0].text, "📅 Расписание 241-337"); got != 1 {
		t.Errorf("first chunk title count = %d, want 1", got)
	}
	if !strings.HasPrefix(msgs[0].text, "📅 Расписание 241-337\n\nПонедельник, 11 января 2027") {
		t.Errorf("first chunk = %q, want title then monday header", msgs[0].text[:min(200, len(msgs[0].text))])
	}
	if !strings.Contains(joined.String(), "📅 Расписание 241-337\n\nПонедельник, 11 января 2027") {
		t.Errorf("joined long week listing = %q, want monday header", joined.String()[:min(200, joined.Len())])
	}
	if !strings.Contains(joined.String(), "\n\nВоскресенье, 17 января 2027") {
		t.Errorf("joined long week listing = %q, want sunday header", joined.String()[:min(200, joined.Len())])
	}
}
