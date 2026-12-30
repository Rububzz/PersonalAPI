package main

import (
	"net/http"
	"slices"
	"time"

	"github.com/Rububzz/Personal-API/internal/gcal"
)

func weekBounds(now time.Time) (start, end time.Time) {
	weekday := now.Weekday()
	back := int(weekday) - 1
	if back < 0 {
		back = 6
	}
	y, m, d := now.Date()
	start = time.Date(y, m, d-back, 0, 0, 0, 0, now.Location())
	end = start.AddDate(0, 0, 7)
	return start, end
}

func (a *app) handleCalendar(w http.ResponseWriter, r *http.Request) {
	if a.cal == nil {
		writeError(w, http.StatusServiceUnavailable, "calendar client not configured")
		return
	}
	calendars, err := a.cal.ListCalendars(r.Context())
	if err != nil {
		a.logger.Error("failed to list calendars", "error", err)
		writeError(w, http.StatusBadGateway, "internal server error")
		return
	}
	events := []gcal.Event{}
	start, end := weekBounds(a.now())
	for i := range calendars {
		if calendars[i].Selected {
			evs, err := a.cal.ListEvents(r.Context(), calendars[i].ID, start, end)
			if err != nil {
				a.logger.Error("failed to list events", "error", err)
				writeError(w, http.StatusBadGateway, "internal server error")
				return
			}
			events = append(events, evs...)
		}
	}
	slices.SortFunc(events, func(a, b gcal.Event) int {
		return a.Start.Compare(b.Start)
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"week_start": start,
		"week_end":   end,
		"events":     events,
	})
}
