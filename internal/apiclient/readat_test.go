package apiclient

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// captureSessionBody runs LogSession against a fake API and returns the
// JSON body the client sent.
func captureSessionBody(t *testing.T, readAt time.Time) map[string]any {
	t.Helper()
	var body map[string]any
	srv := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"session_id":7,"book_id":1,"start_page":40,"end_page":150,"read_at":"2026-12-23T03:00:00Z","pages_read":110}`))
	})
	if _, err := New(srv.URL).LogSession(context.Background(), 1, 150, readAt); err != nil {
		t.Fatalf("LogSession: %v", err)
	}
	return body
}

// read_at goes out as RFC 3339 in UTC, whatever zone the time.Time is in.
func TestLogSessionSendsReadAt(t *testing.T) {
	sgt := time.FixedZone("UTC+8", 8*60*60)
	body := captureSessionBody(t, time.Date(2026, 12, 23, 11, 0, 0, 0, sgt))
	if body["read_at"] != "2026-12-23T03:00:00Z" {
		t.Errorf("read_at = %v, want 2026-12-23T03:00:00Z (11:00 at UTC+8, in UTC)", body["read_at"])
	}
	if body["end_page"] != 150.0 {
		t.Errorf("end_page = %v, want 150", body["end_page"])
	}
}

// A zero time.Time means "unknown": send no read_at so the API uses its own now.
func TestLogSessionZeroTimeOmitsReadAt(t *testing.T) {
	body := captureSessionBody(t, time.Time{})
	if v, ok := body["read_at"]; ok {
		t.Errorf("body has read_at = %v, want no read_at field for a zero time (full body %v)", v, body)
	}
}
