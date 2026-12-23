package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// failingLLM is a model whose every call returns the given status.
func failingLLM(t *testing.T, status int) *llm {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return &llm{baseURL: srv.URL, apiKey: "gsk_secret_for_test", model: "m", client: &http.Client{Timeout: time.Second}}
}

func TestHandleMessageSlashCommandsSkipTheLLM(t *testing.T) {
	model, script := newScriptedLLM(t) // empty script: any LLM call fails the test
	api := newFakeAPI(t)               // from commands_test.go: book 1 at page 40 of 400

	got := handleMessage(context.Background(), api, model, quietLogger(), "/progress 1", time.Time{})
	if got != "book 1: page 40 of 400 (10.0%), reading" {
		t.Errorf("reply = %q, want the normal /progress reply", got)
	}
	if script.count() != 0 {
		t.Errorf("LLM was called %d times for a slash command, want 0", script.count())
	}
}

func TestHandleMessageNoModel(t *testing.T) {
	api := newFakeAPI(t)
	if got := handleMessage(context.Background(), api, nil, quietLogger(), "how far am I in Dune?", time.Time{}); got != helpText {
		t.Errorf("with AI off, plain text got %q, want the help line", got)
	}
	if got := handleMessage(context.Background(), api, nil, quietLogger(), "/progress 1", time.Time{}); !strings.HasPrefix(got, "book 1:") {
		t.Errorf("with AI off, /progress got %q, want the normal reply", got)
	}
}

func TestHandleMessagePlainTextGoesToLLM(t *testing.T) {
	model, script := newScriptedLLM(t,
		callReply("call_1", "get_progress", `{"book_id":1}`),
		textReply2("You're on page 40 of 412 in Dune."),
	)
	api, _ := newBooksAPI(t) // from agent_test.go
	got := handleMessage(context.Background(), api, model, quietLogger(), "how far am I in Dune?", time.Time{})
	if got != "You're on page 40 of 412 in Dune." {
		t.Errorf("reply = %q, want the model's answer", got)
	}
	if script.count() != 2 {
		t.Errorf("LLM requests = %d, want 2", script.count())
	}
}

func TestHandleMessageLLMFailures(t *testing.T) {
	loop := callReply("call_x", "list_books", `{}`)
	tests := []struct {
		name  string
		model func(t *testing.T) *llm
		want  string
	}{
		{"rate limited", func(t *testing.T) *llm { return failingLLM(t, http.StatusTooManyRequests) }, rateLimitedText},
		{"server error", func(t *testing.T) *llm { return failingLLM(t, http.StatusInternalServerError) }, llmFailedText},
		{"too many rounds", func(t *testing.T) *llm { m, _ := newScriptedLLM(t, loop, loop, loop); return m }, tooManyStepsText},
		{"empty answer", func(t *testing.T) *llm { m, _ := newScriptedLLM(t, textReply2("")); return m }, llmFailedText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api, _ := newBooksAPI(t)
			got := handleMessage(context.Background(), api, tt.model(t), quietLogger(), "hello there", time.Time{})
			if got != tt.want {
				t.Errorf("reply = %q, want %q", got, tt.want)
			}
		})
	}
}

// Unexpected LLM failures are logged (so you can debug them), without the key.
func TestHandleMessageLogsLLMErrors(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	api, _ := newBooksAPI(t)

	handleMessage(context.Background(), api, failingLLM(t, http.StatusInternalServerError), logger, "hello there", time.Time{})

	out := buf.String()
	if !strings.Contains(out, "level=ERROR") {
		t.Errorf("nothing logged at ERROR level; log was: %q", out)
	}
	if !strings.Contains(out, "500") {
		t.Errorf("log should include the real error (status 500); log was: %q", out)
	}
	if strings.Contains(out, "gsk_secret_for_test") {
		t.Errorf("log leaks the API key: %q", out)
	}
}
