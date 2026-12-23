package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

var sentAt = time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC) // "sent 3 hours ago"

func TestMessageDateDecodes(t *testing.T) {
	raw := `{"update_id":5,"message":{"message_id":9,"date":1798005600,"text":"/log 1 120",
		"from":{"id":42},"chat":{"id":42}}}`
	var u update
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if u.Message == nil || u.Message.Date != 1798005600 {
		t.Fatalf("Message.Date = %+v, want 1798005600 (add Date int64 with tag date)", u.Message)
	}
}

func TestMessageTime(t *testing.T) {
	now := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		date int64
		want time.Time
	}{
		{"sent earlier", now.Add(-3 * time.Hour).Unix(), now.Add(-3 * time.Hour)},
		{"sent a day ago", now.Add(-23 * time.Hour).Unix(), now.Add(-23 * time.Hour)},
		{"slightly ahead is fine", now.Add(30 * time.Second).Unix(), now.Add(30 * time.Second)},
		{"far in the future: clock is wrong", now.Add(10 * time.Minute).Unix(), now},
		{"no date", 0, now},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := messageTime(tt.date, now)
			if !got.Equal(tt.want) { // Equal compares the instant, ignoring time zone
				t.Errorf("messageTime(%d) = %v, want %v", tt.date, got, tt.want)
			}
		})
	}
}

// lastReadAt returns the read_at the fake API got in its last session POST
// ("" if none was sent).
func lastReadAt(t *testing.T, b *booksAPI) string {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lastBody == nil {
		t.Fatal("the fake API got no POST /books/1/sessions")
	}
	s, _ := b.lastBody["read_at"].(string)
	return s
}

func TestLogCommandSendsMessageTime(t *testing.T) {
	api, books := newBooksAPI(t)
	got := handleCommand(context.Background(), api, quietLogger(), "/log 1 120", sentAt)
	if got != "logged book 1: pages 40 to 120 (80 pages)" {
		t.Errorf("reply = %q", got)
	}
	if ra := lastReadAt(t, books); ra != "2026-12-23T06:00:00Z" {
		t.Errorf("API got read_at %q, want 2026-12-23T06:00:00Z (when the message was sent)", ra)
	}
}

func TestLogCommandZeroTimeSendsNoReadAt(t *testing.T) {
	api, books := newBooksAPI(t)
	handleCommand(context.Background(), api, quietLogger(), "/log 1 120", time.Time{})
	if ra := lastReadAt(t, books); ra != "" {
		t.Errorf("API got read_at %q, want none for a zero time", ra)
	}
}

// The plain-English path must use the message time too.
func TestLLMLogSessionSendsMessageTime(t *testing.T) {
	model, _ := newScriptedLLM(t,
		callReply("call_1", "log_session", `{"book_id":1,"end_page":120}`),
		textReply2("Logged pages 40 to 120."),
	)
	api, books := newBooksAPI(t)
	if _, err := askLLM(context.Background(), model, api, "I read Dune up to page 120", sentAt); err != nil {
		t.Fatalf("askLLM: %v", err)
	}
	if ra := lastReadAt(t, books); ra != "2026-12-23T06:00:00Z" {
		t.Errorf("API got read_at %q, want 2026-12-23T06:00:00Z", ra)
	}
}

// handleMessage passes the time on, on both routes.
func TestHandleMessagePassesMessageTime(t *testing.T) {
	t.Run("slash command", func(t *testing.T) {
		api, books := newBooksAPI(t)
		handleMessage(context.Background(), api, nil, quietLogger(), "/log 1 120", sentAt)
		if ra := lastReadAt(t, books); ra != "2026-12-23T06:00:00Z" {
			t.Errorf("read_at = %q", ra)
		}
	})
	t.Run("plain text", func(t *testing.T) {
		model, _ := newScriptedLLM(t,
			callReply("call_1", "log_session", `{"book_id":1,"end_page":120}`),
			textReply2("Done."),
		)
		api, books := newBooksAPI(t)
		handleMessage(context.Background(), api, model, quietLogger(), "read up to 120", sentAt)
		if ra := lastReadAt(t, books); ra != "2026-12-23T06:00:00Z" {
			t.Errorf("read_at = %q", ra)
		}
	})
}
