package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rububzz/Personal-API/internal/apiclient"
)

// fakeCreateBook answers POST /books like the real API: trims title and
// author, defaults edition 0 to 1, validates, rejects the title "Dupe" as
// a duplicate (409), and otherwise creates book 3. It stores the request
// body it got in *last so tests can check what the bot sent.
func fakeCreateBook(mu *sync.Mutex, last *map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		*last = body
		mu.Unlock()

		write := func(status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(v)
		}
		title, _ := body["title"].(string)
		author, _ := body["author"].(string)
		title, author = strings.TrimSpace(title), strings.TrimSpace(author)
		edition, _ := body["edition"].(float64)
		pages, _ := body["total_pages"].(float64)
		if edition == 0 {
			edition = 1
		}
		problems := map[string]string{}
		if title == "" {
			problems["title"] = "must not be empty"
		}
		if author == "" {
			problems["author"] = "must not be empty"
		}
		if pages < 1 {
			problems["total_pages"] = "must be at least 1"
		}
		if len(problems) > 0 {
			write(http.StatusBadRequest, map[string]any{"error": "validation failed", "fields": problems})
			return
		}
		if title == "Dupe" {
			write(http.StatusConflict, map[string]string{"error": "book already exists"})
			return
		}
		write(http.StatusCreated, map[string]any{"book_id": 3, "title": title, "author": author,
			"edition": int(edition), "total_pages": int(pages), "status": "reading",
			"created_at": "2026-12-22T10:00:00Z"})
	}
}

func TestAddBookCommand(t *testing.T) {
	api, books := newBooksAPI(t)
	const usage = "usage: /addbook <title> | <author> | <pages> [| <edition>]"

	tests := []struct {
		name        string
		text        string
		want        string
		wantEdition float64 // edition the API should have received; 0 = API not called
	}{
		{"basic", "/addbook Dune | Frank Herbert | 412",
			`added "Dune" by Frank Herbert as book 3 (412 pages)`, 1},
		{"with edition", "/addbook Dune | Frank Herbert | 412 | 2",
			`added "Dune" by Frank Herbert as book 3 (412 pages)`, 2},
		{"spaces everywhere", "  /addbook   The Hobbit|J.R.R. Tolkien|  310  ",
			`added "The Hobbit" by J.R.R. Tolkien as book 3 (310 pages)`, 1},

		// typing mistakes: caught before calling the API (and no panic)
		{"nothing after", "/addbook", usage, 0},
		{"title only", "/addbook Dune", usage, 0},
		{"two parts", "/addbook Dune | Frank Herbert", usage, 0},
		{"five parts", "/addbook a | b | 1 | 1 | 1", usage, 0},
		{"pages not a number", "/addbook Dune | Frank Herbert | lots", "total_pages must be a positive whole number", 0},
		{"pages zero", "/addbook Dune | Frank Herbert | 0", "total_pages must be a positive whole number", 0},
		{"edition not a number", "/addbook Dune | Frank Herbert | 412 | two", "edition must be a positive whole number", 0},
		{"edition zero", "/addbook Dune | Frank Herbert | 412 | 0", "edition must be a positive whole number", 0},

		// the API said no: shown through errorReply
		{"empty title", "/addbook  | Frank Herbert | 412", "title must not be empty", 1},
		{"duplicate", "/addbook Dupe | Someone | 100", "book already exists", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			books.mu.Lock()
			books.lastCreate = nil
			books.mu.Unlock()

			got := handleCommand(context.Background(), api, quietLogger(), tt.text, time.Time{})
			if got != tt.want {
				t.Errorf("handleCommand(%q)\n got: %q\nwant: %q", tt.text, got, tt.want)
			}

			books.mu.Lock()
			body := books.lastCreate
			books.mu.Unlock()
			if tt.wantEdition == 0 {
				if body != nil {
					t.Errorf("API was called with %v, want no call for bad input", body)
				}
				return
			}
			if body == nil {
				t.Fatalf("API was not called")
			}
			if body["edition"] != tt.wantEdition {
				t.Errorf("API got edition %v, want %v", body["edition"], tt.wantEdition)
			}
		})
	}
}

func TestAddBookCommandAPIDown(t *testing.T) {
	api := apiclient.New("http://127.0.0.1:1") // nothing listens on port 1
	got := handleCommand(context.Background(), api, quietLogger(), "/addbook Dune | Frank Herbert | 412", time.Time{})
	if want := "the API is not answering, try again later"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHelpMentionsAddBook(t *testing.T) {
	if !strings.Contains(helpText, "/addbook") {
		t.Errorf("helpText %q should list /addbook", helpText)
	}
}

// The model asks to create a book without an edition: the bot defaults it
// to 1 and hands the new book (with its id) back to the model.
func TestAskLLMCreateBook(t *testing.T) {
	model, script := newScriptedLLM(t,
		callReply("call_1", "create_book", `{"title":"Dune","author":"Frank Herbert","total_pages":412}`),
		textReply2("Added Dune as book 3."),
	)
	api, books := newBooksAPI(t)

	got, err := askLLM(context.Background(), model, api, "add Dune by Frank Herbert, 412 pages", time.Time{})
	if err != nil {
		t.Fatalf("askLLM: %v", err)
	}
	if got != "Added Dune as book 3." {
		t.Errorf("answer = %q", got)
	}
	books.mu.Lock()
	body := books.lastCreate
	books.mu.Unlock()
	if body == nil {
		t.Fatal("create_book never reached POST /books")
	}
	if body["edition"] != 1.0 || body["total_pages"] != 412.0 || body["title"] != "Dune" {
		t.Errorf("API got %v, want title Dune, total_pages 412, edition 1 (the default)", body)
	}
	tools := toolMessages(script.request(t, 1))
	if len(tools) != 1 {
		t.Fatalf("want 1 tool message, got %+v", tools)
	}
	var book struct {
		BookID int `json:"book_id"`
	}
	if err := json.Unmarshal([]byte(tools[0].Content), &book); err != nil || book.BookID != 3 {
		t.Errorf("tool result %q should be the new book's JSON with book_id 3 (err %v)", tools[0].Content, err)
	}
}
