package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Rububzz/Personal-API/internal/apiclient"
)

// --- fakes ---

// scriptedLLM is a fake model that plays a fixed script: the n-th request
// gets the n-th reply (raw JSON of one assistant message). It records every
// request so tests can check what the loop sent back.
type scriptedLLM struct {
	mu       sync.Mutex
	replies  []string
	requests []chatRequest
}

func newScriptedLLM(t *testing.T, replies ...string) (*llm, *scriptedLLM) {
	t.Helper()
	s := &scriptedLLM{replies: replies}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("fake LLM: bad request body: %v", err)
		}
		s.mu.Lock()
		s.requests = append(s.requests, req)
		n := len(s.requests)
		s.mu.Unlock()
		if n > len(s.replies) {
			t.Errorf("fake LLM: got request %d but the script has only %d replies", n, len(s.replies))
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Write([]byte(`{"choices":[{"index":0,"message":` + s.replies[n-1] + `}]}`))
	}))
	t.Cleanup(srv.Close)
	return &llm{baseURL: srv.URL, apiKey: "test", model: "test-model", client: &http.Client{Timeout: 2 * time.Second}}, s
}

func (s *scriptedLLM) request(t *testing.T, i int) chatRequest {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.requests) {
		t.Fatalf("wanted request %d, but only %d were made", i+1, len(s.requests))
	}
	return s.requests[i]
}

func (s *scriptedLLM) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

// Script helpers: a reply asking for one tool, and a final text reply.
func callReply(id, name, args string) string {
	argsJSON, _ := json.Marshal(args) // arguments is a JSON string inside JSON
	return `{"role":"assistant","content":null,"tool_calls":[{"id":"` + id +
		`","type":"function","function":{"name":"` + name + `","arguments":` + string(argsJSON) + `}}]}`
}

func textReply2(text string) string {
	b, _ := json.Marshal(text)
	return `{"role":"assistant","content":` + string(b) + `}`
}

// booksAPI is a fake reading API: book 1 is Dune (40 of 412 pages read),
// everything else is a 404. POST /books works like the real one (see fakeCreateBook). It counts session POSTs so tests can check
// that invalid arguments never reach the API.
type booksAPI struct {
	mu         sync.Mutex
	posts      int
	lastBody   map[string]any
	lastCreate map[string]any // body of the last POST /books
	callCount  int
}

func newBooksAPI(t *testing.T) (*apiclient.Client, *booksAPI) {
	t.Helper()
	b := &booksAPI{}
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	count := func() { b.mu.Lock(); b.callCount++; b.mu.Unlock() }
	notFound := map[string]string{"error": "book not found"}

	mux.HandleFunc("GET /books", func(w http.ResponseWriter, r *http.Request) {
		count()
		write(w, http.StatusOK, []map[string]any{
			{"book_id": 1, "title": "Dune", "author": "Frank Herbert", "edition": 1, "total_pages": 412,
				"status": "reading", "created_at": "2026-12-01T10:00:00Z"},
		})
	})
	mux.HandleFunc("GET /books/{id}/progress", func(w http.ResponseWriter, r *http.Request) {
		count()
		if r.PathValue("id") != "1" {
			write(w, http.StatusNotFound, notFound)
			return
		}
		write(w, http.StatusOK, map[string]any{"book_id": 1, "sessions": 1, "pages_read": 40, "current_page": 40,
			"last_read_at": "2026-12-20T10:00:00Z", "status": "reading", "total_pages": 412, "percent_complete": 9.7})
	})
	mux.HandleFunc("POST /books/{id}/sessions", func(w http.ResponseWriter, r *http.Request) {
		count()
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		b.mu.Lock()
		b.posts++
		b.lastBody = body
		b.mu.Unlock()
		if r.PathValue("id") != "1" {
			write(w, http.StatusNotFound, notFound)
			return
		}
		end, _ := body["end_page"].(float64)
		if end <= 40 {
			write(w, http.StatusBadRequest, map[string]any{"error": "validation failed",
				"fields": map[string]string{"end_page": "must be greater than or equal to start page"}})
			return
		}
		write(w, http.StatusCreated, map[string]any{"session_id": 7, "book_id": 1, "start_page": 40,
			"end_page": int(end), "read_at": "2026-12-22T10:00:00Z", "pages_read": int(end) - 40})
	})
	create := fakeCreateBook(&b.mu, &b.lastCreate)
	mux.HandleFunc("POST /books", func(w http.ResponseWriter, r *http.Request) {
		count()
		create(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return apiclient.New(srv.URL), b
}

func (b *booksAPI) calls() int { b.mu.Lock(); defer b.mu.Unlock(); return b.callCount }

// toolMessages returns the role "tool" messages of a request, in order.
func toolMessages(req chatRequest) []chatMessage {
	var out []chatMessage
	for _, m := range req.Messages {
		if m.Role == "tool" {
			out = append(out, m)
		}
	}
	return out
}

// --- tests ---

func TestBookTools(t *testing.T) {
	tools := bookTools()
	if len(tools) != 4 {
		t.Fatalf("got %d tools, want 4", len(tools))
	}
	// For each tool: every property with its JSON Schema type, and which are required.
	type spec struct {
		props    map[string]string
		required []string
	}
	want := map[string]spec{
		"list_books":   {map[string]string{}, nil},
		"get_progress": {map[string]string{"book_id": "integer"}, []string{"book_id"}},
		"log_session":  {map[string]string{"book_id": "integer", "end_page": "integer"}, []string{"book_id", "end_page"}},
		"create_book": {map[string]string{"title": "string", "author": "string", "total_pages": "integer", "edition": "integer"},
			[]string{"author", "title", "total_pages"}},
	}
	for _, tl := range tools {
		w, known := want[tl.Function.Name]
		if !known {
			t.Errorf("unexpected tool %q", tl.Function.Name)
			continue
		}
		delete(want, tl.Function.Name)
		if tl.Type != "function" {
			t.Errorf("%s: Type = %q, want function", tl.Function.Name, tl.Type)
		}
		if tl.Function.Description == "" {
			t.Errorf("%s: empty description (the model reads it to choose tools)", tl.Function.Name)
		}
		// Round-trip through JSON so []string and []any compare the same way.
		raw, _ := json.Marshal(tl.Function.Parameters)
		var p struct {
			Type       string                    `json:"type"`
			Properties map[string]map[string]any `json:"properties"`
			Required   []string                  `json:"required"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatalf("%s: parameters are not a JSON object: %v", tl.Function.Name, err)
		}
		if p.Type != "object" {
			t.Errorf("%s: parameters.type = %q, want object", tl.Function.Name, p.Type)
		}
		if len(p.Properties) != len(w.props) {
			t.Errorf("%s: properties %v, want exactly %v (parameters are the model's INPUTS; names must match the json tags runTool decodes into)",
				tl.Function.Name, keys(p.Properties), w.props)
		}
		for name, typ := range w.props {
			prop, ok := p.Properties[name]
			if !ok || prop["type"] != typ {
				t.Errorf("%s: property %q missing or not a %s: %v", tl.Function.Name, name, typ, prop)
			}
		}
		sort.Strings(p.Required) // order doesn't matter to the model
		if strings.Join(p.Required, ",") != strings.Join(w.required, ",") {
			t.Errorf("%s: required = %v, want %v", tl.Function.Name, p.Required, w.required)
		}
	}
	for name := range want {
		t.Errorf("missing tool %q", name)
	}
}

func keys(m map[string]map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestAskLLMPlainAnswer(t *testing.T) {
	model, script := newScriptedLLM(t, textReply2("Hi! Ask me about your books."))
	api, books := newBooksAPI(t)

	got, err := askLLM(context.Background(), model, api, "hello", time.Time{})
	if err != nil {
		t.Fatalf("askLLM: %v", err)
	}
	if got != "Hi! Ask me about your books." {
		t.Errorf("answer = %q", got)
	}
	req := script.request(t, 0)
	if len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[0].Content == "" ||
		req.Messages[1].Role != "user" || req.Messages[1].Content != "hello" {
		t.Errorf("first request messages = %+v, want [system prompt, user \"hello\"]", req.Messages)
	}
	if strings.Contains(strings.ToLower(req.Messages[0].Content), "pet") {
		t.Errorf("system prompt still mentions pets: %q", req.Messages[0].Content)
	}
	if len(req.Tools) != len(bookTools()) {
		t.Errorf("sent %d tools, want the %d from bookTools()", len(req.Tools), len(bookTools()))
	}
	if books.calls() != 0 {
		t.Errorf("API was called %d times for a plain answer, want 0", books.calls())
	}
}

// The full happy path: title -> list_books -> log_session -> answer.
func TestAskLLMTwoToolRounds(t *testing.T) {
	model, script := newScriptedLLM(t,
		callReply("call_1", "list_books", `{}`),
		callReply("call_2", "log_session", `{"book_id":1,"end_page":150}`),
		textReply2("Logged pages 40 to 150 of Dune."),
	)
	api, books := newBooksAPI(t)

	got, err := askLLM(context.Background(), model, api, "I read Dune up to page 150", time.Time{})
	if err != nil {
		t.Fatalf("askLLM: %v", err)
	}
	if got != "Logged pages 40 to 150 of Dune." {
		t.Errorf("answer = %q", got)
	}
	if script.count() != 3 {
		t.Fatalf("made %d LLM requests, want 3", script.count())
	}
	if books.posts != 1 || books.lastBody["end_page"] != float64(150) {
		t.Errorf("API got %d session POSTs, last body %v; want 1 with end_page 150", books.posts, books.lastBody)
	}

	// Round 2 must carry the whole history: system, user, assistant(tool_calls), tool.
	req2 := script.request(t, 1)
	if len(req2.Messages) != 4 {
		t.Fatalf("round 2 sent %d messages, want 4 (system, user, assistant, tool)", len(req2.Messages))
	}
	asst := req2.Messages[2]
	if asst.Role != "assistant" || len(asst.ToolCalls) != 1 || asst.ToolCalls[0].ID != "call_1" ||
		asst.ToolCalls[0].Function.Name != "list_books" {
		t.Errorf("round 2 message 3 = %+v, want the assistant's list_books call unchanged", asst)
	}
	tool1 := req2.Messages[3]
	if tool1.Role != "tool" || tool1.ToolCallID != "call_1" {
		t.Errorf("round 2 message 4 = %+v, want role tool with tool_call_id call_1", tool1)
	}
	var listed []apiclient.Book
	if err := json.Unmarshal([]byte(tool1.Content), &listed); err != nil || len(listed) != 1 || listed[0].Title != "Dune" {
		t.Errorf("list_books result %q should be the JSON book list with Dune (err %v)", tool1.Content, err)
	}

	// Round 3: 6 messages, the last one the session result.
	req3 := script.request(t, 2)
	if len(req3.Messages) != 6 {
		t.Fatalf("round 3 sent %d messages, want 6", len(req3.Messages))
	}
	tool2 := req3.Messages[5]
	var sess apiclient.Session
	if err := json.Unmarshal([]byte(tool2.Content), &sess); err != nil ||
		tool2.ToolCallID != "call_2" || sess.StartPage != 40 || sess.EndPage != 150 || sess.PagesRead != 110 {
		t.Errorf("log_session result = %+v (id %s, err %v), want the Session 40->150, 110 pages, id call_2",
			sess, tool2.ToolCallID, err)
	}
}

func TestAskLLMGetProgress(t *testing.T) {
	model, script := newScriptedLLM(t,
		callReply("call_1", "get_progress", `{"book_id":1}`),
		textReply2("You're on page 40 of 412."),
	)
	api, _ := newBooksAPI(t)
	if _, err := askLLM(context.Background(), model, api, "how far am I in Dune?", time.Time{}); err != nil {
		t.Fatalf("askLLM: %v", err)
	}
	var p apiclient.BkProgress
	content := toolMessages(script.request(t, 1))[0].Content
	if err := json.Unmarshal([]byte(content), &p); err != nil || p.CurrentPage != 40 || p.TotalPages != 412 {
		t.Errorf("get_progress result %q should be the progress JSON (err %v)", content, err)
	}
}

// When a tool fails, the error goes back to the model as the tool result
// and askLLM itself still succeeds.
func TestAskLLMToolErrors(t *testing.T) {
	tests := []struct {
		name        string
		tool, args  string
		wantResult  string
		wantNoCalls bool // invalid input must never reach the API
	}{
		{"unknown book", "get_progress", `{"book_id":999}`, `{"error":"book 999 not found"}`, false},
		{"log unknown book", "log_session", `{"book_id":9,"end_page":50}`, `{"error":"book 9 not found"}`, false},
		{"validation fields", "log_session", `{"book_id":1,"end_page":10}`,
			`{"error":"end_page must be greater than or equal to start page"}`, false},
		{"arguments not json", "get_progress", `{oops`, `{"error":"invalid arguments"}`, true},
		{"book id zero", "get_progress", `{"book_id":0}`, `{"error":"invalid arguments"}`, true},
		{"book id missing", "log_session", `{"end_page":50}`, `{"error":"invalid arguments"}`, true},
		{"end page negative", "log_session", `{"book_id":1,"end_page":-5}`, `{"error":"invalid arguments"}`, true},
		{"create pages zero", "create_book", `{"title":"Dune","author":"Frank Herbert","total_pages":0}`,
			`{"error":"invalid arguments"}`, true},
		{"create edition negative", "create_book", `{"title":"Dune","author":"Frank Herbert","total_pages":412,"edition":-1}`,
			`{"error":"invalid arguments"}`, true},
		{"create empty title", "create_book", `{"title":"","author":"Frank Herbert","total_pages":412}`,
			`{"error":"title must not be empty"}`, false},
		{"create duplicate", "create_book", `{"title":"Dupe","author":"Someone","total_pages":100}`,
			`{"error":"book already exists"}`, false},
		{"unknown tool", "delete_everything", `{}`, `{"error":"unknown tool"}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model, script := newScriptedLLM(t,
				callReply("call_1", tt.tool, tt.args),
				textReply2("Sorry, that didn't work."),
			)
			api, books := newBooksAPI(t)

			got, err := askLLM(context.Background(), model, api, "do something", time.Time{})
			if err != nil {
				t.Fatalf("askLLM returned %v; a tool failure must go to the model, not end the loop", err)
			}
			if got != "Sorry, that didn't work." {
				t.Errorf("answer = %q", got)
			}
			tools := toolMessages(script.request(t, 1))
			if len(tools) != 1 || tools[0].ToolCallID != "call_1" {
				t.Fatalf("round 2 tool messages = %+v, want one for call_1", tools)
			}
			if tools[0].Content != tt.wantResult {
				t.Errorf("tool result\n got: %s\nwant: %s", tools[0].Content, tt.wantResult)
			}
			if tt.wantNoCalls && books.calls() != 0 {
				t.Errorf("API was called %d times with invalid input, want 0", books.calls())
			}
		})
	}
}

func TestAskLLMAPIDown(t *testing.T) {
	model, script := newScriptedLLM(t,
		callReply("call_1", "list_books", `{}`),
		textReply2("I can't reach your reading API right now."),
	)
	api := apiclient.New("http://127.0.0.1:1") // nothing listens on port 1
	if _, err := askLLM(context.Background(), model, api, "what am I reading?", time.Time{}); err != nil {
		t.Fatalf("askLLM: %v", err)
	}
	got := toolMessages(script.request(t, 1))[0].Content
	if got != `{"error":"the API is not answering, try again later"}` {
		t.Errorf("tool result = %s", got)
	}
}

// One reply can ask for several tools; each gets its own result, in order.
func TestAskLLMSeveralCallsInOneReply(t *testing.T) {
	two := `{"role":"assistant","content":null,"tool_calls":[
		{"id":"call_a","type":"function","function":{"name":"get_progress","arguments":"{\"book_id\":1}"}},
		{"id":"call_b","type":"function","function":{"name":"get_progress","arguments":"{\"book_id\":2}"}}]}`
	model, script := newScriptedLLM(t, two, textReply2("Done."))
	api, _ := newBooksAPI(t)
	if _, err := askLLM(context.Background(), model, api, "compare book 1 and 2", time.Time{}); err != nil {
		t.Fatalf("askLLM: %v", err)
	}
	tools := toolMessages(script.request(t, 1))
	if len(tools) != 2 || tools[0].ToolCallID != "call_a" || tools[1].ToolCallID != "call_b" {
		t.Fatalf("tool messages = %+v, want call_a then call_b", tools)
	}
	if !strings.Contains(tools[0].Content, `"current_page":40`) || tools[1].Content != `{"error":"book 2 not found"}` {
		t.Errorf("results = %s / %s, want progress for 1 and not-found for 2", tools[0].Content, tools[1].Content)
	}
}

func TestAskLLMTooManyRounds(t *testing.T) {
	loop := callReply("call_x", "list_books", `{}`)
	model, script := newScriptedLLM(t, loop, loop, loop, loop, loop)
	api, _ := newBooksAPI(t)

	got, err := askLLM(context.Background(), model, api, "keep going", time.Time{})
	if !errors.Is(err, errTooManyRounds) {
		t.Fatalf("err = %v (answer %q), want errTooManyRounds", err, got)
	}
	if script.count() != 3 {
		t.Errorf("made %d LLM requests, want exactly 3 (max rounds)", script.count())
	}
}

func TestAskLLMRateLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)
	model := &llm{baseURL: srv.URL, apiKey: "test", model: "m", client: &http.Client{Timeout: time.Second}}
	api, _ := newBooksAPI(t)

	_, err := askLLM(context.Background(), model, api, "hi", time.Time{})
	if !errors.Is(err, errRateLimited) {
		t.Errorf("err = %v, want errRateLimited (12c turns it into a friendly reply)", err)
	}
}
