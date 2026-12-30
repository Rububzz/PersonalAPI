package planner

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Paths to the real config files, from internal/planner (where go test runs).
const (
	realRulesJSON = "../../config/rules.json"
	realRulesMD   = "../../config/rules.md"
)

// writeFile puts content in a temp file and returns its path.
func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const goodRules = `{
  "day_start": "08:00",
  "bedtime": "23:30",
  "rest_gap_minutes": 15,
  "min_block_minutes": 30,
  "max_block_minutes": 120,
  "max_workouts_per_day": 1,
  "block_types": ["leetcode", "workout"]
}`

func TestLoadRules(t *testing.T) {
	r, err := LoadRules(writeFile(t, "rules.json", goodRules))
	if err != nil {
		t.Fatalf("LoadRules: %v", err)
	}
	want := Rules{
		DayStart: "08:00", Bedtime: "23:30",
		RestGapMinutes: 15, MinBlockMinutes: 30, MaxBlockMinutes: 120,
		MaxWorkoutsPerDay: 1, BlockTypes: []string{"leetcode", "workout"},
	}
	// == can't compare structs that hold a slice, so use reflect.DeepEqual.
	if !reflect.DeepEqual(r, want) {
		t.Errorf("got  %+v\nwant %+v", r, want)
	}
}

// The real config/rules.json must load, or the API can't plan at all.
func TestLoadRealRules(t *testing.T) {
	if _, err := LoadRules(realRulesJSON); err != nil {
		t.Fatalf("config/rules.json: %v", err)
	}
}

func TestLoadRulesErrors(t *testing.T) {
	// Each row changes one thing in goodRules so it breaks exactly one check.
	tests := []struct {
		name, old, new string
	}{
		{"not JSON", `{`, `{{`},
		{"unknown field (a typo of a real one)", `"rest_gap_minutes"`, `"rest_gap_mins": 10, "rest_gap_minutes"`},
		{"day_start not HH:MM", `"08:00"`, `"8am"`},
		{"bedtime not a real time", `"23:30"`, `"25:00"`},
		{"bedtime before day_start", `"23:30"`, `"07:00"`},
		{"bedtime equal to day_start", `"23:30"`, `"08:00"`},
		{"zero min block", `"min_block_minutes": 30`, `"min_block_minutes": 0`},
		{"min block longer than max", `"min_block_minutes": 30`, `"min_block_minutes": 180`},
		{"negative rest gap", `"rest_gap_minutes": 15`, `"rest_gap_minutes": -5`},
		{"negative workouts", `"max_workouts_per_day": 1`, `"max_workouts_per_day": -1`},
		{"no block types", `["leetcode", "workout"]`, `[]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bad := strings.Replace(goodRules, tt.old, tt.new, 1)
			if bad == goodRules {
				t.Fatalf("test bug: %q not found in goodRules", tt.old)
			}
			if _, err := LoadRules(writeFile(t, "rules.json", bad)); err == nil {
				t.Errorf("LoadRules accepted bad rules:\n%s", bad)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		if _, err := LoadRules(filepath.Join(t.TempDir(), "nope.json")); err == nil {
			t.Error("LoadRules accepted a missing file")
		}
	})
}

func TestRenderRules(t *testing.T) {
	r := Rules{Bedtime: "23:30", RestGapMinutes: 15, BlockTypes: []string{"leetcode", "workout"}}
	got, err := RenderRules("Bed {{.Bedtime}}, gap {{.RestGapMinutes}} min.", r)
	if err != nil {
		t.Fatalf("RenderRules: %v", err)
	}
	if want := "Bed 23:30, gap 15 min."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRenderRulesErrors(t *testing.T) {
	tests := []struct{ name, md string }{
		{"unclosed action", "Bed {{.Bedtime"},
		{"field that Rules doesn't have", "Bed {{.Bedtimee}}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := RenderRules(tt.md, Rules{}); err == nil {
				t.Errorf("RenderRules(%q) = %q, want an error", tt.md, got)
			}
		})
	}
}

// The real rules.md with the real numbers: every {{...}} must be filled in.
func TestRenderRealRules(t *testing.T) {
	r, err := LoadRules(realRulesJSON)
	if err != nil {
		t.Fatal(err)
	}
	md, err := os.ReadFile(realRulesMD)
	if err != nil {
		t.Fatal(err)
	}
	got, err := RenderRules(string(md), r)
	if err != nil {
		t.Fatalf("RenderRules(config/rules.md): %v", err)
	}
	for _, bad := range []string{"{{", "}}", "<no value>"} {
		if strings.Contains(got, bad) {
			t.Errorf("rendered rules still contain %q:\n%s", bad, got)
		}
	}
	for _, want := range []string{r.Bedtime, r.DayStart, strings.Join(r.BlockTypes, ", ")} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered rules don't mention %q:\n%s", want, got)
		}
	}
}
