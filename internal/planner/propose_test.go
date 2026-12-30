package planner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestPropose(t *testing.T) {
	plan := `{"blocks": [{"type": "leetcode", "title": "Arrays", "start": "2026-12-30T17:00", "end": "2026-12-30T18:00", "reason": "LeetCode goal"}]}`
	l, hits := fakeGroq(t, 200, reply(plan), func(t *testing.T, r *http.Request) {
		var body struct {
			Messages []Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if len(body.Messages) != 2 || !strings.Contains(body.Messages[1].Content, "15:00-16:30 Driving") {
			t.Errorf("Propose should send BuildPrompt's messages, got %+v", body.Messages)
		}
	})
	blocks, err := Propose(context.Background(), l, testInput(), testSchema)
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	if len(blocks) != 1 || blocks[0].Title != "Arrays" || !blocks[0].Start.Equal(at(30, 17, 0)) {
		t.Errorf("blocks = %+v, want the one Arrays block at 17:00 SGT", blocks)
	}
	if blocks[0].Start.Location() != sgt {
		t.Errorf("block is in %v, want the zone of in.Now (SGT)", blocks[0].Start.Location())
	}
	if *hits != 1 {
		t.Errorf("server got %d requests, want 1", *hits)
	}
}

func TestProposeTooLarge(t *testing.T) {
	l, hits := fakeGroq(t, 200, reply(`{"blocks": []}`), nil)
	in := testInput()
	in.Goals = strings.Repeat("x", 4*TokenBudget+100)
	_, err := Propose(context.Background(), l, in, testSchema)
	if !errors.Is(err, ErrPromptTooLarge) {
		t.Errorf("err = %v, want ErrPromptTooLarge", err)
	}
	// The whole point: don't spend Groq's minute budget on a prompt we know is too big.
	if *hits != 0 {
		t.Errorf("server got %d requests, want 0", *hits)
	}
}

func TestProposeErrors(t *testing.T) {
	t.Run("rate limit is still ErrRateLimited after wrapping", func(t *testing.T) {
		l, _ := fakeGroq(t, 429, `{}`, nil)
		if _, err := Propose(context.Background(), l, testInput(), testSchema); !errors.Is(err, ErrRateLimited) {
			t.Errorf("err = %v, want errors.Is(err, ErrRateLimited)", err)
		}
	})
	t.Run("reply that isn't a plan", func(t *testing.T) {
		l, _ := fakeGroq(t, 200, reply("I can't plan that."), nil)
		if _, err := Propose(context.Background(), l, testInput(), testSchema); err == nil {
			t.Error("want an error when the reply isn't plan JSON")
		}
	})
}
