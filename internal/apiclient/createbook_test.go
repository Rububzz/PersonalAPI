package apiclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func TestCreateBook(t *testing.T) {
	var body map[string]any
	srv := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/books" {
			t.Errorf("got %s %s, want POST /books", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"book_id":3,"title":"Dune","author":"Frank Herbert","edition":2,"total_pages":412,"status":"reading","created_at":"2026-12-22T10:00:00Z"}`))
	})

	book, err := New(srv.URL).CreateBook(context.Background(), "Dune", "Frank Herbert", 2, 412)
	if err != nil {
		t.Fatalf("CreateBook: %v", err)
	}
	// JSON numbers decode as float64 into map[string]any.
	want := map[string]any{"title": "Dune", "author": "Frank Herbert", "edition": 2.0, "total_pages": 412.0}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("request body[%q] = %v, want %v (full body %v)", k, body[k], v, body)
		}
	}
	wantBook := Book{BookID: 3, Title: "Dune", Author: "Frank Herbert", Edition: 2, TotalPages: 412,
		Status: "reading", CreatedAt: "2026-12-22T10:00:00Z"}
	if book != wantBook {
		t.Errorf("book = %+v\nwant   %+v", book, wantBook)
	}
}

// A 400 from the API must come back as *APIError with the field messages,
// so the bot can show "title must not be empty".
func TestCreateBookValidation(t *testing.T) {
	srv := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"validation failed","fields":{"title":"must not be empty"}}`))
	})
	_, err := New(srv.URL).CreateBook(context.Background(), "", "Frank Herbert", 1, 412)
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %v, want *APIError", err)
	}
	if apiErr.StatusCode != http.StatusBadRequest || apiErr.Fields["title"] != "must not be empty" {
		t.Errorf("apiErr = %+v", apiErr)
	}
}
