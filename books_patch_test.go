package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestUpdateBookStatus checks PATCH /books/{id} for a 180-page book that is
// still "reading", unless the row reads it to the end first.
func TestUpdateBookStatus(t *testing.T) {
	tests := []struct {
		name       string
		finish     bool // arrange: read to page 180 first, so the book is "completed"
		path       string
		body       string
		wantStatus int
		wantBook   string // the book's status in the 200 response
	}{
		{name: "abandon a book", path: "/books/1", body: `{"status":"abandoned"}`, wantStatus: http.StatusOK, wantBook: "abandoned"},
		{name: "mark as completed", path: "/books/1", body: `{"status":"completed"}`, wantStatus: http.StatusOK, wantBook: "completed"},
		{name: "same status again is not a 404", path: "/books/1", body: `{"status":"reading"}`, wantStatus: http.StatusOK, wantBook: "reading"},
		{name: "re-read a completed book", finish: true, path: "/books/1", body: `{"status":"reading"}`, wantStatus: http.StatusOK, wantBook: "reading"},
		{name: "unknown status", path: "/books/1", body: `{"status":"paused"}`, wantStatus: http.StatusBadRequest},
		{name: "nothing to update", path: "/books/1", body: `{}`, wantStatus: http.StatusBadRequest},
		{name: "unknown field", path: "/books/1", body: `{"title":"New title"}`, wantStatus: http.StatusBadRequest},
		{name: "broken JSON", path: "/books/1", body: `{"status":`, wantStatus: http.StatusBadRequest},
		{name: "bad id", path: "/books/abc", body: `{"status":"abandoned"}`, wantStatus: http.StatusBadRequest},
		{name: "unknown book", path: "/books/999", body: `{"status":"abandoned"}`, wantStatus: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestApp(t)

			// arrange
			if w := doRequest(t, a, http.MethodPost, "/books", `{"title":"The Great Gatsby","author":"F. Scott Fitzgerald","total_pages":180}`); w.Code != http.StatusCreated {
				t.Fatalf("arrange book: want 201, got %d, body: %s", w.Code, w.Body.String())
			}
			if tt.finish {
				if w := doRequest(t, a, http.MethodPost, "/books/1/sessions", `{"start_page":0,"end_page":180}`); w.Code != http.StatusCreated {
					t.Fatalf("arrange finish: want 201, got %d, body: %s", w.Code, w.Body.String())
				}
			}

			// act
			w := doRequest(t, a, http.MethodPatch, tt.path, tt.body)

			// assert
			if w.Code != tt.wantStatus {
				t.Fatalf("want status %d, got %d, body: %s", tt.wantStatus, w.Code, w.Body.String())
			}
			if tt.wantStatus != http.StatusOK {
				return
			}
			var got book
			if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got.BookID != 1 || got.Title != "The Great Gatsby" || got.Status != tt.wantBook {
				t.Errorf("got %+v, want book 1, The Great Gatsby, status %q", got, tt.wantBook)
			}
		})
	}
}

// TestUpdateBookStatusIsSaved checks the change is really stored,
// not only echoed back in the response.
func TestUpdateBookStatusIsSaved(t *testing.T) {
	a := newTestApp(t)
	doRequest(t, a, http.MethodPost, "/books", `{"title":"The Great Gatsby","author":"F. Scott Fitzgerald","total_pages":180}`)

	if w := doRequest(t, a, http.MethodPatch, "/books/1", `{"status":"abandoned"}`); w.Code != http.StatusOK {
		t.Fatalf("patch: want 200, got %d, body: %s", w.Code, w.Body.String())
	}

	w := doRequest(t, a, http.MethodGet, "/books/1", "")
	var got book
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Status != "abandoned" {
		t.Errorf("GET after PATCH: status = %q, want %q", got.Status, "abandoned")
	}
}

// TestReReadAllowsNewSessions checks the whole re-read story:
// finish the book, sessions are refused, PATCH back to reading, sessions work again.
func TestReReadAllowsNewSessions(t *testing.T) {
	a := newTestApp(t)
	doRequest(t, a, http.MethodPost, "/books", `{"title":"The Great Gatsby","author":"F. Scott Fitzgerald","total_pages":180}`)
	doRequest(t, a, http.MethodPost, "/books/1/sessions", `{"start_page":0,"end_page":180}`)

	if w := doRequest(t, a, http.MethodPost, "/books/1/sessions", `{"start_page":0,"end_page":20}`); w.Code != http.StatusConflict {
		t.Fatalf("before re-read: want 409, got %d, body: %s", w.Code, w.Body.String())
	}
	if w := doRequest(t, a, http.MethodPatch, "/books/1", `{"status":"reading"}`); w.Code != http.StatusOK {
		t.Fatalf("patch: want 200, got %d, body: %s", w.Code, w.Body.String())
	}
	if w := doRequest(t, a, http.MethodPost, "/books/1/sessions", `{"start_page":0,"end_page":20}`); w.Code != http.StatusCreated {
		t.Errorf("after re-read: want 201, got %d, body: %s", w.Code, w.Body.String())
	}
}
