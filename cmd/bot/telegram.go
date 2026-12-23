package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type config struct {
	TelegramToken  string
	AllowedUserID  string
	TelegramAPIURL string
	APIURL         string
	LLMBaseURL     string
	LLMAPIKey      string
	LLMModel       string
}

type update struct {
	UpdateID int      `json:"update_id"`
	Message  *message `json:"message"`
}

type message struct {
	Text string `json:"text"`
	From struct {
		ID int64 `json:"id"`
	} `json:"from"`
	Chat struct {
		ID int64 `json:"id"`
	} `json:"chat"`
	Date int64 `json:"date"`
}

type telegram struct {
	baseURL string
	token   string
	client  *http.Client
}

func messageTime(date int64, now time.Time) time.Time {
	if date == 0 {
		return now
	}
	sent := time.Unix(date, 0)
	if sent.After(now.Add(1 * time.Minute)) {
		return now
	}
	return sent
}

func (t *telegram) getUpdates(ctx context.Context, offset int) ([]update, error) {
	values := url.Values{}
	values.Set("offset", strconv.Itoa(offset))
	values.Set("timeout", "30")
	endpoint := fmt.Sprintf("%s/bot%s/getUpdates?%s", t.baseURL, t.token, values.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("create request failure")
	}

	resp, err := t.client.Do(req)
	if err != nil {
		return nil, errors.New("do request failure")
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("telegram API returned status code %d", resp.StatusCode)
	}
	var result struct {
		Ok     bool     `json:"ok"`
		Result []update `json:"result"`
	}

	err = json.NewDecoder(resp.Body).Decode(&result)
	if err != nil {
		return nil, fmt.Errorf("decode response body failed: %w", err)
	}
	if !result.Ok {
		return nil, fmt.Errorf("telegram API returned not ok")
	}
	return result.Result, nil
}

func (t *telegram) sendMessage(ctx context.Context, chatID int64, text string) error {
	values := url.Values{}
	values.Set("chat_id", strconv.FormatInt(chatID, 10))
	values.Set("text", text)
	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", t.baseURL, t.token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return errors.New("create request failure")
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := t.client.Do(req)
	if err != nil {
		return errors.New("do request failure")
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("telegram API returned status code %d", resp.StatusCode)
	}
	return nil
}
