package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeToken stands in for the real bot token. Tests check that it never
// shows up in an error message.
const fakeToken = "123:FAKE-TOKEN"

// newFakeTelegram starts a fake Telegram server that answers with handler,
// and returns a telegram client pointed at it.
func newFakeTelegram(t *testing.T, handler http.HandlerFunc) *telegram {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &telegram{
		baseURL: srv.URL,
		token:   fakeToken,
		client:  &http.Client{Timeout: 2 * time.Second},
	}
}

func TestGetUpdates(t *testing.T) {
	tg := newFakeTelegram(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/bot"+fakeToken+"/getUpdates" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("offset"); got != "101" {
			t.Errorf("offset = %q, want 101", got)
		}
		if got := r.URL.Query().Get("timeout"); got != "30" {
			t.Errorf("timeout = %q, want 30", got)
		}
		// Second update has no "message" (e.g. an edited message): it must decode as nil.
		w.Write([]byte(`{"ok":true,"result":[
			{"update_id":101,"message":{"text":"hi","from":{"id":42},"chat":{"id":4200}}},
			{"update_id":102}
		]}`))
	})

	updates, err := tg.getUpdates(context.Background(), 101)
	if err != nil {
		t.Fatalf("getUpdates: %v", err)
	}
	if len(updates) != 2 {
		t.Fatalf("got %d updates, want 2", len(updates))
	}
	u := updates[0]
	if u.UpdateID != 101 || u.Message == nil {
		t.Fatalf("first update = %+v", u)
	}
	if u.Message.Text != "hi" || u.Message.From.ID != 42 || u.Message.Chat.ID != 4200 {
		t.Errorf("message = %+v, want text hi, from 42, chat 4200", *u.Message)
	}
	if updates[1].UpdateID != 102 || updates[1].Message != nil {
		t.Errorf("second update = %+v, want id 102 and nil Message", updates[1])
	}
}

func TestGetUpdatesErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"server error", http.StatusInternalServerError, `{"ok":false}`},
		// Status must be checked even if the body happens to look fine.
		{"bad gateway with ok body", http.StatusBadGateway, `{"ok":true,"result":[]}`},
		{"bad token", http.StatusUnauthorized, `{"ok":false,"description":"Unauthorized"}`},
		{"ok false with 200", http.StatusOK, `{"ok":false,"result":[]}`},
		{"not json", http.StatusOK, `<html>oops</html>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tg := newFakeTelegram(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				w.Write([]byte(tt.body))
			})
			updates, err := tg.getUpdates(context.Background(), 0)
			if err == nil {
				t.Fatalf("want error, got nil (updates %+v)", updates)
			}
			if strings.Contains(err.Error(), fakeToken) {
				t.Errorf("error leaks token: %v", err)
			}
		})
	}
}

func TestSendMessage(t *testing.T) {
	tg := newFakeTelegram(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/bot"+fakeToken+"/sendMessage" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.RawQuery != "" {
			t.Errorf("query = %q, want empty (text belongs in the body)", r.URL.RawQuery)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
			t.Errorf("Content-Type = %q", ct)
		}
		// ParseForm reads the urlencoded body into r.PostForm.
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		if got := r.PostForm.Get("chat_id"); got != "4200" {
			t.Errorf("chat_id = %q, want 4200", got)
		}
		// & and = would break the form if Encode didn't escape them.
		if got := r.PostForm.Get("text"); got != "you said: a&b=c 📚" {
			t.Errorf("text = %q", got)
		}
		w.Write([]byte(`{"ok":true}`))
	})

	if err := tg.sendMessage(context.Background(), 4200, "you said: a&b=c 📚"); err != nil {
		t.Fatalf("sendMessage: %v", err)
	}
}

func TestSendMessageError(t *testing.T) {
	tg := newFakeTelegram(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"ok":false,"description":"Bad Request: chat not found"}`))
	})
	err := tg.sendMessage(context.Background(), 1, "hi")
	if err == nil {
		t.Fatal("want error for 400, got nil")
	}
	if strings.Contains(err.Error(), fakeToken) {
		t.Errorf("error leaks token: %v", err)
	}
}

// When Telegram is unreachable, Go's own error contains the full URL, and
// the URL contains the token. Our errors must not pass it on.
func TestServerDownDoesNotLeakToken(t *testing.T) {
	tg := &telegram{
		baseURL: "http://127.0.0.1:1", // nothing listens on port 1
		token:   fakeToken,
		client:  &http.Client{Timeout: time.Second},
	}
	if _, err := tg.getUpdates(context.Background(), 0); err == nil {
		t.Error("getUpdates: want error, got nil")
	} else if strings.Contains(err.Error(), fakeToken) {
		t.Errorf("getUpdates error leaks token: %v", err)
	}
	if err := tg.sendMessage(context.Background(), 1, "hi"); err == nil {
		t.Error("sendMessage: want error, got nil")
	} else if strings.Contains(err.Error(), fakeToken) {
		t.Errorf("sendMessage error leaks token: %v", err)
	}
}

// A long poll can hang for 30s. Ctrl+C cancels ctx, and getUpdates must
// return right away instead of waiting for Telegram.
func TestGetUpdatesStopsOnCancel(t *testing.T) {
	release := make(chan struct{})
	tg := newFakeTelegram(t, func(w http.ResponseWriter, r *http.Request) {
		select { // pretend to be a long poll with no new messages
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := tg.getUpdates(ctx, 0)
	if err == nil {
		t.Fatal("want error after cancel, got nil")
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("getUpdates took %v after cancel, want it to return quickly", took)
	}
	if ctx.Err() == nil {
		t.Error("ctx should be done")
	}
}
