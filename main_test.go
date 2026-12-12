package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRunAcrossRestarts(t *testing.T) {
	marker := strings.Repeat("z", 32766) + "needle"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(marker)) }))
	defer server.Close()
	dir := t.TempDir()
	var c config
	c.Sites = map[string]site{"example": {server.URL, 200, "needle"}}
	c.Telegram.Bot = "100:example"
	c.Telegram.MaxLength = 4096
	c.Telegram.MaxParts = 12
	c.Telegram.Recipients = []int64{42}
	c.Telegram.Threshold = 2
	b, _ := json.Marshal(c)
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(path); err != nil {
		t.Fatal(err)
	}
	server.Close()
	if err := run(path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st state
	if err = json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if h := st.Sites["example"]; h.Failures != 1 || h.Down || len(st.Pending) != 0 {
		t.Fatal(st)
	}
	st.observe("example", c.Sites["example"], "text missing", c)
	st.observe("example", c.Sites["example"], "text missing", c)
	st.observe("example", c.Sites["example"], "", c)
	if len(st.Pending) != 2 || !strings.HasPrefix(st.Pending[0].Text, "DOWN") || !strings.HasPrefix(st.Pending[1].Text, "UP") {
		t.Fatal(st)
	}
}

func TestConfigFormats(t *testing.T) {
	dir := t.TempDir()
	var want config
	for _, ext := range []string{"json", "toml"} {
		data, err := os.ReadFile("config.example." + ext)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "monitor."+strings.ToUpper(ext))
		data = []byte(strings.ReplaceAll(string(data), "[BOT_ID]:[SECRET_KEY]", "100:test"))
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		got, err := loadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if ext == "json" {
			want = got
		} else if !reflect.DeepEqual(got, want) {
			t.Fatal("TOML and JSON examples differ")
		}
	}
}
