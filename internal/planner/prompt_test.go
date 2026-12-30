package planner

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Rububzz/Personal-API/internal/gcal"
)

// A fixed zone keeps the tests the same on any machine (like time.Local in Singapore).
var sgt = time.FixedZone("SGT", 8*60*60)

func at(day, hour, min int) time.Time {
	// Day 28 to 31 are December 2026, day 32 and up roll into January 2027
	// (time.Date normalises out-of-range days, like in weekBounds).
	return time.Date(2026, time.December, day, hour, min, 0, 0, sgt)
}

func TestEventLine(t *testing.T) {
	tests := []struct {
		name string
		e    gcal.Event
		want string
	}{
		{
			"timed, same day",
			gcal.Event{Summary: "Driving", Start: at(30, 15, 0), End: at(30, 16, 30)},
			"- Wed 2026-12-30 15:00-16:30 Driving",
		},
		{
			"no title",
			gcal.Event{Start: at(30, 9, 0), End: at(30, 10, 0)},
			"- Wed 2026-12-30 09:00-10:00 (no title)",
		},
		{
			"timed, other zone is shown in local time",
			gcal.Event{Summary: "Call", Start: at(30, 15, 0).UTC(), End: at(30, 16, 0).UTC()},
			"- Wed 2026-12-30 15:00-16:00 Call",
		},
		{
			"timed, past midnight shows both days",
			gcal.Event{Summary: "Party", Start: at(31, 22, 0), End: at(32, 1, 0)},
			"- Thu 2026-12-31 22:00 to Fri 2027-01-01 01:00 Party",
		},
		{
			"timed, past midnight inside one month (only the day changes)",
			gcal.Event{Summary: "Movie", Start: at(30, 23, 0), End: at(31, 1, 0)},
			"- Wed 2026-12-30 23:00 to Thu 2026-12-31 01:00 Movie",
		},
		{
			"timed, same day NUMBER but a month later still shows both days",
			gcal.Event{Summary: "Internship", Start: at(30, 9, 0), End: time.Date(2027, time.January, 30, 10, 0, 0, 0, sgt)},
			"- Wed 2026-12-30 09:00 to Sat 2027-01-30 10:00 Internship",
		},
		{
			"all day, one day (Google's end is the next day, exclusive)",
			gcal.Event{Summary: "New Year's Day", AllDay: true, Start: at(32, 0, 0), End: at(33, 0, 0)},
			"- Fri 2027-01-01 (all day) New Year's Day",
		},
		{
			"all day, three days shows the last day, not the exclusive end",
			gcal.Event{Summary: "Trip", AllDay: true, Start: at(28, 0, 0), End: at(31, 0, 0)},
			"- Mon 2026-12-28 to Wed 2026-12-30 (all day) Trip",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := eventLine(tt.e, sgt); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func testInput() Input {
	return Input{
		Now: at(30, 14, 5),
		End: at(34, 23, 59), // Sun 3 Jan 2027
		Fixed: []gcal.Event{
			{Summary: "Lunch (already over)", Start: at(30, 12, 0), End: at(30, 13, 0)},
			{Summary: "Call (ends right now, so over)", Start: at(30, 13, 5), End: at(30, 14, 5)},
			{Summary: "Study group", Start: at(30, 13, 30), End: at(30, 14, 30)}, // started, but still busy until 14:30
			{Summary: "Driving", Start: at(30, 15, 0), End: at(30, 16, 30)},
			{Summary: "New Year's Day", AllDay: true, Start: at(32, 0, 0), End: at(33, 0, 0)},
			{Summary: "Next week class", Start: at(35, 9, 0), End: at(35, 11, 0)},
		},
		Goals:     "LeetCode: 5 blocks\nGym: 3 times",
		RulesText: "RULES GO HERE",
	}
}

func TestBuildPrompt(t *testing.T) {
	msgs := BuildPrompt(testInput())
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2 (system + user)", len(msgs))
	}
	if msgs[0].Role != "system" || msgs[1].Role != "user" {
		t.Fatalf("roles = %q, %q; want system, user", msgs[0].Role, msgs[1].Role)
	}
	if msgs[0].Content != "RULES GO HERE" {
		t.Errorf("system message = %q, want exactly the rules text", msgs[0].Content)
	}
	user := msgs[1].Content
	for _, want := range []string{
		"Plan window: Wed 2026-12-30 14:05 to Sun 2027-01-03 23:59\n",
		// These lines, in this order, one after the other. Study group started
		// before Now but is still going, so it's busy time and must be there.
		"Fixed events:\n- Wed 2026-12-30 13:30-14:30 Study group\n- Wed 2026-12-30 15:00-16:30 Driving\n- Fri 2027-01-01 (all day) New Year's Day\n",
		"Goals:\nLeetCode: 5 blocks\nGym: 3 times",
	} {
		if !strings.Contains(user, want) {
			t.Errorf("user message is missing %q\n--- got ---\n%s", want, user)
		}
	}
	for _, skipped := range []string{"already over", "ends right now", "Next week class"} {
		if strings.Contains(user, skipped) {
			t.Errorf("user message has %q, which is outside the plan window\n--- got ---\n%s", skipped, user)
		}
	}
}

func TestBuildPromptNoEvents(t *testing.T) {
	in := testInput()
	in.Fixed = nil
	user := BuildPrompt(in)[1].Content
	if !strings.Contains(user, "Fixed events:\n- none\n") {
		t.Errorf("with no events, want a \"- none\" line\n--- got ---\n%s", user)
	}
}

// The window is [Now, End): an event that touches it only at an edge is not in it.
func TestBuildPromptWindowEdges(t *testing.T) {
	in := Input{
		Now: at(30, 9, 0),
		End: at(30, 18, 0),
		Fixed: []gcal.Event{
			{Summary: "Ends at Now", Start: at(30, 8, 0), End: at(30, 9, 0)},
			{Summary: "Starts at End", Start: at(30, 18, 0), End: at(30, 19, 0)},
			{Summary: "Runs past End", Start: at(30, 17, 0), End: at(30, 18, 30)},
		},
	}
	user := BuildPrompt(in)[1].Content
	for _, skipped := range []string{"Ends at Now", "Starts at End"} {
		if strings.Contains(user, skipped) {
			t.Errorf("%q only touches the window's edge, so leave it out\n--- got ---\n%s", skipped, user)
		}
	}
	if !strings.Contains(user, "Runs past End") {
		t.Errorf("\"Runs past End\" starts inside the window, so keep it\n--- got ---\n%s", user)
	}
}

func TestEstimateTokens(t *testing.T) {
	tests := []struct {
		name string
		msgs []Message
		want int
	}{
		{"empty", nil, 0},
		{"4 bytes is 1 token", []Message{{Content: "abcd"}}, 1},
		{"5 bytes rounds up to 2", []Message{{Content: "abcde"}}, 2},
		{"each message rounds up on its own", []Message{{Content: "abcd"}, {Content: "abcde"}}, 3},
		// 1 byte + 1 byte: rounding each message gives 1 + 1 = 2. Rounding the total
		// (2 bytes) would give 1, but every message costs Groq some tokens of its own.
		{"two tiny messages are 1 token each", []Message{{Content: "a"}, {Content: "a"}}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EstimateTokens(tt.msgs); got != tt.want {
				t.Errorf("EstimateTokens = %d, want %d", got, tt.want)
			}
		})
	}
}

// A busy real week (6 events a day) with the real rules must fit the budget.
func TestRealisticWeekFitsBudget(t *testing.T) {
	r, err := LoadRules(realRulesJSON)
	if err != nil {
		t.Fatal(err)
	}
	md, err := os.ReadFile(realRulesMD)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := RenderRules(string(md), r)
	if err != nil {
		t.Fatal(err)
	}
	in := Input{Now: at(28, 7, 0), End: at(34, 23, 59), RulesText: rules,
		Goals: "LeetCode: 5 blocks of 1 hour\nApplications: 3 hours\nGym: 3 times\nPersonal API: 6 hours\nRead 2 chapters of DDIA"}
	for day := 28; day <= 34; day++ {
		for i := 0; i < 6; i++ {
			in.Fixed = append(in.Fixed, gcal.Event{
				Summary: fmt.Sprintf("Lecture or meeting number %d", i),
				Start:   at(day, 9+2*i, 0), End: at(day, 10+2*i, 30),
			})
		}
	}
	n := EstimateTokens(BuildPrompt(in))
	t.Logf("a 42-event week is about %d tokens (budget %d)", n, TokenBudget)
	if n > TokenBudget {
		t.Errorf("about %d tokens, over the %d budget", n, TokenBudget)
	}
}
