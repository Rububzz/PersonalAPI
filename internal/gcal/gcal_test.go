package gcal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newFakeGoogle starts a fake Calendar API. handler gets every request;
// the returned Client points at it, exactly as the real one points at Google.
func newFakeGoogle(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(srv.Client(), srv.URL)
}

var singapore = time.FixedZone("UTC+8", 8*60*60)

// ---------------------------------------------------------------- calendars

func TestListCalendars(t *testing.T) {
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/users/me/calendarList" {
			t.Errorf("got %s %s, want GET /users/me/calendarList", r.Method, r.URL.Path)
		}
		fmt.Fprint(w, `{"items":[
			{"id":"rubz@gmail.com","summary":"Rubz","primary":true,"selected":true},
			{"id":"en.singapore#holiday@group.v.calendar.google.com","summary":"Holidays in Singapore","selected":false}
		]}`)
	})

	cals, err := c.ListCalendars(context.Background())
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	if len(cals) != 2 {
		t.Fatalf("got %d calendars, want 2: %+v", len(cals), cals)
	}
	want0 := Calendar{ID: "rubz@gmail.com", Summary: "Rubz", Primary: true, Selected: true}
	if cals[0] != want0 {
		t.Errorf("cals[0] = %+v, want %+v", cals[0], want0)
	}
	if cals[1].Primary || cals[1].Selected || cals[1].Summary != "Holidays in Singapore" {
		t.Errorf("cals[1] = %+v, want the holidays calendar, not primary, not selected", cals[1])
	}
}

// ------------------------------------------------------------------- events

func TestListEventsSendsTheRightRequest(t *testing.T) {
	from := time.Date(2026, 12, 28, 0, 0, 0, 0, singapore)
	to := from.AddDate(0, 0, 7)

	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		// '#' must be escaped, or everything after it becomes a URL fragment
		// and never reaches the server.
		wantPath := "/calendars/en.singapore%23holiday@group.v.calendar.google.com/events"
		if r.URL.EscapedPath() != wantPath {
			t.Errorf("path = %q, want %q", r.URL.EscapedPath(), wantPath)
		}
		q := r.URL.Query()
		// timeMin/timeMax must be RFC 3339 and mean the same instants as from/to
		// (any zone is fine: "+08:00" and the UTC "Z" form are the same moment).
		for k, want := range map[string]time.Time{"timeMin": from, "timeMax": to} {
			got, err := time.Parse(time.RFC3339, q.Get(k))
			if err != nil || !got.Equal(want) {
				t.Errorf("query %s = %q, want RFC 3339 for %v", k, q.Get(k), want)
			}
		}
		checks := map[string]string{
			"singleEvents": "true", // expand weekly classes into separate events
			"orderBy":      "startTime",
		}
		for k, want := range checks {
			if got := q.Get(k); got != want {
				t.Errorf("query %s = %q, want %q", k, got, want)
			}
		}
		if q.Has("pageToken") {
			t.Errorf("first request must not send pageToken, got %q", q.Get("pageToken"))
		}
		fmt.Fprint(w, `{"items":[]}`)
	})

	events, err := c.ListEvents(context.Background(), "en.singapore#holiday@group.v.calendar.google.com", from, to)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if events == nil || len(events) != 0 {
		t.Errorf("events = %#v, want an empty non-nil slice (JSON [] not null)", events)
	}
}

func TestListEventsParsesTimedAndAllDayEvents(t *testing.T) {
	from := time.Date(2026, 12, 28, 0, 0, 0, 0, singapore)
	to := from.AddDate(0, 0, 7)

	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[
			{"id":"ev1","summary":"CS3223 lecture",
			 "start":{"dateTime":"2026-12-29T10:00:00+08:00"},
			 "end":{"dateTime":"2026-12-29T12:00:00+08:00"}},
			{"id":"ev2","summary":"New Year's Day",
			 "start":{"date":"2027-01-01"},
			 "end":{"date":"2027-01-02"}}
		]}`)
	})

	events, err := c.ListEvents(context.Background(), "primary", from, to)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(events), events)
	}

	lec := events[0]
	if lec.ID != "ev1" || lec.Summary != "CS3223 lecture" || lec.CalendarID != "primary" || lec.AllDay {
		t.Errorf("timed event = %+v, want ev1 / CS3223 lecture / calendar primary / not all-day", lec)
	}
	if want := time.Date(2026, 12, 29, 10, 0, 0, 0, singapore); !lec.Start.Equal(want) {
		t.Errorf("timed start = %v, want %v", lec.Start, want)
	}
	if want := time.Date(2026, 12, 29, 12, 0, 0, 0, singapore); !lec.End.Equal(want) {
		t.Errorf("timed end = %v, want %v", lec.End, want)
	}

	hol := events[1]
	if !hol.AllDay {
		t.Errorf("all-day event has AllDay=false: %+v", hol)
	}
	// An all-day date has no zone; it means midnight in YOUR zone (the zone of `from`),
	// and the end date is exclusive (the next midnight).
	if want := time.Date(2027, 1, 1, 0, 0, 0, 0, singapore); !hol.Start.Equal(want) {
		t.Errorf("all-day start = %v, want %v (midnight in the caller's zone, not UTC)", hol.Start, want)
	}
	if want := time.Date(2027, 1, 2, 0, 0, 0, 0, singapore); !hol.End.Equal(want) {
		t.Errorf("all-day end = %v, want %v", hol.End, want)
	}
}

func TestListEventsFollowsPages(t *testing.T) {
	var calls atomic.Int32
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch tok := r.URL.Query().Get("pageToken"); tok {
		case "":
			fmt.Fprint(w, `{"items":[
				{"id":"a","start":{"dateTime":"2026-12-29T09:00:00+08:00"},"end":{"dateTime":"2026-12-29T10:00:00+08:00"}},
				{"id":"b","start":{"dateTime":"2026-12-29T11:00:00+08:00"},"end":{"dateTime":"2026-12-29T12:00:00+08:00"}}
			],"nextPageToken":"page-2"}`)
		case "page-2":
			if got := r.URL.Query().Get("timeMin"); got == "" {
				t.Errorf("page 2 lost the other query parameters (timeMin empty)")
			}
			fmt.Fprint(w, `{"items":[
				{"id":"c","start":{"dateTime":"2026-12-30T09:00:00+08:00"},"end":{"dateTime":"2026-12-30T10:00:00+08:00"}}
			]}`)
		default:
			t.Errorf("unexpected pageToken %q", tok)
			fmt.Fprint(w, `{"items":[]}`)
		}
	})

	from := time.Date(2026, 12, 28, 0, 0, 0, 0, singapore)
	events, err := c.ListEvents(context.Background(), "primary", from, from.AddDate(0, 0, 7))
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	var ids []string
	for _, e := range events {
		ids = append(ids, e.ID)
	}
	if got := strings.Join(ids, ","); got != "a,b,c" {
		t.Errorf("event ids = %q, want \"a,b,c\" (both pages, in order)", got)
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("made %d requests, want 2 (stop when there is no nextPageToken)", n)
	}
}

// ------------------------------------------------------------------- errors

func TestGoogleErrorBecomesAPIError(t *testing.T) {
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":{"code":403,"message":"Google Calendar API has not been used in project 123"}}`)
	})

	_, err := c.ListCalendars(context.Background())
	if err == nil {
		t.Fatal("ListCalendars: got nil error for a 403")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error %v (%T) is not an *APIError (wrap with %%w)", err, err)
	}
	if apiErr.StatusCode != http.StatusForbidden {
		t.Errorf("StatusCode = %d, want 403", apiErr.StatusCode)
	}
	if !strings.Contains(apiErr.Message, "has not been used") {
		t.Errorf("Message = %q, want Google's message", apiErr.Message)
	}

	// Same for events.
	_, err = c.ListEvents(context.Background(), "primary", time.Now(), time.Now().Add(time.Hour))
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden {
		t.Errorf("ListEvents error = %v, want an *APIError with 403", err)
	}
}

func TestListEventsBadTimeIsAnError(t *testing.T) {
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[{"id":"x","start":{"dateTime":"next tuesday"},"end":{"dateTime":"2026-12-29T10:00:00+08:00"}}]}`)
	})
	_, err := c.ListEvents(context.Background(), "primary", time.Now(), time.Now().Add(time.Hour))
	if err == nil {
		t.Error("got nil error for an unparseable start time; a zero time would silently become year 1")
	}

	// Neither "dateTime" nor "date": also an error, not a zero time.
	c = newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[{"id":"y","start":{},"end":{"dateTime":"2026-12-29T10:00:00+08:00"}}]}`)
	})
	_, err = c.ListEvents(context.Background(), "primary", time.Now(), time.Now().Add(time.Hour))
	if err == nil {
		t.Error("got nil error for an event with no start date or dateTime")
	}
}

func TestRequestsUseTheContext(t *testing.T) {
	var calls atomic.Int32
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"items":[]}`)
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled: the request must not go out

	if _, err := c.ListCalendars(ctx); err == nil {
		t.Error("ListCalendars with a cancelled context: got nil error")
	}
	if _, err := c.ListEvents(ctx, "primary", time.Now(), time.Now().Add(time.Hour)); err == nil {
		t.Error("ListEvents with a cancelled context: got nil error")
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("server got %d requests, want 0 (use http.NewRequestWithContext)", n)
	}
}
