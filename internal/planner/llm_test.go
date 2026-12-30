package planner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeGroq starts a server that answers /chat/completions with status and body,
// and counts the requests it gets. check (if not nil) looks at each request.
func fakeGroq(t *testing.T, status int, body string, check func(t *testing.T, r *http.Request)) (*LLM, *int) {
	t.Helper()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if check != nil {
			check(t, r)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return NewLLM(srv.URL, "test-key", "test-model", &http.Client{Timeout: 5 * time.Second}), &hits
}

// reply wraps content the way Groq does: choices[0].message.content.
func reply(content string) string {
	b, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}}},
	})
	return string(b)
}

var testSchema = map[string]any{"type": "object", "additionalProperties": false}

func TestCompleteRequest(t *testing.T) {
	l, hits := fakeGroq(t, 200, reply(`{"blocks": []}`), func(t *testing.T, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" {
			t.Errorf("got %s %s, want POST /chat/completions", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q, want \"Bearer test-key\"", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}
		// Decode into a map so the test checks the JSON names, not your Go names.
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("request body is not JSON: %v", err)
		}
		if body["model"] != "test-model" {
			t.Errorf("model = %v, want test-model", body["model"])
		}
		msgs, _ := body["messages"].([]any)
		if len(msgs) != 2 {
			t.Fatalf("messages = %v, want the 2 messages passed in", body["messages"])
		}
		first, _ := msgs[0].(map[string]any)
		if first["role"] != "system" || first["content"] != "rules" {
			t.Errorf("messages[0] = %v, want role system, content rules", first)
		}
		rf, _ := body["response_format"].(map[string]any)
		if rf["type"] != "json_schema" {
			t.Fatalf("response_format.type = %v, want json_schema (body: %v)", rf["type"], body)
		}
		js, _ := rf["json_schema"].(map[string]any)
		if js["name"] != "week_plan" {
			t.Errorf("json_schema.name = %v, want week_plan", js["name"])
		}
		if js["strict"] != true {
			t.Errorf("json_schema.strict = %v, want true", js["strict"])
		}
		schema, _ := js["schema"].(map[string]any)
		if schema["type"] != "object" || schema["additionalProperties"] != false {
			t.Errorf("json_schema.schema = %v, want the schema passed in", js["schema"])
		}
	})
	msgs := []Message{{Role: "system", Content: "rules"}, {Role: "user", Content: "plan it"}}
	got, err := l.Complete(context.Background(), msgs, testSchema)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if got != `{"blocks": []}` {
		t.Errorf("Complete = %q, want the message content", got)
	}
	if *hits != 1 {
		t.Errorf("server got %d requests, want 1", *hits)
	}
}

func TestCompleteErrors(t *testing.T) {
	msgs := []Message{{Role: "user", Content: "hi"}}

	t.Run("429 is ErrRateLimited", func(t *testing.T) {
		l, _ := fakeGroq(t, 429, `{"error": {"message": "Rate limit reached"}}`, nil)
		_, err := l.Complete(context.Background(), msgs, testSchema)
		if !errors.Is(err, ErrRateLimited) {
			t.Errorf("err = %v, want ErrRateLimited", err)
		}
	})
	t.Run("400 says the status and Groq's message", func(t *testing.T) {
		l, _ := fakeGroq(t, 400, `{"error": {"message": "json_schema is invalid", "type": "invalid_request_error"}}`, nil)
		_, err := l.Complete(context.Background(), msgs, testSchema)
		if err == nil || errors.Is(err, ErrRateLimited) {
			t.Fatalf("err = %v, want a non-rate-limit error", err)
		}
		for _, want := range []string{"400", "json_schema is invalid"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q should mention %q", err, want)
			}
		}
	})
	t.Run("500 with a non-JSON body is still an error", func(t *testing.T) {
		l, _ := fakeGroq(t, 500, `upstream broke`, nil)
		if _, err := l.Complete(context.Background(), msgs, testSchema); err == nil || !strings.Contains(err.Error(), "500") {
			t.Errorf("err = %v, want an error that mentions 500", err)
		}
	})
	t.Run("no choices", func(t *testing.T) {
		l, _ := fakeGroq(t, 200, `{"choices": []}`, nil)
		if _, err := l.Complete(context.Background(), msgs, testSchema); err == nil {
			t.Error("want an error when Groq returns no choices")
		}
	})
	t.Run("200 with a broken body", func(t *testing.T) {
		l, _ := fakeGroq(t, 200, `{"choices": [`, nil)
		if _, err := l.Complete(context.Background(), msgs, testSchema); err == nil {
			t.Error("want an error when the response isn't JSON")
		}
	})
	t.Run("uses the ctx it is given", func(t *testing.T) {
		l, hits := fakeGroq(t, 200, reply("{}"), nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // already cancelled: the request must not go out
		if _, err := l.Complete(ctx, msgs, testSchema); err == nil {
			t.Error("want an error with a cancelled ctx")
		}
		if *hits != 0 {
			t.Errorf("server got %d requests with a cancelled ctx, want 0", *hits)
		}
	})
}
