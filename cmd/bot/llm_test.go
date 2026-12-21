package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testLLMKey = "gsk_test_key_123"

// newFakeLLM starts a fake OpenAI-compatible server and returns an llm
// client pointed at it.
func newFakeLLM(t *testing.T, handler http.HandlerFunc) *llm {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &llm{
		baseURL: srv.URL,
		apiKey:  testLLMKey,
		model:   "test-model",
		client:  &http.Client{Timeout: 2 * time.Second},
	}
}

// logSessionTool builds the kind of tool declaration 12b will send.
func logSessionTool() tool {
	var tl tool
	tl.Type = "function"
	tl.Function.Name = "log_session"
	tl.Function.Description = "Log a reading session."
	tl.Function.Parameters = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"book_id":  map[string]any{"type": "integer"},
			"end_page": map[string]any{"type": "integer"},
		},
		"required": []string{"book_id", "end_page"},
	}
	return tl
}

// A plain text reply, shaped like the real one Groq sent (extra fields
// such as reasoning and usage must simply be ignored).
const textReply = `{"id":"chatcmpl-1","object":"chat.completion","model":"test-model",
 "choices":[{"index":0,"message":{"role":"assistant","content":"Hey there, buddy!","reasoning":"thinking..."},"finish_reason":"stop"}],
 "usage":{"total_tokens":160},"x_groq":{"id":"req_1"}}`

func TestChatSendsRequest(t *testing.T) {
	model := newFakeLLM(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" {
			t.Errorf("got %s %s, want POST /chat/completions", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testLLMKey {
			t.Errorf("Authorization = %q, want %q", got, "Bearer "+testLLMKey)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}

		raw, _ := io.ReadAll(r.Body)
		// omitempty: a plain user message must not carry tool fields.
		if strings.Contains(string(raw), "tool_call_id") || strings.Contains(string(raw), "tool_calls") {
			t.Errorf("request has empty tool fields, check omitempty: %s", raw)
		}

		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
			Tools []struct {
				Type     string `json:"type"`
				Function struct {
					Name       string         `json:"name"`
					Parameters map[string]any `json:"parameters"`
				} `json:"function"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("request body is not JSON: %v", err)
		}
		if body.Model != "test-model" {
			t.Errorf("model = %q, want test-model", body.Model)
		}
		if len(body.Messages) != 2 || body.Messages[0].Role != "system" ||
			body.Messages[1].Role != "user" || body.Messages[1].Content != "Say hi" {
			t.Errorf("messages = %+v, want [system, user \"Say hi\"]", body.Messages)
		}
		if len(body.Tools) != 1 || body.Tools[0].Type != "function" ||
			body.Tools[0].Function.Name != "log_session" ||
			body.Tools[0].Function.Parameters["required"] == nil {
			t.Errorf("tools = %+v, want one function tool log_session with parameters.required", body.Tools)
		}
		w.Write([]byte(textReply))
	})

	msgs := []chatMessage{
		{Role: "system", Content: "You track reading."},
		{Role: "user", Content: "Say hi"},
	}
	got, err := model.chat(context.Background(), msgs, []tool{logSessionTool()})
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if got.Role != "assistant" || got.Content != "Hey there, buddy!" || len(got.ToolCalls) != 0 {
		t.Errorf("reply = %+v, want assistant text with no tool calls", got)
	}
}

func TestChatNoToolsOmitted(t *testing.T) {
	model := newFakeLLM(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), `"tools"`) {
			t.Errorf("tools sent although none were given (omitempty): %s", raw)
		}
		w.Write([]byte(textReply))
	})
	if _, err := model.chat(context.Background(), []chatMessage{{Role: "user", Content: "hi"}}, nil); err != nil {
		t.Fatalf("chat: %v", err)
	}
}

func TestChatToolCallReply(t *testing.T) {
	model := newFakeLLM(t, func(w http.ResponseWriter, r *http.Request) {
		// content is null and arguments is a JSON string, as in the real API.
		w.Write([]byte(`{"choices":[{"index":0,"finish_reason":"tool_calls","message":{
			"role":"assistant","content":null,
			"tool_calls":[{"id":"call_abc","type":"function",
				"function":{"name":"log_session","arguments":"{\"book_id\":1,\"end_page\":150}"}}]}}]}`))
	})

	got, err := model.chat(context.Background(), []chatMessage{{Role: "user", Content: "I read Dune to 150"}}, []tool{logSessionTool()})
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if got.Content != "" {
		t.Errorf("Content = %q, want empty (null)", got.Content)
	}
	if len(got.ToolCalls) != 1 {
		t.Fatalf("got %d tool calls, want 1", len(got.ToolCalls))
	}
	call := got.ToolCalls[0]
	if call.ID != "call_abc" || call.Type != "function" || call.Function.Name != "log_session" {
		t.Errorf("call = %+v, want id call_abc, type function, name log_session", call)
	}
	// Arguments stays a string; decoding it is the second step (12b).
	var args struct {
		BookID  int `json:"book_id"`
		EndPage int `json:"end_page"`
	}
	if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil || args.BookID != 1 || args.EndPage != 150 {
		t.Errorf("arguments %q decode to %+v (err %v), want book 1 page 150", call.Function.Arguments, args, err)
	}
}

// Round 2 of the loop: the assistant's tool call and our tool result go
// back to the server exactly in the shape it expects.
func TestChatSendsToolResult(t *testing.T) {
	model := newFakeLLM(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []map[string]any `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(body.Messages) != 3 {
			t.Fatalf("got %d messages, want 3", len(body.Messages))
		}
		asst, toolMsg := body.Messages[1], body.Messages[2]
		calls, _ := asst["tool_calls"].([]any)
		if asst["role"] != "assistant" || len(calls) != 1 {
			t.Errorf("assistant message = %v, want role assistant with 1 tool call", asst)
		} else {
			fn, _ := calls[0].(map[string]any)["function"].(map[string]any)
			if fn["name"] != "list_books" || fn["arguments"] != "{}" {
				t.Errorf("tool call function = %v, want list_books with arguments \"{}\"", fn)
			}
		}
		if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "call_1" || toolMsg["content"] != `[{"book_id":1}]` {
			t.Errorf("tool message = %v, want role tool, tool_call_id call_1, content as a string", toolMsg)
		}
		w.Write([]byte(textReply))
	})

	var call toolCall
	call.ID, call.Type = "call_1", "function"
	call.Function.Name, call.Function.Arguments = "list_books", "{}"
	msgs := []chatMessage{
		{Role: "user", Content: "what am I reading?"},
		{Role: "assistant", ToolCalls: []toolCall{call}},
		{Role: "tool", ToolCallID: "call_1", Content: `[{"book_id":1}]`},
	}
	if _, err := model.chat(context.Background(), msgs, nil); err != nil {
		t.Fatalf("chat: %v", err)
	}
}

func TestChatErrors(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		rateLimited bool
	}{
		{"rate limited", http.StatusTooManyRequests, `{"error":{"message":"Rate limit reached"}}`, true},
		{"bad key", http.StatusUnauthorized, `{"error":{"message":"Invalid API Key"}}`, false},
		{"server error", http.StatusInternalServerError, `oops`, false},
		{"no choices", http.StatusOK, `{"choices":[]}`, false},
		{"not json", http.StatusOK, `<html>bad gateway</html>`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := newFakeLLM(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				w.Write([]byte(tt.body))
			})
			got, err := model.chat(context.Background(), []chatMessage{{Role: "user", Content: "hi"}}, nil)
			if err == nil {
				t.Fatalf("want error, got nil (reply %+v)", got)
			}
			if errors.Is(err, errRateLimited) != tt.rateLimited {
				t.Errorf("errors.Is(err, errRateLimited) = %v, want %v (err: %v)", !tt.rateLimited, tt.rateLimited, err)
			}
			if strings.Contains(err.Error(), testLLMKey) {
				t.Errorf("error leaks the API key: %v", err)
			}
		})
	}
}

func TestChatStatusInError(t *testing.T) {
	model := newFakeLLM(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	_, err := model.chat(context.Background(), []chatMessage{{Role: "user", Content: "hi"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Errorf("err = %v, want an error mentioning 502", err)
	}
}

func TestChatStopsOnCancel(t *testing.T) {
	release := make(chan struct{})
	model := newFakeLLM(t, func(w http.ResponseWriter, r *http.Request) {
		select { // a slow model
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := model.chat(ctx, []chatMessage{{Role: "user", Content: "hi"}}, nil); err == nil {
		t.Fatal("want error after cancel, got nil")
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("chat took %v after cancel, want it to return quickly", took)
	}
}
