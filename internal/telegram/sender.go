package telegram

import (
	"github.com/holopsicon/tgnotifbot/internal/alarm"
	"github.com/holopsicon/tgnotifbot/internal/diff"
)

// maxMessageRunes is the hard chunk size for outgoing Telegram messages. The
// Telegram limit is 4096 characters; keeping a margin avoids API rejections.
const maxMessageRunes = 4000

// Sender implements alarm.Sender and diff.Notifier on top of the Telegram API.
type Sender struct {
	a API
}

var (
	_ alarm.Sender  = (*Sender)(nil)
	_ diff.Notifier = (*Sender)(nil)
)

// NewSender returns a Sender that delivers messages through a.
func NewSender(a API) *Sender {
	return &Sender{a: a}
}

// SendAlarm sends an alarm message into chatID/threadID. A non-empty ackLabel
// attaches a single inline acknowledgement button carrying ack:{token} to the
// last chunk; an empty ackLabel (group chats, spec §12) sends plain text with
// no keyboard at all. Long texts are split into multiple messages.
func (s *Sender) SendAlarm(chatID, threadID int64, text, ackToken, ackLabel string) error {
	var kb *InlineKB
	if ackLabel != "" {
		kb = &InlineKB{{{Text: ackLabel, Data: "ack:" + ackToken}}}
	}
	parts := splitMessage(text)
	for i, part := range parts {
		var partKB *InlineKB
		if kb != nil && i == len(parts)-1 {
			partKB = kb
		}
		if err := s.a.SendMessage(chatID, threadID, part, partKB); err != nil {
			return err
		}
	}
	return nil
}

// SendPlain sends a plain text message without a keyboard into
// chatID/threadID, chunking long texts into multiple messages.
func (s *Sender) SendPlain(chatID, threadID int64, text string) error {
	for _, part := range splitMessage(text) {
		if err := s.a.SendMessage(chatID, threadID, part, nil); err != nil {
			return err
		}
	}
	return nil
}

// splitMessage splits text into chunks of at most maxMessageRunes runes,
// preferring line boundaries. A newline used as the split point belongs to
// neither chunk.
func splitMessage(text string) []string {
	runes := []rune(text)
	if len(runes) <= maxMessageRunes {
		return []string{text}
	}

	var parts []string
	for len(runes) > maxMessageRunes {
		cut := maxMessageRunes
		for i := maxMessageRunes - 1; i > 0; i-- {
			if runes[i] == '\n' {
				cut = i
				break
			}
		}
		parts = append(parts, string(runes[:cut]))
		runes = runes[cut:]
		if len(runes) > 0 && runes[0] == '\n' {
			runes = runes[1:]
		}
	}
	if len(runes) > 0 {
		parts = append(parts, string(runes))
	}
	return parts
}
