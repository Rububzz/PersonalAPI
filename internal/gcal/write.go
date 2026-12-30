package gcal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"
)

var ErrNotOurs = errors.New("gcal: event has no personalapi_block_id; refusing to change it")

type EventInput struct {
	Summary    string
	Start, End time.Time
	BlockID    string
}

func (c *Client) do(ctx context.Context, method, u, ifMatch string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var body struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return &APIError{
			StatusCode: resp.StatusCode,
			Message:    body.Error.Message,
		}
	}

	if out != nil && resp.StatusCode != http.StatusNoContent {
		err = json.NewDecoder(resp.Body).Decode(out)
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) EnsureCalendar(ctx context.Context, name string) (string, error) {
	var calendars struct {
		Items []struct {
			ID   string `json:"id"`
			Name string `json:"summary"`
		} `json:"items"`
	}
	err := c.get(ctx, c.baseURL+"/users/me/calendarList", nil, &calendars)
	if err != nil {
		return "", err
	}
	for _, cal := range calendars.Items {
		if cal.Name == name {
			return cal.ID, nil
		}
	}

	var newCal struct {
		ID string `json:"id"`
	}
	err = c.do(ctx, http.MethodPost, c.baseURL+"/calendars", "", map[string]string{"summary": name}, &newCal)
	if err != nil {
		return "", err
	}
	return newCal.ID, nil
}

func (c *Client) CreateEvent(ctx context.Context, calendarID string, in EventInput) (Event, error) {
	if in.BlockID == "" {
		return Event{}, errors.New("gcal: event input must have a block ID")
	}
	var out apiEvent
	body := map[string]any{
		"summary": in.Summary,
		"start": map[string]string{
			"dateTime": in.Start.Format(time.RFC3339),
		},
		"end": map[string]string{
			"dateTime": in.End.Format(time.RFC3339),
		},
		"reminders": map[string]any{
			"useDefault": false,
			"overrides": []map[string]any{
				{"method": "popup", "minutes": 10},
			},
		},
		"extendedProperties": map[string]any{
			"private": map[string]string{
				BlockIDKey: in.BlockID,
			},
		},
	}
	err := c.do(ctx, http.MethodPost, c.baseURL+"/calendars/"+url.PathEscape(calendarID)+"/events", "", body, &out)
	if err != nil {
		return Event{}, err
	}
	return out.toEvent(calendarID, in.Start.Location())
}

func (c *Client) UpdateEvent(ctx context.Context, ev Event, in EventInput) (Event, error) {
	if ev.BlockID == "" {
		return Event{}, ErrNotOurs
	}
	var out apiEvent
	body := map[string]any{
		"summary": in.Summary,
		"start": map[string]string{
			"dateTime": in.Start.Format(time.RFC3339),
		},
		"end": map[string]string{
			"dateTime": in.End.Format(time.RFC3339),
		},
	}
	err := c.do(ctx, http.MethodPatch, c.baseURL+"/calendars/"+url.PathEscape(ev.CalendarID)+"/events/"+ev.ID, ev.ETag, body, &out)
	if err != nil {
		return Event{}, err
	}
	return out.toEvent(ev.CalendarID, in.Start.Location())
}

func (c *Client) DeleteEvent(ctx context.Context, ev Event) error {
	if ev.BlockID == "" {
		return ErrNotOurs
	}
	return c.do(ctx, http.MethodDelete, c.baseURL+"/calendars/"+url.PathEscape(ev.CalendarID)+"/events/"+ev.ID, ev.ETag, nil, nil)
}
