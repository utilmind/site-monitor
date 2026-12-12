package telegram

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestSend(t *testing.T) {
	if got := split("аб🙂гд", 2, 2); !slices.Equal(got, []string{"аб", "🙂г"}) {
		t.Fatal(got)
	}
	chunks, err := htmlChunks("<b>A&amp;<i>🙂B</i></b>", 2, 12)
	if err != nil || !slices.Equal(chunks, []string{"<b>A&amp;<i></i></b>", "<b><i>🙂B</i></b>"}) {
		t.Fatal(chunks, err)
	}
	previous := httpClient
	defer func() { httpClient = previous }()
	var ids []int64
	httpClient = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		var payload struct {
			Chat int64 `json:"chat_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, payload.Chat)
		body := "{\"ok\":true}"
		if payload.Chat == 1 {
			body = "{\"ok\":false,\"error_code\":403}"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	err = (Client{"100:test", 4096, 12}).Send(context.Background(), "hello", 1, -2)
	if err == nil || !slices.Equal(ids, []int64{1, -2}) {
		t.Fatal(err, ids)
	}
}
