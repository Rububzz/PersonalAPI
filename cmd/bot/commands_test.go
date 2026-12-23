package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Rububzz/Personal-API/internal/apiclient"
)

// newFakeAPI starts a fake reading API and returns a client pointed at it.
// It knows one book (id 1): 40 of 400 pages read. Any other id is a 404.
// POST /books/1/sessions answers like the real API, or with an error
// chosen by end_page so each error kind can be tested:
//
//	end_page 10  -> 400 with fields (end_page not after current page)
//	end_page 409 -> 409 book is not in reading status
//	end_page 500 -> 500 with a non-JSON body
func newFakeAPI(t *testing.T) *apiclient.Client {
	t.Helper()
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	notFound := map[string]string{"error": "book not found"}

	mux.HandleFunc("GET /books/{id}/progress", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "1" {
			writeJSON(w, http.StatusNotFound, notFound)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"book_id": 1, "sessions": 2, "pages_read": 55, "current_page": 40, // 55 > 40: some pages were re-read
			"last_read_at": "2026-12-15T10:00:00Z", "status": "reading",
			"total_pages": 400, "percent_complete": 10.0,
		})
	})
	mux.HandleFunc("POST /books/{id}/sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "1" {
			writeJSON(w, http.StatusNotFound, notFound)
			return
		}
		var req struct {
			EndPage int `json:"end_page"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("bad request body: %v", err)
		}
		switch req.EndPage {
		case 10:
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "validation failed",
				"fields": map[string]string{
					"start_page": "must be at least 0",
					"end_page":   "must be greater than or equal to start page",
				},
			})
		case 409:
			writeJSON(w, http.StatusConflict, map[string]string{"error": "book is not in reading status"})
		case 500:
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte("oops"))
		default:
			writeJSON(w, http.StatusCreated, map[string]any{
				"session_id": 7, "book_id": 1, "start_page": 40, "end_page": req.EndPage,
				"read_at": "2026-12-16T10:00:00Z", "pages_read": req.EndPage - 40,
			})
		}
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return apiclient.New(srv.URL)
}

// quietLogger throws log lines away so test output stays readable.
func quietLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func TestHandleCommand(t *testing.T) {
	api := newFakeAPI(t)

	tests := []struct {
		name string
		text string
		want string
	}{
		// happy paths
		{"progress", "/progress 1", "book 1: page 40 of 400 (10.0%), reading"},
		{"progress extra spaces", "  /progress   1 ", "book 1: page 40 of 400 (10.0%), reading"},
		{"log", "/log 1 120", "logged book 1: pages 40 to 120 (80 pages)"},

		// typing mistakes: caught before calling the API
		{"progress no id", "/progress", "usage: /progress <book_id>"},
		{"progress two ids", "/progress 1 2", "usage: /progress <book_id>"},
		{"log no page", "/log 1", "usage: /log <book_id> <end_page>"},
		{"log too many", "/log 1 2 3", "usage: /log <book_id> <end_page>"},
		{"progress id not a number", "/progress abc", "book_id must be a positive whole number"},
		{"progress id zero", "/progress 0", "book_id must be a positive whole number"},
		{"log id zero", "/log 0 5", "book_id must be a positive whole number"},
		{"log page not a number", "/log 1 abc", "end_page must be a positive whole number"},
		{"log page negative", "/log 1 -5", "end_page must be a positive whole number"},

		// the API said no: reply must be specific, not a raw Go error
		{"progress unknown book", "/progress 999", "book 999 not found"},
		{"log unknown book", "/log 999 50", "book 999 not found"},
		{"log validation fields (sorted)", "/log 1 10",
			"end_page must be greater than or equal to start page; start_page must be at least 0"},
		{"log conflict", "/log 1 409", "book is not in reading status"},
		{"log server error", "/log 1 500", "Internal Server Error"},

		// anything else: help
		{"empty", "", helpText},
		{"start", "/start", helpText},
		{"plain text", "hello", helpText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := handleCommand(context.Background(), api, quietLogger(), tt.text, time.Time{})
			if got != tt.want {
				t.Errorf("handleCommand(%q)\n got: %q\nwant: %q", tt.text, got, tt.want)
			}
		})
	}
}

// With the API down, the user gets a friendly line, never Go's
// "dial tcp ... connection refused".
func TestHandleCommandAPIDown(t *testing.T) {
	api := apiclient.New("http://127.0.0.1:1") // nothing listens on port 1
	want := "the API is not answering, try again later"
	for _, text := range []string{"/progress 1", "/log 1 50"} {
		got := handleCommand(context.Background(), api, quietLogger(), text, time.Time{})
		if got != want {
			t.Errorf("handleCommand(%q) = %q, want %q", text, got, want)
		}
	}
}
