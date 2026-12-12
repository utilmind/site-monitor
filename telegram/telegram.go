// Package telegram sends UTF-8 messages through the Telegram Bot API.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Client struct {
	Bot       string `json:"bot" toml:"bot"`
	MaxLength int    `json:"max_length" toml:"max_length"`
	MaxParts  int    `json:"max_parts" toml:"max_parts"`
}

var token = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)
var httpClient = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (c Client) Validate() error {
	if !token.MatchString(c.Bot) || strings.HasSuffix(c.Bot, ":secret_key") {
		return errors.New("configure a valid Telegram bot token")
	}
	if c.MaxLength < 1 || c.MaxLength > 4096 || c.MaxParts < 1 {
		return errors.New("invalid Telegram message limits")
	}
	return nil
}

// split prefers whitespace and hard-wraps long words without cutting UTF-8.
func split(text string, limit, parts int) []string {
	var out []string
	for len(text) > 0 && len(out) < parts {
		end, lastSpace, n := 0, 0, 0
		for _, r := range text {
			if n == limit {
				break
			}
			end += utf8.RuneLen(r)
			n++
			if unicode.IsSpace(r) {
				lastSpace = end
			}
		}
		if end < len(text) && lastSpace > 0 {
			end = lastSpace
		}
		out = append(out, text[:end])
		text = text[end:]
	}
	return out
}

// Send sends plain text to one or more numeric chat IDs.
func (c Client) Send(ctx context.Context, text string, chats ...int64) error {
	return c.send(ctx, text, false, chats)
}

// SendHTML splits formatted text while preserving nested tags in each part.
func (c Client) SendHTML(ctx context.Context, text string, chats ...int64) error {
	return c.send(ctx, text, true, chats)
}

func (c Client) send(ctx context.Context, text string, html bool, chats []int64) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if !utf8.ValidString(text) || strings.TrimSpace(text) == "" || len(chats) == 0 {
		return errors.New("nonempty UTF-8 text and recipients required")
	}

	chunks := split(text, c.MaxLength, c.MaxParts)
	if html {
		var err error
		chunks, err = htmlChunks(text, c.MaxLength, c.MaxParts)
		if err != nil {
			return err
		}
	}
	var result error
	for _, part := range chunks {
		for _, id := range chats {
			if err := c.post(ctx, part, id, html); err != nil {
				result = errors.Join(result, fmt.Errorf("chat %d: %w", id, err))
			}
		}
	}
	return result
}

func (c Client) post(ctx context.Context, text string, id int64, html bool) error {
	if id == 0 {
		return errors.New("zero chat ID")
	}
	payload := map[string]any{"chat_id": id, "text": text}
	if html {
		payload["parse_mode"] = "HTML"
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.telegram.org/bot"+c.Bot+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid Telegram request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return errors.New("Telegram connection failed")
	}

	defer resp.Body.Close()
	var status struct {
		OK        bool
		ErrorCode int `json:"error_code"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		return fmt.Errorf("invalid Telegram response (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != 200 || !status.OK {
		return fmt.Errorf("Telegram rejected message (HTTP %d, API %d)", resp.StatusCode, status.ErrorCode)
	}
	return nil
}
