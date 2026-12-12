package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/utilmind/site-monitor/telegram"
)

type site struct {
	URL    string `json:"url" toml:"url"`
	Status int    `json:"status" toml:"status"`
	Text   string `json:"text" toml:"text"`
}
type config struct {
	Sites    map[string]site `json:"sites" toml:"sites"`
	Telegram struct {
		telegram.Client
		Recipients []int64 `json:"recipients" toml:"recipients"`
		Threshold  int     `json:"failure_threshold" toml:"failure_threshold"`
	} `json:"telegram" toml:"telegram"`
}

func (c config) validate() error {
	if len(c.Sites) == 0 {
		return errors.New("sites must not be empty")
	}
	for name, s := range c.Sites {
		u, err := url.Parse(s.URL)
		if name == "" || err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || s.Status < 100 || s.Status > 599 || s.Text == "" {
			return fmt.Errorf("invalid configuration for site %q", name)
		}
	}
	if err := c.Telegram.Validate(); err != nil {
		return err
	}
	if c.Telegram.Threshold < 1 || len(c.Telegram.Recipients) == 0 {
		return errors.New("positive failure_threshold and recipients required")
	}
	seen := map[int64]bool{}
	for _, id := range c.Telegram.Recipients {
		if id == 0 || seen[id] {
			return errors.New("zero or duplicate recipient")
		}
		seen[id] = true
	}
	return nil
}

type health struct {
	Failures int  `json:"failures"`
	Down     bool `json:"down"`
}
type event struct {
	Text string `json:"text"`
	Chat int64  `json:"chat"`
}
type state struct {
	Sites   map[string]health `json:"sites"`
	Pending []event           `json:"pending,omitempty"`
}

func (st *state) observe(name string, s site, reason string, c config) {
	h := st.Sites[name]
	wasDown := h.Down
	if reason == "" {
		h = health{}
	} else {
		if h.Failures < c.Telegram.Threshold {
			h.Failures++
		}
		h.Down = h.Down || h.Failures >= c.Telegram.Threshold
	}
	st.Sites[name] = h
	if wasDown == h.Down {
		return
	}
	msg := "UP " + name
	if h.Down {
		msg = "DOWN " + name + " — " + reason
	}
	msg += "\n" + s.URL + "\n" + time.Now().UTC().Format(time.RFC3339)
	for _, id := range c.Telegram.Recipients {
		st.Pending = append(st.Pending, event{msg, id})
	}
}

func save(path string, st state) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, append(b, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

var web = &http.Client{Timeout: 15 * time.Second}

func probe(s site) string {
	req, err := http.NewRequest("GET", s.URL, nil)
	if err != nil {
		return "invalid URL"
	}
	req.Header.Set("Cache-Control", "no-cache")
	res, err := web.Do(req)
	if err != nil {
		return fmt.Sprintf("HTTP request failed: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != s.Status {
		return fmt.Sprintf("HTTP %d, expected %d", res.StatusCode, s.Status)
	}
	marker := []byte(s.Text)
	buf := make([]byte, 32768+len(marker)-1)
	keep := 0
	for {
		n, err := res.Body.Read(buf[keep:])
		data := buf[:keep+n]
		if bytes.Contains(data, marker) {
			return ""
		}
		if err == io.EOF {
			return "required text missing"
		}
		if err != nil {
			return fmt.Sprintf("read response: %v", err)
		}
		keep = min(len(marker)-1, len(data))
		copy(buf, data[len(data)-keep:])
	}
}

func deliver(st *state, path string, c config, logger *log.Logger) error {
	// Keep per-chat ordering. A failing chat must not block other recipients.
	blocked := map[int64]bool{}
	var result error
	for i := 0; i < len(st.Pending); {
		e := st.Pending[i]
		if blocked[e.Chat] {
			i++
			continue
		}
		if slices.Contains(c.Telegram.Recipients, e.Chat) {
			if err := c.Telegram.Send(context.Background(), e.Text, e.Chat); err != nil {
				logger.Printf("Telegram: %v", err)
				result = errors.Join(result, err)
				blocked[e.Chat] = true
				i++
				continue
			}
		}
		st.Pending = slices.Delete(st.Pending, i, i+1)
		if err := save(path, *st); err != nil {
			return err
		}
	}
	return result
}

func loadConfig(path string) (config, error) {
	var c config
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".toml":
		err = toml.Unmarshal(data, &c)
	case ".json":
		err = json.Unmarshal(data, &c)
	default:
		return c, fmt.Errorf("unsupported config extension %q (use .toml or .json)", filepath.Ext(path))
	}
	if err != nil {
		return c, fmt.Errorf("parse %s: %w", path, err)
	}
	return c, c.validate()
}

func run(path string) error {
	c, err := loadConfig(path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	guard, err := lock(filepath.Join(dir, "monitor.lock"))
	if err != nil {
		return fmt.Errorf("cannot acquire monitor lock: %w", err)
	}
	defer guard.Close()
	file, err := os.OpenFile(filepath.Join(dir, "monitor.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	logger := log.New(file, "", log.Ldate|log.Ltime|log.LUTC)
	statePath := filepath.Join(dir, "state.json")
	st := state{Sites: map[string]health{}}
	b, err := os.ReadFile(statePath)
	if err == nil {
		if err = json.Unmarshal(b, &st); err != nil {
			return fmt.Errorf("invalid state.json: %w", err)
		}
		if st.Sites == nil {
			return errors.New("invalid state.json: missing sites")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for name := range st.Sites {
		if _, ok := c.Sites[name]; !ok {
			delete(st.Sites, name)
		}
	}
	names := make([]string, 0, len(c.Sites))
	for name := range c.Sites {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		s := c.Sites[name]
		reason := probe(s)
		if reason == "" {
			logger.Printf("OK %q HTTP %d", name, s.Status)
		} else {
			logger.Printf("FAIL %q %s", name, strings.ReplaceAll(reason, "\n", " "))
		}
		st.observe(name, s, reason, c)
	}
	if err := save(statePath, st); err != nil {
		return err
	}
	return deliver(&st, statePath, c, logger)
}

func main() {
	path := flag.String("config", "config.toml", "path to TOML or JSON configuration")
	flag.Parse()
	if err := run(*path); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
