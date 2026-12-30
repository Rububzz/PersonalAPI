package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rububzz/Personal-API/internal/gcal"
)

var singapore = time.FixedZone("UTC+8", 8*3600)

// ---------------------------------------------------------------- weekBounds

func TestWeekBounds(t *testing.T) {
	monday := time.Date(2026, 12, 28, 0, 0, 0, 0, singapore)
	nextMonday := time.Date(2027, 1, 4, 0, 0, 0, 0, singapore)
	tests := []struct {
		name string
		now  time.Time
	}{
		{"Wednesday afternoon", time.Date(2026, 12, 30, 15, 0, 0, 0, singapore)},
		{"Monday at midnight exactly", monday},
		{"Monday evening", time.Date(2026, 12, 28, 21, 30, 0, 0, singapore)},
		{"Sunday late (Weekday() is 0, not 7)", time.Date(2027, 1, 3, 23, 59, 59, 0, singapore)},
		{"New Year's Day (week crosses the year)", time.Date(2027, 1, 1, 9, 0, 0, 0, singapore)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start, end := weekBounds(tt.now)
			if !start.Equal(monday) {
				t.Errorf("start = %v, want %v", start, monday)
			}
			if !end.Equal(nextMonday) {
				t.Errorf("end = %v, want %v", end, nextMonday)
			}
			if start.Location() != singapore {
				t.Errorf("start is in %v, want the zone of now (%v)", start.Location(), singapore)
			}
		})
	}

	// A week that crosses a month: Thu 1 Jan 2026 is in the week of Mon 29 Dec 2025.
	start, _ := weekBounds(time.Date(2026, 1, 1, 12, 0, 0, 0, singapore))
	if want := time.Date(2025, 12, 29, 0, 0, 0, 0, singapore); !start.Equal(want) {
		t.Errorf("week of 1 Jan 2026: start = %v, want %v", start, want)
	}
}

// ----------------------------------------------------------- GET /calendar/week

// fakeGoogle serves a calendar list and each calendar's events, and records
// which calendars were asked for and with which time range.
type fakeGoogle struct {
	mu        sync.Mutex
	calendars string            // JSON body for /users/me/calendarList
	events    map[string]string // calendar ID -> JSON body for its /events
	asked     []string          // calendar IDs whose events were requested
	timeMin   string
	timeMax   string
	status    int // if not 0, every response uses this status
}

func (f *fakeGoogle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if f.status != 0 {
		w.WriteHeader(f.status)
		fmt.Fprint(w, `{"error":{"code":500,"message":"backend error"}}`)
		return
	}
	if r.URL.Path == "/users/me/calendarList" {
		fmt.Fprint(w, f.calendars)
		return
	}
	// /calendars/{id}/events ; r.URL.Path is already unescaped.
	id, ok := strings.CutPrefix(r.URL.Path, "/calendars/")
	id, ok2 := strings.CutSuffix(id, "/events")
	if !ok || !ok2 {
		http.NotFound(w, r)
		return
	}
	f.asked = append(f.asked, id)
	f.timeMin = r.URL.Query().Get("timeMin")
	f.timeMax = r.URL.Query().Get("timeMax")
	body, found := f.events[id]
	if !found {
		body = `{"items":[]}`
	}
	fmt.Fprint(w, body)
}

// newCalendarApp is newTestApp plus a fake Google and a fixed clock.
func newCalendarApp(t *testing.T, g *fakeGoogle, now time.Time) *app {
	t.Helper()
	a := newTestApp(t)
	a.now = func() time.Time { return now }
	if g != nil {
		srv := httptest.NewServer(g)
		t.Cleanup(srv.Close)
		a.cal = gcal.New(srv.Client(), srv.URL)
	}
	return a
}

type weekResponse struct {
	WeekStart time.Time `json:"week_start"`
	WeekEnd   time.Time `json:"week_end"`
	Events    []struct {
		ID         string    `json:"id"`
		CalendarID string    `json:"calendar_id"`
		Summary    string    `json:"summary"`
		Start      time.Time `json:"start"`
		End        time.Time `json:"end"`
		AllDay     bool      `json:"all_day"`
	} `json:"events"`
}

const holidayCal = "en.singapore#holiday@group.v.calendar.google.com"

func TestCalendarWeek(t *testing.T) {
	g := &fakeGoogle{
		calendars: `{"items":[
			{"id":"me@gmail.com","summary":"me@gmail.com","primary":true,"selected":true},
			{"id":"` + holidayCal + `","summary":"Holidays in Singapore","selected":true},
			{"id":"old@group.calendar.google.com","summary":"Old module","selected":false}
		]}`,
		events: map[string]string{
			// Google sorts per calendar; across calendars the API must sort itself.
			"me@gmail.com": `{"items":[
				{"id":"gym","summary":"Gym","start":{"dateTime":"2026-12-28T07:00:00+08:00"},"end":{"dateTime":"2026-12-28T08:00:00+08:00"}},
				{"id":"dinner","summary":"Dinner","start":{"dateTime":"2027-01-02T19:00:00+08:00"},"end":{"dateTime":"2027-01-02T21:00:00+08:00"}}
			]}`,
			holidayCal: `{"items":[
				{"id":"ny","summary":"New Year's Day","start":{"date":"2027-01-01"},"end":{"date":"2027-01-02"}}
			]}`,
		},
	}
	a := newCalendarApp(t, g, time.Date(2026, 12, 30, 15, 0, 0, 0, singapore))

	w := doRequest(t, a, http.MethodGet, "/calendar/week", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var got weekResponse
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	monday := time.Date(2026, 12, 28, 0, 0, 0, 0, singapore)
	nextMonday := monday.AddDate(0, 0, 7)
	if !got.WeekStart.Equal(monday) || !got.WeekEnd.Equal(nextMonday) {
		t.Errorf("week = %v .. %v, want %v .. %v", got.WeekStart, got.WeekEnd, monday, nextMonday)
	}

	// Asked Google for exactly that week, for the ticked calendars only.
	g.mu.Lock()
	asked, timeMin, timeMax := g.asked, g.timeMin, g.timeMax
	g.mu.Unlock()
	if len(asked) != 2 {
		t.Errorf("asked for events of %v, want the 2 selected calendars only", asked)
	}
	for _, id := range asked {
		if id == "old@group.calendar.google.com" {
			t.Error("asked for events of a calendar with selected=false")
		}
	}
	if tm, err := time.Parse(time.RFC3339, timeMin); err != nil || !tm.Equal(monday) {
		t.Errorf("timeMin = %q, want Monday 00:00 (%v)", timeMin, monday)
	}
	if tm, err := time.Parse(time.RFC3339, timeMax); err != nil || !tm.Equal(nextMonday) {
		t.Errorf("timeMax = %q, want next Monday 00:00 (%v)", timeMax, nextMonday)
	}

	// All events from both calendars, sorted by start time.
	var ids []string
	for _, e := range got.Events {
		ids = append(ids, e.ID)
	}
	if want := "gym,ny,dinner"; strings.Join(ids, ",") != want {
		t.Fatalf("event order = %v, want %s (merged from all calendars, sorted by start)", ids, want)
	}
	gym, ny := got.Events[0], got.Events[1]
	if gym.CalendarID != "me@gmail.com" || gym.Summary != "Gym" || gym.AllDay {
		t.Errorf("gym = %+v, want calendar me@gmail.com, summary Gym, not all-day", gym)
	}
	if !gym.Start.Equal(time.Date(2026, 12, 28, 7, 0, 0, 0, singapore)) {
		t.Errorf("gym start = %v, want Mon 07:00 +08:00", gym.Start)
	}
	if ny.CalendarID != holidayCal || !ny.AllDay {
		t.Errorf("new year = %+v, want calendar %s and all_day true", ny, holidayCal)
	}
	if !ny.Start.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, singapore)) {
		t.Errorf("new year start = %v, want midnight 1 Jan in +08:00", ny.Start)
	}
}

func TestCalendarWeekEmptyIsAnArray(t *testing.T) {
	g := &fakeGoogle{calendars: `{"items":[{"id":"me@gmail.com","primary":true,"selected":true}]}`}
	a := newCalendarApp(t, g, time.Date(2026, 12, 30, 15, 0, 0, 0, singapore))

	w := doRequest(t, a, http.MethodGet, "/calendar/week", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"events":[]`) {
		t.Errorf("body = %s, want \"events\":[] (an empty week is [], not null)", w.Body.String())
	}
}

func TestCalendarWeekNotConnected(t *testing.T) {
	a := newCalendarApp(t, nil, time.Date(2026, 12, 30, 15, 0, 0, 0, singapore)) // no token: a.cal is nil

	w := doRequest(t, a, http.MethodGet, "/calendar/week", "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body: %s", w.Code, w.Body.String())
	}
	var e errorResponse
	if err := json.NewDecoder(w.Body).Decode(&e); err != nil || e.Error == "" {
		t.Errorf("body = %s, want {\"error\": \"...\"}", w.Body.String())
	}
}

func TestCalendarWeekGoogleFails(t *testing.T) {
	t.Run("calendar list fails", func(t *testing.T) {
		g := &fakeGoogle{status: http.StatusInternalServerError}
		a := newCalendarApp(t, g, time.Date(2026, 12, 30, 15, 0, 0, 0, singapore))
		w := doRequest(t, a, http.MethodGet, "/calendar/week", "")
		if w.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502 (Google failed, not us); body: %s", w.Code, w.Body.String())
		}
		var e errorResponse
		if err := json.NewDecoder(w.Body).Decode(&e); err != nil || e.Error == "" {
			t.Errorf("body = %s, want {\"error\": \"...\"}", w.Body.String())
		}
	})
	t.Run("events of one calendar fail", func(t *testing.T) {
		g := &fakeGoogle{
			calendars: `{"items":[{"id":"me@gmail.com","primary":true,"selected":true}]}`,
			events:    map[string]string{"me@gmail.com": `{"items":[{"id":"x","start":{"dateTime":"garbage"},"end":{}}]}`},
		}
		a := newCalendarApp(t, g, time.Date(2026, 12, 30, 15, 0, 0, 0, singapore))
		w := doRequest(t, a, http.MethodGet, "/calendar/week", "")
		if w.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502; body: %s", w.Code, w.Body.String())
		}
	})
}
