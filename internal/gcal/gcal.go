package gcal

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const DefaultBaseURL = "https://www.googleapis.com/calendar/v3"

type Client struct {
	httpClient *http.Client
	baseURL    string
}

type Calendar struct {
	ID, Summary       string
	Primary, Selected bool
}

type Event struct {
	ID         string    `json:"id"`
	CalendarID string    `json:"calendar_id"`
	Summary    string    `json:"summary"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	AllDay     bool      `json:"all_day"`
}

type APIError struct {
	StatusCode int
	Message    string
}

func New(httpClient *http.Client, baseURL string) *Client {
	return &Client{
		httpClient: httpClient,
		baseURL:    baseURL,
	}
}

func (e *APIError) Error() string {
	return fmt.Sprintf("api: %d %s", e.StatusCode, e.Message)
}

func (c *Client) ListCalendars(ctx context.Context) ([]Calendar, error) {
	var pages struct {
		Items []Calendar `json:"items"`
	}
	err := c.get(ctx, c.baseURL+"/users/me/calendarList", nil, &pages)
	if err != nil {
		return nil, err
	}
	return pages.Items, nil
}

func (c *Client) ListEvents(ctx context.Context, calendarID string, from, to time.Time) ([]Event, error) {
	results := []Event{}
	pageToken := ""
	for {
		var events struct {
			Items []struct {
				ID      string `json:"id"`
				Summary string `json:"summary"`
				Start   struct {
					Date     string `json:"date"`
					DateTime string `json:"dateTime"`
				} `json:"start"`
				End struct {
					Date     string `json:"date"`
					DateTime string `json:"dateTime"`
				} `json:"end"`
			} `json:"items"`
			NextPageToken string `json:"nextPageToken"`
		}
		q := url.Values{}
		q.Set("timeMin", from.Format(time.RFC3339))
		q.Set("timeMax", to.Format(time.RFC3339))
		q.Set("singleEvents", "true")
		q.Set("orderBy", "startTime")
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		err := c.get(ctx, c.baseURL+"/calendars/"+url.PathEscape(calendarID)+"/events", q, &events)
		if err != nil {
			return nil, err
		}
		for _, item := range events.Items {
			start, allDay, err := parseEventTime(item.Start.Date, item.Start.DateTime, from.Location())
			if err != nil {
				return nil, fmt.Errorf("parse start time for event %s: %w", item.ID, err)
			}
			end, _, err := parseEventTime(item.End.Date, item.End.DateTime, from.Location())
			if err != nil {
				return nil, fmt.Errorf("parse end time for event %s: %w", item.ID, err)
			}
			results = append(results, Event{
				ID:         item.ID,
				CalendarID: calendarID,
				Summary:    item.Summary,
				Start:      start,
				End:        end,
				AllDay:     allDay,
			})
		}
		if events.NextPageToken == "" {
			break
		}
		pageToken = events.NextPageToken
	}
	return results, nil
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	u := path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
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

	err = json.NewDecoder(resp.Body).Decode(out)
	if err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func parseEventTime(date, dateTime string, loc *time.Location) (time.Time, bool, error) {
	if dateTime != "" {
		t, err := time.Parse(time.RFC3339, dateTime)
		return t, false, err
	}
	if date != "" {
		t, err := time.ParseInLocation("2006-01-02", date, loc)
		return t, true, err
	}
	return time.Time{}, false, fmt.Errorf("no date or dateTime")
}
