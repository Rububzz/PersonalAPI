package apiclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// newFakeAPI starts a real HTTP server on a random local port that answers
// every request with handler. It is closed automatically when the test ends.
func newFakeAPI(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func TestProgress(t *testing.T) {
	srv := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		// the client must call exactly this endpoint
		if r.Method != http.MethodGet || r.URL.Path != "/books/1/progress" {
			t.Errorf("request = %s %s, want GET /books/1/progress", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"book_id":1,"sessions":2,"pages_read":140,"current_page":120,
			"last_read_at":"2026-11-10T20:00:00Z","status":"reading","total_pages":180,
			"percent_complete":66.67}`))
	})

	got, err := New(srv.URL).Progress(context.Background(), 1)
	if err != nil {
		t.Fatalf("Progress: %v", err)
	}
	if got.BookID != 1 || got.Sessions != 2 || got.PagesRead != 140 || got.CurrentPage != 120 ||
		got.Status != "reading" || got.TotalPages != 180 || got.PercentComplete != 66.67 {
		t.Errorf("got %+v, want the values the fake API sent", got)
	}
	if got.LastReadAt == nil {
		t.Errorf("last_read_at = nil, want 2026-11-10T20:00:00Z")
	} else if *got.LastReadAt != "2026-11-10T20:00:00Z" {
		t.Errorf("last_read_at = %q, want 2026-11-10T20:00:00Z", *got.LastReadAt)
	}
}

func TestLogSession(t *testing.T) {
	srv := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/books/1/sessions" {
			t.Errorf("request = %s %s, want POST /books/1/sessions", r.Method, r.URL.Path)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", ct)
		}
		// decode into a map, so we can see exactly which keys the client sent
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		if body["end_page"] != float64(150) { // JSON numbers decode to float64 in a map
			t.Errorf("end_page = %v, want 150", body["end_page"])
		}
		if _, ok := body["start_page"]; ok {
			t.Errorf("body has start_page %v, want it left out so the API uses the current page", body["start_page"])
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"session_id":7,"book_id":1,"start_page":120,"end_page":150,
			"read_at":"2026-12-15T01:00:00Z","pages_read":30}`))
	})

	got, err := New(srv.URL).LogSession(context.Background(), 1, 150, time.Time{})
	if err != nil {
		t.Fatalf("LogSession: %v", err)
	}
	if got.SessionID != 7 || got.StartPage != 120 || got.EndPage != 150 || got.PagesRead != 30 {
		t.Errorf("got %+v, want session 7, pages 120-150, pages_read 30", got)
	}
}

// TestAPIErrors checks that any non-2xx answer becomes an *APIError
// carrying the status code, the message and (for 400s) the fields.
func TestAPIErrors(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		call        func(c *Client) error
		wantMessage string // "" means: don't check the message
		wantField   string // "" means: no fields expected
	}{
		{
			name:        "progress of unknown book",
			status:      http.StatusNotFound,
			body:        `{"error":"book not found"}`,
			call:        func(c *Client) error { _, err := c.Progress(context.Background(), 999); return err },
			wantMessage: "book not found",
		},
		{
			name:        "session past the last page",
			status:      http.StatusBadRequest,
			body:        `{"error":"validation failed","fields":{"end_page":"must be after your current page"}}`,
			call:        func(c *Client) error { _, err := c.LogSession(context.Background(), 1, 10, time.Time{}); return err },
			wantMessage: "validation failed",
			wantField:   "end_page",
		},
		{
			name:        "session on a completed book",
			status:      http.StatusConflict,
			body:        `{"error":"book is not in reading status"}`,
			call:        func(c *Client) error { _, err := c.LogSession(context.Background(), 1, 10, time.Time{}); return err },
			wantMessage: "book is not in reading status",
		},
		{
			name:   "server error that isn't JSON",
			status: http.StatusInternalServerError,
			body:   `oops`,
			call:   func(c *Client) error { _, err := c.Progress(context.Background(), 1); return err },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				w.Write([]byte(tt.body))
			})

			err := tt.call(New(srv.URL))

			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("err = %v (%T), want an *APIError", err, err)
			}
			if apiErr.StatusCode != tt.status {
				t.Errorf("StatusCode = %d, want %d", apiErr.StatusCode, tt.status)
			}
			if tt.wantMessage != "" && apiErr.Message != tt.wantMessage {
				t.Errorf("Message = %q, want %q", apiErr.Message, tt.wantMessage)
			}
			if tt.wantField != "" {
				if _, ok := apiErr.Fields[tt.wantField]; !ok {
					t.Errorf("Fields = %v, want a %q entry", apiErr.Fields, tt.wantField)
				}
			}
		})
	}
}

// TestContextCancel checks the request stops when the caller's context ends,
// instead of waiting for a slow API.
func TestContextCancel(t *testing.T) {
	srv := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done() // never answer; wait until the client gives up
	})

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := New(srv.URL).Progress(ctx, 1)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want it to wrap context.DeadlineExceeded (use %%w)", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("took %v, want the request to stop right after the 50ms deadline", took)
	}
}

// TestAPIDown checks a network failure is a normal error, not an *APIError.
func TestAPIDown(t *testing.T) {
	_, err := New("http://127.0.0.1:1").Progress(context.Background(), 1) // nothing listens on port 1
	if err == nil {
		t.Fatal("err = nil, want a connection error")
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		t.Errorf("err = %v is an *APIError, want a plain network error (the API never answered)", err)
	}
}
