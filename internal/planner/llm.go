package planner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

type LLM struct {
	baseURL, apiKey, model string
	client                 *http.Client
}

// request         { model, messages, response_format }
// response_format { type: "json_schema", json_schema }
// json_schema     { name: "week_plan", strict: true, schema }    ← schema is the map[string]any you're given

type request struct {
	Model          string          `json:"model"`
	Messages       []Message       `json:"messages"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type responseFormat struct {
	Type       string     `json:"type"`
	JSONSchema JSONSchema `json:"json_schema"`
}

type JSONSchema struct {
	Name   string         `json:"name"`
	Strict bool           `json:"strict"`
	Schema map[string]any `json:"schema"`
}

var ErrRateLimited error = errors.New("llm: rate limited")
var ErrPromptTooLarge error = errors.New("planner: prompt too large")

func NewLLM(baseURL, apiKey, model string, httpClient *http.Client) *LLM {
	return &LLM{
		baseURL: baseURL,
		apiKey:  apiKey,
		model:   model,
		client:  httpClient,
	}
}

func (l *LLM) Complete(ctx context.Context, msgs []Message, schema map[string]any) (string, error) {
	endpoint := l.baseURL + "/chat/completions"
	reqBody := request{
		Model:    l.model,
		Messages: msgs,
		ResponseFormat: &responseFormat{
			Type: "json_schema",
			JSONSchema: JSONSchema{
				Name:   "week_plan",
				Strict: true,
				Schema: schema,
			},
		},
	}
	b, err := json.Marshal(reqBody)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+l.apiKey)

	resp, err := l.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return "", ErrRateLimited
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var body struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return "", fmt.Errorf("llm: status %d: %s", resp.StatusCode, body.Error.Message)
	}

	var chatResp struct {
		ID      string `json:"id"`
		Choices []struct {
			Message Message `json:"message"`
		} `json:"choices"`
	}
	err = json.NewDecoder(resp.Body).Decode(&chatResp)
	if len(chatResp.Choices) == 0 {
		return "", errors.New("llm: no choices returned")
	}
	return chatResp.Choices[0].Message.Content, nil
}
