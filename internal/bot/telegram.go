package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"raah-daro/internal/logs"
)

const telegramMaxMessageLen = 4000

// User mirrors a minimal Telegram User object returned by getMe.
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username,omitempty"`
}

// Chat mirrors a minimal Telegram Chat object inside Message updates.
type Chat struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	Username string `json:"username,omitempty"`
	Title    string `json:"title,omitempty"`
}

// Message mirrors an incoming Telegram text message.
type Message struct {
	MessageID int64  `json:"message_id"`
	Date      int64  `json:"date"`
	Chat      Chat   `json:"chat"`
	From      *User  `json:"from,omitempty"`
	Text      string `json:"text,omitempty"`
}

// Update represents one update item returned by Telegram getUpdates.
type Update struct {
	Callback *callback `json:"callback_query,omitempty"`
	UpdateID int64     `json:"update_id"`
	Message  *Message  `json:"message,omitempty"`
}

// TelegramClient abstracts the basic Bot API calls. The HTTP client also supports optional private actions.
type TelegramClient interface {
	GetMe(ctx context.Context) (*User, error)
	GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]Update, error)
	SendMessage(ctx context.Context, chatID int64, text string) error
}

// HTTPTelegramClient implements TelegramClient cleanly over stdlib net/http with strict secret sanitization.
type HTTPTelegramClient struct {
	baseURL    string
	token      string
	httpClient *http.Client
	pollClient *http.Client
}

// NewHTTPTelegramClient constructs a Telegram Bot API client with isolated HTTP transports and bounded timeouts.
func NewHTTPTelegramClient(baseURL, token string, reqTimeout, longPollTimeout time.Duration) (*HTTPTelegramClient, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultAPIBaseURL
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("telegram bot token cannot be empty")
	}
	if reqTimeout <= 0 {
		reqTimeout = 10 * time.Second
	}
	if longPollTimeout <= 0 {
		longPollTimeout = 20 * time.Second
	}

	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: longPollTimeout + reqTimeout,
		IdleConnTimeout:       60 * time.Second,
		MaxIdleConns:          4,
	}

	return &HTTPTelegramClient{
		baseURL: baseURL,
		token:   token,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   reqTimeout,
		},
		pollClient: &http.Client{
			Transport: transport,
			Timeout:   longPollTimeout + reqTimeout + 2*time.Second,
		},
	}, nil
}

type tgEnvelope struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result,omitempty"`
	ErrorCode   int             `json:"error_code,omitempty"`
	Description string          `json:"description,omitempty"`
}

func (c *HTTPTelegramClient) sanitizeErr(err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ReplaceAll(err.Error(), c.token, "[REDACTED:BOT_TOKEN]")
	msg = logs.Redact(msg)
	return errors.New(msg)
}

func (c *HTTPTelegramClient) doCall(ctx context.Context, client *http.Client, method string, payload any, out any) error {
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}

	endpoint := fmt.Sprintf("%s/bot%s/%s", c.baseURL, c.token, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bodyReader)
	if err != nil {
		return c.sanitizeErr(err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return c.sanitizeErr(err)
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return c.sanitizeErr(err)
	}

	var env tgEnvelope
	if len(rawResp) > 0 {
		if jerr := json.Unmarshal(rawResp, &env); jerr == nil {
			if !env.OK {
				desc := env.Description
				if desc == "" {
					desc = fmt.Sprintf("HTTP %d", resp.StatusCode)
				}
				return c.sanitizeErr(fmt.Errorf("telegram %s failed (code=%d): %s", method, env.ErrorCode, desc))
			}
			if out != nil && len(env.Result) > 0 {
				if uerr := json.Unmarshal(env.Result, out); uerr != nil {
					return fmt.Errorf("failed to decode telegram %s result: %w", method, uerr)
				}
			}
			return nil
		}
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("telegram %s returned HTTP %d", method, resp.StatusCode)
	}
	return fmt.Errorf("telegram %s returned invalid JSON response", method)
}

// GetMe verifies bot credentials cleanly.
func (c *HTTPTelegramClient) GetMe(ctx context.Context) (*User, error) {
	var u User
	if err := c.doCall(ctx, c.httpClient, "getMe", struct{}{}, &u); err != nil {
		return nil, err
	}
	return &u, nil
}

// GetUpdates polls incoming Telegram updates cleanly using bounded long-polling.
func (c *HTTPTelegramClient) GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]Update, error) {
	if timeoutSec < 0 {
		timeoutSec = 0
	}
	reqBody := map[string]any{
		"offset":          offset,
		"timeout":         timeoutSec,
		"allowed_updates": []string{"message", "callback_query"},
	}
	var updates []Update
	if err := c.doCall(ctx, c.pollClient, "getUpdates", reqBody, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

// SendMessage sends a plain-text alert/status reply, truncating cleanly if longer than Telegram's limit.
func (c *HTTPTelegramClient) SendMessage(ctx context.Context, chatID int64, text string) error {
	return c.buttons(ctx, chatID, text, nil)
}
func (c *HTTPTelegramClient) buttons(ctx context.Context, chatID int64, text string, rows [][]button) error {
	text = strings.TrimSpace(logs.Redact(text))
	if text == "" {
		return nil
	}
	runes := []rune(text)
	if len(runes) > telegramMaxMessageLen {
		text = string(runes[:telegramMaxMessageLen-24]) + "\n... [truncated]"
	}
	reqBody := map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"disable_web_page_preview": true,
	}
	if len(rows) > 0 {
		reqBody["reply_markup"] = map[string]any{"inline_keyboard": rows}
	}
	return c.doCall(ctx, c.httpClient, "sendMessage", reqBody, nil)
}
