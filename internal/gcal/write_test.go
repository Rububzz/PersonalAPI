package gcal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const aiPlan = "c_aiplan123@group.calendar.google.com"

// What Google sends back for an event it just stored.
const storedEvent = `{
	"id": "evt1", "etag": "\"3181161784712000\"", "summary": "LeetCode",
	"start": {"dateTime": "2026-12-31T09:00:00+08:00"},
	"end":   {"dateTime": "2026-12-31T10:30:00+08:00"},
	"extendedProperties": {"private": {"personalapi_block_id": "b-42"}}
}`

// ourEvent is an AI Plan event as ListEvents/CreateEvent would return it.
func ourEvent() Event {
	return Event{
		ID: "evt1", CalendarID: aiPlan, Summary: "LeetCode",
		Start:   time.Date(2026, 12, 31, 9, 0, 0, 0, singapore),
		End:     time.Date(2026, 12, 31, 10, 30, 0, 0, singapore),
		ETag:    `"3181161784712000"`,
		BlockID: "b-42",
	}
}

// ------------------------------------------------------------ EnsureCalendar

func TestEnsureCalendarFindsExisting(t *testing.T) {
	var posts atomic.Int32
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		fmt.Fprint(w, `{"items":[
			{"id":"me@gmail.com","summary":"me@gmail.com","primary":true},
			{"id":"`+aiPlan+`","summary":"AI Plan"}
		]}`)
	})
	id, err := c.EnsureCalendar(context.Background(), "AI Plan")
	if err != nil {
		t.Fatalf("EnsureCalendar: %v", err)
	}
	if id != aiPlan {
		t.Errorf("id = %q, want the existing calendar %q", id, aiPlan)
	}
	if n := posts.Load(); n != 0 {
		t.Errorf("made %d POSTs, want 0 (it already exists; running twice must not make a second calendar)", n)
	}
}

func TestEnsureCalendarCreatesWhenMissing(t *testing.T) {
	var gotBody map[string]any
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/users/me/calendarList":
			// "AI Plan (old)" is a different name: exact match only.
			fmt.Fprint(w, `{"items":[{"id":"me@gmail.com","summary":"me@gmail.com"},{"id":"x","summary":"AI Plan (old)"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/calendars":
			if ct := r.Header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
			json.NewDecoder(r.Body).Decode(&gotBody)
			fmt.Fprint(w, `{"id":"`+aiPlan+`","summary":"AI Plan"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	id, err := c.EnsureCalendar(context.Background(), "AI Plan")
	if err != nil {
		t.Fatalf("EnsureCalendar: %v", err)
	}
	if id != aiPlan {
		t.Errorf("id = %q, want the new calendar's id %q", id, aiPlan)
	}
	if gotBody["summary"] != "AI Plan" {
		t.Errorf("POST /calendars body = %v, want {\"summary\": \"AI Plan\"}", gotBody)
	}
}

// --------------------------------------------------------------- CreateEvent

func TestCreateEventSendsTheRightBody(t *testing.T) {
	var got struct {
		Summary string `json:"summary"`
		Start   struct {
			DateTime string `json:"dateTime"`
		} `json:"start"`
		End struct {
			DateTime string `json:"dateTime"`
		} `json:"end"`
		Reminders struct {
			UseDefault *bool `json:"useDefault"`
			Overrides  []struct {
				Method  string `json:"method"`
				Minutes int    `json:"minutes"`
			} `json:"overrides"`
		} `json:"reminders"`
		ExtendedProperties struct {
			Private map[string]string `json:"private"`
		} `json:"extendedProperties"`
	}
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/calendars/"+aiPlan+"/events" {
			t.Errorf("got %s %s, want POST /calendars/%s/events", r.Method, r.URL.Path, aiPlan)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", ct)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("request body is not JSON: %v", err)
		}
		fmt.Fprint(w, storedEvent)
	})

	in := EventInput{
		Summary: "LeetCode",
		Start:   time.Date(2026, 12, 31, 9, 0, 0, 0, singapore),
		End:     time.Date(2026, 12, 31, 10, 30, 0, 0, singapore),
		BlockID: "b-42",
	}
	ev, err := c.CreateEvent(context.Background(), aiPlan, in)
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}

	// The request.
	if got.Summary != "LeetCode" {
		t.Errorf("body summary = %q, want LeetCode", got.Summary)
	}
	if st, err := time.Parse(time.RFC3339, got.Start.DateTime); err != nil || !st.Equal(in.Start) {
		t.Errorf("body start.dateTime = %q, want RFC 3339 for %v", got.Start.DateTime, in.Start)
	}
	if en, err := time.Parse(time.RFC3339, got.End.DateTime); err != nil || !en.Equal(in.End) {
		t.Errorf("body end.dateTime = %q, want RFC 3339 for %v", got.End.DateTime, in.End)
	}
	if got.Reminders.UseDefault == nil || *got.Reminders.UseDefault {
		t.Errorf("body reminders.useDefault missing or true; want false (send it explicitly, or Google uses the calendar's defaults)")
	}
	if len(got.Reminders.Overrides) != 1 || got.Reminders.Overrides[0].Method != "popup" || got.Reminders.Overrides[0].Minutes != 10 {
		t.Errorf("body reminders.overrides = %+v, want exactly [{popup 10}]", got.Reminders.Overrides)
	}
	if got.ExtendedProperties.Private[BlockIDKey] != "b-42" {
		t.Errorf("body extendedProperties.private = %v, want %s: b-42 (the tag that says we made it)", got.ExtendedProperties.Private, BlockIDKey)
	}

	// The result: Google's reply, turned into our Event.
	want := ourEvent()
	if ev.ID != want.ID || ev.CalendarID != aiPlan || ev.ETag != want.ETag || ev.BlockID != "b-42" || ev.Summary != "LeetCode" {
		t.Errorf("returned event = %+v, want id evt1, calendar %s, the etag Google sent, block_id b-42", ev, aiPlan)
	}
	if !ev.Start.Equal(want.Start) || !ev.End.Equal(want.End) {
		t.Errorf("returned times = %v .. %v, want %v .. %v", ev.Start, ev.End, want.Start, want.End)
	}
}

func TestCreateEventNeedsABlockID(t *testing.T) {
	var calls atomic.Int32
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, storedEvent)
	})
	_, err := c.CreateEvent(context.Background(), aiPlan, EventInput{
		Summary: "untagged", Start: time.Now(), End: time.Now().Add(time.Hour),
	})
	if err == nil {
		t.Error("got nil error for an EventInput without BlockID; every event we create must carry the tag")
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("sent %d requests, want 0 (check before calling Google)", n)
	}
}

// ---------------------------------------------------------------- ListEvents

func TestListEventsKeepsETagAndBlockID(t *testing.T) {
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[`+storedEvent+`,
			{"id":"mine","etag":"\"77\"","summary":"Typed on my phone",
			 "start":{"dateTime":"2026-12-31T12:00:00+08:00"},"end":{"dateTime":"2026-12-31T13:00:00+08:00"}}
		]}`)
	})
	from := time.Date(2026, 12, 28, 0, 0, 0, 0, singapore)
	evs, err := c.ListEvents(context.Background(), aiPlan, from, from.AddDate(0, 0, 7))
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(evs) != 2 {
		t.Fatalf("got %d events, want 2", len(evs))
	}
	if evs[0].ETag != `"3181161784712000"` || evs[0].BlockID != "b-42" {
		t.Errorf("tagged event: ETag %q BlockID %q, want the etag and b-42 from Google", evs[0].ETag, evs[0].BlockID)
	}
	if evs[1].ETag != `"77"` || evs[1].BlockID != "" {
		t.Errorf("untagged event: ETag %q BlockID %q, want etag \"77\" and no BlockID", evs[1].ETag, evs[1].BlockID)
	}
}

// --------------------------------------------------------------- UpdateEvent

func TestUpdateEventSendsIfMatch(t *testing.T) {
	var gotBody map[string]any
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/calendars/"+aiPlan+"/events/evt1" {
			t.Errorf("got %s %s, want PATCH /calendars/%s/events/evt1", r.Method, r.URL.Path, aiPlan)
		}
		if im := r.Header.Get("If-Match"); im != `"3181161784712000"` {
			t.Errorf("If-Match = %q, want the event's etag", im)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", ct)
		}
		json.NewDecoder(r.Body).Decode(&gotBody)
		fmt.Fprint(w, strings.Replace(strings.Replace(storedEvent, "3181161784712000", "3181161799990000", 1),
			"2026-12-31T09:00:00+08:00", "2026-12-31T19:00:00+08:00", 1))
	})
	in := EventInput{
		Summary: "LeetCode",
		Start:   time.Date(2026, 12, 31, 19, 0, 0, 0, singapore),
		End:     time.Date(2026, 12, 31, 20, 30, 0, 0, singapore),
	}
	ev, err := c.UpdateEvent(context.Background(), ourEvent(), in)
	if err != nil {
		t.Fatalf("UpdateEvent: %v", err)
	}
	if st, _ := gotBody["start"].(map[string]any); st == nil || st["dateTime"] == nil {
		t.Errorf("PATCH body = %v, want the new start.dateTime", gotBody)
	}
	if ev.ETag != `"3181161799990000"` {
		t.Errorf("returned ETag = %q, want the NEW etag from Google's reply", ev.ETag)
	}
	if !ev.Start.Equal(in.Start) {
		t.Errorf("returned start = %v, want %v", ev.Start, in.Start)
	}
	if ev.BlockID != "b-42" || ev.CalendarID != aiPlan {
		t.Errorf("returned event = %+v, want block_id b-42 and calendar %s kept", ev, aiPlan)
	}
}

// You moved the block on your phone, so Google's etag changed. The old etag
// must be refused, not silently overwrite your edit.
func TestUpdateEventChangedOnPhoneIs412(t *testing.T) {
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPreconditionFailed)
		fmt.Fprint(w, `{"error":{"code":412,"message":"Precondition Failed"}}`)
	})
	_, err := c.UpdateEvent(context.Background(), ourEvent(), EventInput{Summary: "x", Start: time.Now(), End: time.Now()})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("err = %v, want an *APIError with 412", err)
	}
}

// ---------------------------------------------------------------- DeleteEvent

func TestDeleteEvent(t *testing.T) {
	var gotMethod, gotPath, gotIfMatch string
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotIfMatch = r.Method, r.URL.Path, r.Header.Get("If-Match")
		w.WriteHeader(http.StatusNoContent) // Google's real answer: 204 and an EMPTY body
	})
	if err := c.DeleteEvent(context.Background(), ourEvent()); err != nil {
		t.Fatalf("DeleteEvent: %v (a 204 has no body: don't try to decode it)", err)
	}
	if gotMethod != http.MethodDelete || gotPath != "/calendars/"+aiPlan+"/events/evt1" {
		t.Errorf("got %s %s, want DELETE /calendars/%s/events/evt1", gotMethod, gotPath, aiPlan)
	}
	if gotIfMatch != `"3181161784712000"` {
		t.Errorf("If-Match = %q, want the event's etag", gotIfMatch)
	}
}

func TestDeleteEventChangedOnPhoneIs412(t *testing.T) {
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPreconditionFailed)
		io.WriteString(w, `{"error":{"code":412,"message":"Precondition Failed"}}`)
	})
	err := c.DeleteEvent(context.Background(), ourEvent())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("err = %v, want an *APIError with 412", err)
	}
}

// ------------------------------------------------------- refusing untagged

func TestRefusesEventsWithoutTheTag(t *testing.T) {
	var calls atomic.Int32
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	theirs := ourEvent()
	theirs.BlockID = "" // e.g. an event you typed into AI Plan by hand

	if _, err := c.UpdateEvent(context.Background(), theirs, EventInput{Summary: "x", Start: time.Now(), End: time.Now()}); !errors.Is(err, ErrNotOurs) {
		t.Errorf("UpdateEvent on an untagged event: err = %v, want ErrNotOurs", err)
	}
	if err := c.DeleteEvent(context.Background(), theirs); !errors.Is(err, ErrNotOurs) {
		t.Errorf("DeleteEvent on an untagged event: err = %v, want ErrNotOurs", err)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("sent %d requests to Google, want 0 (refuse before calling)", n)
	}
}

func TestWritesUseTheContext(t *testing.T) {
	var calls atomic.Int32
	c := newFakeGoogle(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, storedEvent)
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	in := EventInput{Summary: "x", Start: time.Now(), End: time.Now().Add(time.Hour), BlockID: "b"}
	if _, err := c.CreateEvent(ctx, aiPlan, in); err == nil {
		t.Error("CreateEvent with a cancelled context: got nil error")
	}
	if _, err := c.UpdateEvent(ctx, ourEvent(), in); err == nil {
		t.Error("UpdateEvent with a cancelled context: got nil error")
	}
	if err := c.DeleteEvent(ctx, ourEvent()); err == nil {
		t.Error("DeleteEvent with a cancelled context: got nil error")
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("server got %d requests, want 0", n)
	}
}
