package apiclient

import (
	"context"
	"net/http"
	"testing"
)

func TestListBooks(t *testing.T) {
	srv := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/books" {
			t.Errorf("got %s %s, want GET /books", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[
			{"book_id":1,"title":"Dune","author":"Frank Herbert","edition":1,"total_pages":412,"status":"reading","created_at":"2026-12-01T10:00:00Z"},
			{"book_id":2,"title":"Emma","author":"Jane Austen","edition":2,"total_pages":480,"status":"completed","created_at":"2026-12-02T10:00:00Z"}
		]`))
	})

	books, err := New(srv.URL).ListBooks(context.Background())
	if err != nil {
		t.Fatalf("ListBooks: %v", err)
	}
	if len(books) != 2 {
		t.Fatalf("got %d books, want 2", len(books))
	}
	want := Book{BookID: 2, Title: "Emma", Author: "Jane Austen", Edition: 2, TotalPages: 480,
		Status: "completed", CreatedAt: "2026-12-02T10:00:00Z"}
	if books[1] != want {
		t.Errorf("books[1] = %+v\nwant      %+v", books[1], want)
	}
}

func TestListBooksEmpty(t *testing.T) {
	srv := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[]`))
	})
	books, err := New(srv.URL).ListBooks(context.Background())
	if err != nil {
		t.Fatalf("ListBooks: %v", err)
	}
	if len(books) != 0 {
		t.Errorf("got %d books, want 0", len(books))
	}
}
