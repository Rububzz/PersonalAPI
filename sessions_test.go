package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestOptionalStartPage checks what start_page a new session gets,
// depending on what was logged before and what the request sends.
func TestOptionalStartPage(t *testing.T) {
	tests := []struct {
		name          string
		before        []string // sessions logged first (arrange)
		body          string   // the session under test (act)
		wantStatus    int
		wantStartPage int // only checked when wantStatus is 201
		wantPagesRead int
	}{
		{
			name:          "first session, no start_page: starts at 0",
			body:          `{"end_page": 20}`,
			wantStatus:    http.StatusCreated,
			wantStartPage: 0,
			wantPagesRead: 20,
		},
		{
			name:          "no start_page: starts at the current page",
			before:        []string{`{"start_page": 0, "end_page": 20}`},
			body:          `{"end_page": 50}`,
			wantStatus:    http.StatusCreated,
			wantStartPage: 20,
			wantPagesRead: 30,
		},
		{
			name:          "current page is the furthest end_page, not the latest session",
			before:        []string{`{"start_page": 0, "end_page": 120}`, `{"start_page": 30, "end_page": 50}`},
			body:          `{"end_page": 150}`,
			wantStatus:    http.StatusCreated,
			wantStartPage: 120,
			wantPagesRead: 30,
		},
		{
			name:          "explicit 0 is kept, not replaced by the default",
			before:        []string{`{"start_page": 0, "end_page": 20}`},
			body:          `{"start_page": 0, "end_page": 10}`,
			wantStatus:    http.StatusCreated,
			wantStartPage: 0,
			wantPagesRead: 10,
		},
		{
			name:       "no start_page and end before the current page",
			before:     []string{`{"start_page": 0, "end_page": 50}`},
			body:       `{"end_page": 30}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "no start_page and end equal to the current page",
			before:     []string{`{"start_page": 0, "end_page": 50}`},
			body:       `{"end_page": 50}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "explicit start equal to end",
			body:       `{"start_page": 20, "end_page": 20}`,
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestApp(t)

			// arrange: a 180-page book, plus any earlier sessions
			if w := doRequest(t, a, http.MethodPost, "/books", `{"title":"The Great Gatsby","author":"F. Scott Fitzgerald","total_pages":180}`); w.Code != http.StatusCreated {
				t.Fatalf("arrange book: want 201, got %d, body: %s", w.Code, w.Body.String())
			}
			for _, body := range tt.before {
				if w := doRequest(t, a, http.MethodPost, "/books/1/sessions", body); w.Code != http.StatusCreated {
					t.Fatalf("arrange session %s: want 201, got %d, body: %s", body, w.Code, w.Body.String())
				}
			}

			// act
			w := doRequest(t, a, http.MethodPost, "/books/1/sessions", tt.body)

			// assert
			if w.Code != tt.wantStatus {
				t.Fatalf("want status %d, got %d, body: %s", tt.wantStatus, w.Code, w.Body.String())
			}
			if tt.wantStatus != http.StatusCreated {
				return
			}
			var got session
			if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got.StartPage != tt.wantStartPage || got.PagesRead != tt.wantPagesRead {
				t.Errorf("start_page = %d, pages_read = %d; want %d and %d",
					got.StartPage, got.PagesRead, tt.wantStartPage, tt.wantPagesRead)
			}
		})
	}
}

// TestCurrentPageErrorShape checks that the new 400 uses the shared
// validation shape, with the problem under "end_page".
func TestCurrentPageErrorShape(t *testing.T) {
	a := newTestApp(t)
	doRequest(t, a, http.MethodPost, "/books", `{"title":"The Great Gatsby","author":"F. Scott Fitzgerald","total_pages":180}`)
	if w := doRequest(t, a, http.MethodPost, "/books/1/sessions", `{"start_page": 0, "end_page": 50}`); w.Code != http.StatusCreated {
		t.Fatalf("arrange: want 201, got %d, body: %s", w.Code, w.Body.String())
	}

	w := doRequest(t, a, http.MethodPost, "/books/1/sessions", `{"end_page": 30}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("want status %d, got %d, body: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
	var got errorResponse
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Error != "validation failed" {
		t.Errorf("error = %q, want %q", got.Error, "validation failed")
	}
	if _, ok := got.Fields["end_page"]; !ok {
		t.Errorf("fields = %v, want an \"end_page\" entry", got.Fields)
	}
}
