package planner

import (
	"strings"
	"testing"
)

func TestParsePlan(t *testing.T) {
	content := `{"blocks": [
	  {"type": "leetcode", "title": "Two pointers", "start": "2026-12-30T17:00", "end": "2026-12-30T18:00", "reason": "LeetCode goal"},
	  {"type": "workout", "title": "Gym", "start": "2026-12-31T08:00", "end": "2026-12-31T09:30", "reason": "Gym goal"}
	]}`
	got, err := ParsePlan(content, sgt)
	if err != nil {
		t.Fatalf("ParsePlan: %v", err)
	}
	want := []Block{
		{Type: "leetcode", Title: "Two pointers", Start: at(30, 17, 0), End: at(30, 18, 0), Reason: "LeetCode goal"},
		{Type: "workout", Title: "Gym", Start: at(31, 8, 0), End: at(31, 9, 30), Reason: "Gym goal"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d blocks, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		g, w := got[i], want[i]
		// time.Equal, not ==: two Times for the same instant can differ inside.
		if g.Type != w.Type || g.Title != w.Title || g.Reason != w.Reason ||
			!g.Start.Equal(w.Start) || !g.End.Equal(w.End) {
			t.Errorf("block %d:\ngot  %+v\nwant %+v", i+1, g, w)
		}
		// "17:00" means 17:00 in Rubz's zone, not 17:00 UTC.
		if g.Start.Location() != sgt {
			t.Errorf("block %d start is in %v, want the zone passed in (SGT)", i+1, g.Start.Location())
		}
	}
}

func TestParsePlanEmpty(t *testing.T) {
	got, err := ParsePlan(`{"blocks": []}`, sgt)
	if err != nil {
		t.Fatalf("ParsePlan: %v", err)
	}
	// Not nil, so the API in 15c sends "blocks": [] and not "blocks": null.
	if got == nil || len(got) != 0 {
		t.Errorf("got %#v, want an empty, non-nil slice", got)
	}
}

func TestParsePlanErrors(t *testing.T) {
	ok := `{"type": "study", "title": "Notes", "start": "2026-12-30T17:00", "end": "2026-12-30T18:00", "reason": "r"}`
	tests := []struct {
		name, content string
		mention       string // the error must say this, so Rubz (and the LLM, in 15b) can fix it
	}{
		{"not JSON", `Sure! Here is your plan: ...`, ""},
		{"JSON in a code fence", "```json\n{\"blocks\": []}\n```", ""},
		{"unknown top-level field", `{"blocks": [], "notes": "hi"}`, ""},
		{"unknown block field", `{"blocks": [{"type": "study", "title": "Notes", "start": "2026-12-30T17:00", "end": "2026-12-30T18:00", "reason": "r", "priority": 1}]}`, ""},
		{"bad start in block 2", `{"blocks": [` + ok + `, {"type": "study", "title": "Late", "start": "30 Dec 5pm", "end": "2026-12-30T18:00", "reason": "r"}]}`, "block 2"},
		{"start with seconds and zone", `{"blocks": [{"type": "study", "title": "Zoned", "start": "2026-12-30T17:00:00+08:00", "end": "2026-12-30T18:00", "reason": "r"}]}`, "2026-12-30T17:00:00+08:00"},
		{"missing end", `{"blocks": [{"type": "study", "title": "Notes", "start": "2026-12-30T17:00", "reason": "r"}]}`, "bad end"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParsePlan(tt.content, sgt)
			if err == nil {
				t.Fatalf("ParsePlan accepted it: %+v", got)
			}
			if !strings.Contains(err.Error(), tt.mention) {
				t.Errorf("error %q should mention %q", err, tt.mention)
			}
		})
	}
}
