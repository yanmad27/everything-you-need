// Package telebot sends and receives Telegram messages for the bot.
package telebot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"everything-you-need/m/services/config"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"

	"github.com/submodule-org/submodule.go/v2"
)

type TeleBotService struct {
	botToken string
	client   *http.Client
	apiBase  string // empty = https://api.telegram.org (overridden in tests)
}

type SendMessageRequest struct {
	ChatID           string `json:"chat_id"`
	Text             string `json:"text"`
	ParseMode        string `json:"parse_mode,omitempty"`
	ReplyToMessageID int64  `json:"reply_to_message_id,omitempty"`
}

type TelegramResponse struct {
	Ok          bool   `json:"ok"`
	Description string `json:"description,omitempty"`
}

func NewTeleBotService(config *config.Config) *TeleBotService {
	if !config.Telegram.Enabled {
		log.Printf("Telegram bot service is disabled")
		return nil
	}

	if config.Telegram.BotToken == "" || config.Telegram.ChannelID == "" {
		log.Printf("Telegram bot service is disabled: bot_token or channel_id is missing")
		return nil
	}

	log.Printf("Telegram bot service initialized")

	return &TeleBotService{
		botToken: config.Telegram.BotToken,
		client:   &http.Client{Timeout: 30 * time.Second},
	}
}

// NewTeleBotServiceWithClient builds a sender over a caller-supplied HTTP
// client (tests inject a RoundTripper to capture the exact API payload).
func NewTeleBotServiceWithClient(botToken string, client *http.Client) *TeleBotService {
	return &TeleBotService{botToken: botToken, client: client}
}

var TeleBotServiceMod = submodule.Make[*TeleBotService](NewTeleBotService, config.ConfigMod)

func (t *TeleBotService) SendToChannel(channelID, message string) error {
	return t.sendMessage(channelID, message, "", 0)
}

func (t *TeleBotService) SendToChannelWithMarkdown(channelID, message string) error {
	return t.sendMessage(channelID, message, "Markdown", 0)
}

func (t *TeleBotService) SendToChannelWithHTML(channelID, message string) error {
	return t.sendMessage(channelID, message, "HTML", 0)
}

// SendMessage satisfies the reminder.Sender interface.
func (t *TeleBotService) SendMessage(_ context.Context, chatID, text string) error {
	return t.sendMessage(chatID, text, "", 0)
}

// SendReply satisfies the reminder.Sender interface by replying to a specific message.
func (t *TeleBotService) SendReply(_ context.Context, chatID string, replyToMessageID int64, text string) error {
	return t.sendMessage(chatID, text, "", replyToMessageID)
}

func (t *TeleBotService) base() string {
	if t.apiBase == "" {
		return "https://api.telegram.org"
	}
	return t.apiBase
}

// maxPhotoResponse bounds the sendPhoto response body read.
const maxPhotoResponse = 1 << 20

// redact removes the bot token from text that may echo the request URL.
func (t *TeleBotService) redact(s string) string {
	if t.botToken == "" {
		return s
	}
	return strings.ReplaceAll(s, t.botToken, "[redacted]")
}

// SendPhoto uploads png as a multipart photo to chatID (the same chat_id the
// text sends use; no thread fields). Errors never include the bot token.
func (t *TeleBotService) SendPhoto(chatID string, png []byte, caption, parseMode string) error {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("chat_id", chatID)
	if caption != "" {
		_ = mw.WriteField("caption", caption)
	}
	if parseMode != "" {
		_ = mw.WriteField("parse_mode", parseMode)
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="photo"; filename="report.png"`)
	h.Set("Content-Type", "image/png")
	fw, err := mw.CreatePart(h)
	if err != nil {
		return fmt.Errorf("sendPhoto: build form: %w", err)
	}
	if _, err := fw.Write(png); err != nil {
		return fmt.Errorf("sendPhoto: build form: %w", err)
	}
	if err := mw.Close(); err != nil {
		return fmt.Errorf("sendPhoto: build form: %w", err)
	}
	req, err := http.NewRequest("POST", fmt.Sprintf("%s/bot%s/sendPhoto", t.base(), t.botToken), &body)
	if err != nil {
		return fmt.Errorf("sendPhoto: build request")
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := t.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("sendPhoto: request failed: %s", t.redact(err.Error()))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPhotoResponse+1))
	if err != nil {
		return fmt.Errorf("sendPhoto: read response: %s", t.redact(err.Error()))
	}
	if len(raw) > maxPhotoResponse {
		return fmt.Errorf("sendPhoto: HTTP %d: response exceeds %d bytes", resp.StatusCode, maxPhotoResponse)
	}
	var tr TelegramResponse
	if json.Unmarshal(raw, &tr) != nil {
		return fmt.Errorf("sendPhoto: HTTP %d, unparsable response", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || !tr.Ok {
		return fmt.Errorf("sendPhoto: HTTP %d: %s", resp.StatusCode, t.redact(tr.Description))
	}
	return nil
}

func (t *TeleBotService) sendMessage(chatID, text, parseMode string, replyToMessageID int64) error {
	url := fmt.Sprintf("%s/bot%s/sendMessage", t.base(), t.botToken)

	payload := SendMessageRequest{
		ChatID:           chatID,
		Text:             text,
		ParseMode:        parseMode,
		ReplyToMessageID: replyToMessageID,
	}

	jsonPayload, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal payload: %w", err)
	}

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonPayload))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	var teleResp TelegramResponse
	if err := json.Unmarshal(body, &teleResp); err != nil {
		return fmt.Errorf("failed to unmarshal response: %w", err)
	}

	if !teleResp.Ok {
		return fmt.Errorf("telegram API error: %s", teleResp.Description)
	}

	return nil
}

type reactionType struct {
	Type  string `json:"type"`
	Emoji string `json:"emoji"`
}

// SetReactionRequest is the body of Telegram's setMessageReaction.
type SetReactionRequest struct {
	ChatID    string         `json:"chat_id"`
	MessageID int64          `json:"message_id"`
	Reaction  []reactionType `json:"reaction"`
}

// reactionTimeout bounds one setMessageReaction call.
const reactionTimeout = 5 * time.Second

// allowedReactions are the bare codepoints (no VS16) Telegram accepts that the
// bot may send. The pink heart is deliberately absent.
var allowedReactions = map[string]bool{
	"❤": true, "👍": true, "🔥": true, "😁": true, "🤣": true, "😢": true, "😭": true,
	"🙏": true, "👏": true, "🤔": true, "😱": true, "🎉": true, "🤩": true, "👌": true,
	"😍": true, "💯": true, "🤗": true, "🫡": true, "👀": true, "✍": true, "🤝": true, "🤯": true,
}

// AllowedReaction reports whether emoji may be sent as a reaction.
func AllowedReaction(emoji string) bool { return allowedReactions[emoji] }

// SetReaction sets a single emoji reaction on a message. Errors are generic on
// purpose: the request URL contains the bot token and must never leak.
func (t *TeleBotService) SetReaction(ctx context.Context, chatID string, messageID int64, emoji string) error {
	if !allowedReactions[emoji] {
		return fmt.Errorf("telegram reaction: unsupported emoji")
	}
	base := t.apiBase
	if base == "" {
		base = "https://api.telegram.org"
	}
	body, err := json.Marshal(SetReactionRequest{
		ChatID:    chatID,
		MessageID: messageID,
		Reaction:  []reactionType{{Type: "emoji", Emoji: emoji}},
	})
	if err != nil {
		return fmt.Errorf("telegram reaction: bad payload")
	}
	ctx, cancel := context.WithTimeout(ctx, reactionTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+t.botToken+"/setMessageReaction", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("telegram reaction: bad request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram reaction: request failed")
	}
	defer resp.Body.Close()
	var tr TelegramResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&tr); err != nil || !tr.Ok {
		return fmt.Errorf("telegram reaction: rejected (status %d)", resp.StatusCode)
	}
	return nil
}

// React satisfies chat.Reactor.
func (t *TeleBotService) React(ctx context.Context, chatID string, msgID int64, emoji string) error {
	return t.SetReaction(ctx, chatID, msgID, emoji)
}
