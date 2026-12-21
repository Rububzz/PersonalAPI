package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

type chatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type tool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Tools    []tool        `json:"tools,omitempty"`
}

type chatResponse struct {
	ID      string `json:"id"`
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
}

var errRateLimited = errors.New("llm: Rate limit exceeded")

type llm struct {
	baseURL, apiKey, model string
	client                 *http.Client
}

func (l *llm) chat(ctx context.Context, messages []chatMessage, tools []tool) (chatMessage, error) {
	endpoint := l.baseURL + "/chat/completions"
	reqBody := chatRequest{
		Model:    l.model,
		Messages: messages,
		Tools:    tools,
	}
	b, err := json.Marshal(reqBody)
	if err != nil {
		return chatMessage{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return chatMessage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+l.apiKey)

	resp, err := l.client.Do(req)
	if err != nil {
		return chatMessage{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return chatMessage{}, errRateLimited
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return chatMessage{}, errors.New("llm: unexpected status code " + resp.Status)
	}

	var chatResp chatResponse
	err = json.NewDecoder(resp.Body).Decode(&chatResp)
	if err != nil {
		return chatMessage{}, err
	}
	if len(chatResp.Choices) == 0 {
		return chatMessage{}, errors.New("llm: no choices returned")
	}
	return chatResp.Choices[0].Message, nil
}
