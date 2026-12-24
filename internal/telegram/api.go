package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// InlineKB is an inline keyboard represented row by row.
type InlineKB [][]Btn

// Btn is a single inline keyboard button with its callback data.
type Btn struct {
	Text string
	Data string
}

// BotCommand is one slash-command hint shown by Telegram clients.
type BotCommand struct {
	Command     string
	Description string
}

// API is the subset of the Telegram Bot API used by the bot and sender.
type API interface {
	// SendMessage sends text to chatID. threadID > 0 addresses a forum topic
	// via message_thread_id; 0 means no topic (private chats and non-topic
	// messages).
	SendMessage(chatID, threadID int64, text string, kb *InlineKB) error
	AnswerCallback(id, text string) error
	// DeleteMessage removes a bot message (used to take down confirmation
	// menus after a press). Bots can delete their own group messages
	// without admin rights.
	DeleteMessage(chatID int64, messageID int) error
	Updates(ctx context.Context, timeout int) (<-chan Update, error)
	// SetMyCommands registers slash-command hints for languageCode. An empty
	// languageCode registers the default list (language_code is omitted);
	// a non-empty value registers that locale's scope explicitly.
	SetMyCommands(cmds []BotCommand, languageCode string) error
	// SetChatMenuButton replaces the chat menu button (paperclip) with the
	// bot commands menu for the default chat-wide scope.
	SetChatMenuButton() error
}

// Update is a normalized incoming Telegram update: either a text message or a
// callback button press. ThreadID is the forum topic id from
// message_thread_id (0 when the update is not inside a topic).
type Update struct {
	ChatID       int64
	ThreadID     int64
	MsgID        int
	Text         string
	CallbackData string
	CallbackID   string
	FirstName    string
	UserName     string
	FromChatID   int64
}

const (
	apiHTTPTimeout   = 10 * time.Second
	updateRetryDelay = 3 * time.Second
)

type tgAPI struct {
	bot *tgbotapi.BotAPI
	// request issues one raw Bot API call. It is nil in production
	// (bot.MakeRequest) and replaced by tests to drive retries and wire
	// envelopes without a network.
	//
	// Raw params are used because tgbotapi v5.5.1 predates Bot API 6.3: its
	// MessageConfig and Message types have no MessageThreadID field, so
	// message_thread_id is added to the form params directly and extracted
	// from raw getUpdates JSON in decodeRawUpdate.
	request func(endpoint string, params tgbotapi.Params) (*tgbotapi.APIResponse, error)
}

var _ API = (*tgAPI)(nil)

// doRequest issues one Bot API request through the configured sender.
func (a *tgAPI) doRequest(endpoint string, params tgbotapi.Params) (*tgbotapi.APIResponse, error) {
	if a.request != nil {
		return a.request(endpoint, params)
	}
	return a.bot.MakeRequest(endpoint, params)
}

// NewAPI creates a Telegram Bot API client backed by tgbotapi v5. It verifies
// the token with getMe during construction.
func NewAPI(token string) (API, error) {
	client := &http.Client{Timeout: apiHTTPTimeout}
	bot, err := tgbotapi.NewBotAPIWithClient(token, tgbotapi.APIEndpoint, client)
	if err != nil {
		return nil, fmt.Errorf("telegram: init bot api: %w", err)
	}
	return &tgAPI{bot: bot}, nil
}

// messageParams builds the sendMessage form params for one outgoing message.
// message_thread_id is added only when threadID > 0, so thread 0 never sends
// the field (its zero value is omitted from the envelope).
func messageParams(chatID, threadID int64, text string, kb *InlineKB) (tgbotapi.Params, error) {
	params := tgbotapi.Params{}
	params.AddNonZero64("chat_id", chatID)
	if threadID > 0 {
		params.AddNonZero64("message_thread_id", threadID)
	}
	params.AddNonEmpty("text", text)
	if kb != nil {
		rows := make([][]tgbotapi.InlineKeyboardButton, 0, len(*kb))
		for _, row := range *kb {
			buttons := make([]tgbotapi.InlineKeyboardButton, 0, len(row))
			for _, b := range row {
				buttons = append(buttons, tgbotapi.NewInlineKeyboardButtonData(b.Text, b.Data))
			}
			rows = append(rows, buttons)
		}
		if err := params.AddInterface("reply_markup", tgbotapi.NewInlineKeyboardMarkup(rows...)); err != nil {
			return nil, err
		}
	}
	return params, nil
}

func (a *tgAPI) SendMessage(chatID, threadID int64, text string, kb *InlineKB) error {
	params, err := messageParams(chatID, threadID, text, kb)
	if err != nil {
		return fmt.Errorf("telegram: build message to %d: %w", chatID, err)
	}
	// Spec §9: one retry on failure, shared by every outgoing message
	// (alarms, diff notifications, command replies). Flood limits are not
	// awaited: the retry goes out immediately.
	_, err = a.doRequest("sendMessage", params)
	if err != nil {
		slog.Debug("telegram: send message failed, retrying", "chat_id", chatID, "thread_id", threadID, "err", err)
		if _, err = a.doRequest("sendMessage", params); err != nil {
			slog.Warn("telegram: send message failed after retry", "chat_id", chatID, "thread_id", threadID, "err", err)
		}
	}
	if err != nil {
		return fmt.Errorf("telegram: send message to %d: %w", chatID, err)
	}
	return nil
}

func (a *tgAPI) SetMyCommands(cmds []BotCommand, languageCode string) error {
	tgCmds := make([]tgbotapi.BotCommand, len(cmds))
	for i, c := range cmds {
		tgCmds[i] = tgbotapi.BotCommand{Command: c.Command, Description: c.Description}
	}
	params := tgbotapi.Params{}
	if err := params.AddInterface("commands", tgCmds); err != nil {
		return fmt.Errorf("telegram: build setMyCommands: %w", err)
	}
	// Empty languageCode omits language_code entirely, registering the default
	// list (applies to all client locales). A non-empty value registers that
	// locale's explicit scope.
	if languageCode != "" {
		params.AddNonEmpty("language_code", languageCode)
	}
	if _, err := a.doRequest("setMyCommands", params); err != nil {
		return fmt.Errorf("telegram: set my commands: %w", err)
	}
	return nil
}

// SetChatMenuButton sets menu_button to {"type":"commands"} with raw params
// because tgbotapi v5.5.1 predates Bot API 6.3 and has no MenuButton type. No
// scope is sent, so Telegram applies the default chat-wide setting.
func (a *tgAPI) SetChatMenuButton() error {
	params := tgbotapi.Params{}
	if err := params.AddInterface("menu_button", map[string]string{"type": "commands"}); err != nil {
		return fmt.Errorf("telegram: build setChatMenuButton: %w", err)
	}
	if _, err := a.doRequest("setChatMenuButton", params); err != nil {
		return fmt.Errorf("telegram: set chat menu button: %w", err)
	}
	return nil
}

func (a *tgAPI) AnswerCallback(id, text string) error {
	cb := tgbotapi.NewCallback(id, text)
	if _, err := a.bot.Request(cb); err != nil {
		return fmt.Errorf("telegram: answer callback %q: %w", id, err)
	}
	return nil
}

// DeleteMessage deletes a previously sent bot message (deleteMessage).
// Bots may delete their own messages in groups without admin rights.
func (a *tgAPI) DeleteMessage(chatID int64, messageID int) error {
	del := tgbotapi.NewDeleteMessage(chatID, messageID)
	if _, err := a.bot.Request(del); err != nil {
		return fmt.Errorf("telegram: delete message %d in %d: %w", messageID, chatID, err)
	}
	return nil
}

// Updates starts long polling in a goroutine and returns a channel of
// normalized updates. Transient getUpdates errors are logged and retried; the
// channel closes only when ctx is canceled.
func (a *tgAPI) Updates(ctx context.Context, timeout int) (<-chan Update, error) {
	ch := make(chan Update)
	go func() {
		defer close(ch)
		offset := 0
		for {
			if ctx.Err() != nil {
				return
			}
			params := tgbotapi.Params{}
			params.AddNonZero("offset", offset)
			params.AddNonZero("timeout", timeout)
			resp, err := a.doRequest("getUpdates", params)
			var raws []json.RawMessage
			if err == nil {
				if resp == nil {
					err = fmt.Errorf("telegram: getUpdates returned nil response")
				} else {
					err = json.Unmarshal(resp.Result, &raws)
				}
			}
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				slog.Error("telegram: getUpdates failed", "err", err)
				timer := time.NewTimer(updateRetryDelay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
				continue
			}
			for _, raw := range raws {
				u, updateID, ok := decodeRawUpdate(raw)
				offset = updateID + 1
				if !ok {
					continue
				}
				select {
				case ch <- u:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return ch, nil
}

// rawThreadFields extracts message_thread_id from raw update JSON. tgbotapi
// v5.5.1 does not decode it (Bot API 6.3+), so both forum messages and
// callback queries inside a topic are enriched from the raw payload.
type rawThreadFields struct {
	UpdateID int `json:"update_id"`
	Message  *struct {
		MessageThreadID int64 `json:"message_thread_id"`
	} `json:"message"`
	CallbackQuery *struct {
		Message *struct {
			MessageThreadID int64 `json:"message_thread_id"`
		} `json:"message"`
	} `json:"callback_query"`
}

// decodeRawUpdate decodes one raw getUpdates element into a normalized Update
// together with its update id. ThreadID is read from raw JSON because
// tgbotapi v5.5.1 lacks MessageThreadID on its types. Channel posts
// (channel_post / edited_channel_post) are intentionally not converted:
// channels are unsupported and their updates are skipped with ok=false.
func decodeRawUpdate(raw json.RawMessage) (Update, int, bool) {
	var tu tgbotapi.Update
	if err := json.Unmarshal(raw, &tu); err != nil {
		slog.Warn("telegram: decode update failed", "err", err)
		var meta rawThreadFields
		_ = json.Unmarshal(raw, &meta)
		return Update{}, meta.UpdateID, false
	}
	u, ok := convertUpdate(tu)
	if !ok {
		return Update{}, tu.UpdateID, false
	}
	var meta rawThreadFields
	if err := json.Unmarshal(raw, &meta); err == nil {
		if meta.Message != nil {
			u.ThreadID = meta.Message.MessageThreadID
		}
		if meta.CallbackQuery != nil && meta.CallbackQuery.Message != nil {
			u.ThreadID = meta.CallbackQuery.Message.MessageThreadID
		}
	}
	return u, tu.UpdateID, true
}

// convertUpdate maps a tgbotapi update onto the package Update. Unsupported
// update kinds (including channel posts, which tgbotapi exposes as
// ChannelPost rather than Message) are reported as ok=false and skipped by
// the poller.
func convertUpdate(tu tgbotapi.Update) (Update, bool) {
	if cb := tu.CallbackQuery; cb != nil {
		u := Update{
			CallbackID:   cb.ID,
			CallbackData: cb.Data,
		}
		if cb.From != nil {
			u.FromChatID = cb.From.ID
			u.FirstName = cb.From.FirstName
			u.UserName = cb.From.UserName
		}
		if cb.Message != nil {
			u.MsgID = cb.Message.MessageID
			if cb.Message.Chat != nil {
				u.ChatID = cb.Message.Chat.ID
			}
		}
		if u.ChatID == 0 {
			u.ChatID = u.FromChatID
		}
		return u, true
	}
	if msg := tu.Message; msg != nil {
		u := Update{
			MsgID: msg.MessageID,
			Text:  msg.Text,
		}
		if msg.Chat != nil {
			u.ChatID = msg.Chat.ID
		}
		if msg.From != nil {
			u.FromChatID = msg.From.ID
			u.FirstName = msg.From.FirstName
			u.UserName = msg.From.UserName
		}
		if u.ChatID == 0 {
			u.ChatID = u.FromChatID
		}
		if u.FromChatID == 0 {
			u.FromChatID = u.ChatID
		}
		return u, true
	}
	return Update{}, false
}
