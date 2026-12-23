package apiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type Client struct {
	baseURL string
	client  *http.Client
}

type BkProgress struct {
	BookID          int     `json:"book_id"`
	Sessions        int     `json:"sessions"`
	PagesRead       int     `json:"pages_read"`
	CurrentPage     int     `json:"current_page"`
	LastReadAt      *string `json:"last_read_at"`
	Status          string  `json:"status"`
	TotalPages      int     `json:"total_pages"`
	PercentComplete float64 `json:"percent_complete"`
}

type Session struct {
	SessionID int    `json:"session_id"`
	BookID    int    `json:"book_id"`
	StartPage int    `json:"start_page"`
	EndPage   int    `json:"end_page"`
	ReadAt    string `json:"read_at"`
	PagesRead int    `json:"pages_read"`
}

type Book struct {
	BookID     int    `json:"book_id"`
	Title      string `json:"title"`
	Author     string `json:"author"`
	Edition    int    `json:"edition"`
	TotalPages int    `json:"total_pages"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at"`
}

type APIError struct {
	StatusCode int
	Message    string            `json:"error"`
	Fields     map[string]string `json:"fields"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("api: %d %s", e.StatusCode, e.Message)
}

func New(baseURL string) *Client {
	return &Client{
		baseURL: baseURL,
		client:  &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("marshal request body failed: %w", err)
		}
		body = bytes.NewReader(b)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("build request failed: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(request)
	if err != nil {
		return fmt.Errorf("do request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr APIError
		apiErr.StatusCode = resp.StatusCode
		err = json.NewDecoder(resp.Body).Decode(&apiErr)
		if err != nil {
			apiErr.Message = http.StatusText(resp.StatusCode)
		}
		return &apiErr
	}
	err = json.NewDecoder(resp.Body).Decode(out)
	if err != nil {
		return fmt.Errorf("decode response body failed: %w", err)
	}
	return nil
}

func (c *Client) Progress(ctx context.Context, bookID int) (BkProgress, error) {
	var progress BkProgress
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("/books/%d/progress", bookID), nil, &progress)
	if err != nil {
		return BkProgress{}, err
	}
	return progress, nil
}

func (c *Client) LogSession(ctx context.Context, bookID, endPage int, readAt time.Time) (Session, error) {
	var sess Session
	body := map[string]any{"end_page": endPage}
	if !readAt.IsZero() {
		body["read_at"] = readAt.UTC().Format(time.RFC3339)
	}
	err := c.do(ctx, http.MethodPost, fmt.Sprintf("/books/%d/sessions", bookID), body, &sess)
	if err != nil {
		return Session{}, err
	}
	return sess, nil
}

func (c *Client) ListBooks(ctx context.Context) ([]Book, error) {
	var books []Book
	err := c.do(ctx, http.MethodGet, "/books", nil, &books)
	if err != nil {
		return nil, err
	}
	return books, nil
}

func (c *Client) CreateBook(ctx context.Context, title, author string, edition, totalPages int) (Book, error) {
	var book Book
	err := c.do(ctx, http.MethodPost, "/books", map[string]any{
		"title":       title,
		"author":      author,
		"edition":     edition,
		"total_pages": totalPages,
	}, &book)
	if err != nil {
		return Book{}, err
	}
	return book, nil
}
