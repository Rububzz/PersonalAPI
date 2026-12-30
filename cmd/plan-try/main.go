// plan-try is a throwaway check for 15a against the REAL Groq and your REAL week
// (Claude wrote it; it only calls your internal/planner and internal/gcal code).
// It prints the plan and writes NOTHING to Google or the database.
//
//	go run ./cmd/plan-try                              plan from now to Sunday 23:59 with the sample goals
//	go run ./cmd/plan-try -goals "LeetCode: 4 blocks"  your own goals (use \n for new lines)
//	go run ./cmd/plan-try -show-prompt                 also print the exact prompt sent to Groq
//	go run ./cmd/plan-try -raw                         print Groq's raw reply instead of parsing it
//
// It reads LLM_API_KEY (and LLM_BASE_URL, LLM_MODEL if set) from the environment or from .env,
// and never prints them. One run = one Groq request.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Rububzz/Personal-API/internal/gcal"
	"github.com/Rububzz/Personal-API/internal/planner"
)

const (
	plannerCalendar = "Ruby's Plan" // its own blocks are not "fixed" events
	defaultBaseURL  = "https://api.groq.com/openai/v1"
	defaultModel    = "openai/gpt-oss-120b"
	sampleGoals     = "LeetCode: 5 blocks of 1 hour\nJob applications: 3 hours\nGym: 3 times\nPersonal API: 4 hours"
)

func main() {
	goals := flag.String("goals", sampleGoals, `this week's goals; "\n" starts a new line`)
	rulesDir := flag.String("rules", "config", "folder with rules.json and rules.md")
	showPrompt := flag.Bool("show-prompt", false, "print the prompt sent to Groq")
	raw := flag.Bool("raw", false, "print Groq's raw reply instead of parsing it")
	skipCalendar := flag.Bool("skip-calendar", false, "don't read Google (plan with no fixed events)")
	flag.Parse()
	if err := run(*goals, *rulesDir, *showPrompt, *raw, *skipCalendar); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(goals, rulesDir string, showPrompt, raw, skipCalendar bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if err := loadDotEnv(".env"); err != nil {
		return err
	}
	apiKey := os.Getenv("LLM_API_KEY")
	if apiKey == "" {
		return errors.New("LLM_API_KEY is not set (in .env or the environment)")
	}
	baseURL := envOr("LLM_BASE_URL", defaultBaseURL)
	model := envOr("LLM_MODEL", defaultModel)

	rules, err := planner.LoadRules(filepath.Join(rulesDir, "rules.json"))
	if err != nil {
		return err
	}
	md, err := os.ReadFile(filepath.Join(rulesDir, "rules.md"))
	if err != nil {
		return err
	}
	rulesText, err := planner.RenderRules(string(md), rules)
	if err != nil {
		return err
	}

	now := time.Now()
	end := sundayEnd(now)

	var fixed []gcal.Event
	if !skipCalendar {
		fixed, err = readWeek(ctx, now, end)
		if err != nil {
			return err
		}
	}

	in := planner.Input{
		Now: now, End: end, Fixed: fixed,
		Goals:     strings.ReplaceAll(goals, `\n`, "\n"),
		RulesText: rulesText,
	}
	msgs := planner.BuildPrompt(in)
	fmt.Printf("Plan window: %s to %s\n", now.Format("Mon 2 Jan 15:04"), end.Format("Mon 2 Jan 15:04"))
	fmt.Printf("Fixed events: %d. Prompt: about %d tokens (budget %d). Model: %s\n\n",
		len(fixed), planner.EstimateTokens(msgs), planner.TokenBudget, model)
	if showPrompt {
		for _, m := range msgs {
			fmt.Printf("----- %s -----\n%s\n", m.Role, m.Content)
		}
		fmt.Println("-----")
	}

	llm := planner.NewLLM(baseURL, apiKey, model, &http.Client{Timeout: 90 * time.Second})
	schema := planner.Schema(rules)
	start := time.Now()

	if raw {
		content, err := llm.Complete(ctx, msgs, schema)
		if err != nil {
			return err
		}
		fmt.Printf("Groq answered in %s:\n%s\n", time.Since(start).Round(100*time.Millisecond), content)
		return nil
	}

	blocks, err := planner.Propose(ctx, llm, in, schema)
	if err != nil {
		if errors.Is(err, planner.ErrRateLimited) {
			return fmt.Errorf("%w (wait a minute and try again)", err)
		}
		return fmt.Errorf("%w (try -raw to see what Groq sent)", err)
	}
	fmt.Printf("Groq answered in %s with %d blocks:\n", time.Since(start).Round(100*time.Millisecond), len(blocks))
	printPlan(blocks)
	fmt.Println("\nNothing was written. 15b will check these blocks against rules.json.")
	return nil
}

// sundayEnd is Sunday 23:59 of now's week (Monday to Sunday), in now's zone.
func sundayEnd(now time.Time) time.Time {
	daysToMonday := (8 - int(now.Weekday())) % 7
	if daysToMonday == 0 {
		daysToMonday = 7 // today is Monday: the week ends next Sunday
	}
	y, m, d := now.Date()
	nextMonday := time.Date(y, m, d+daysToMonday, 0, 0, 0, 0, now.Location())
	return nextMonday.Add(-time.Minute)
}

// readWeek lists events from now to end on your selected calendars, skipping Ruby's Plan.
func readWeek(ctx context.Context, now, end time.Time) ([]gcal.Event, error) {
	clientFile, tokenFile, err := gcal.FilesFromEnv()
	if err != nil {
		return nil, err
	}
	httpClient, err := gcal.LoadHTTPClient(ctx, clientFile, tokenFile)
	if err != nil {
		return nil, fmt.Errorf("google sign-in (run go run ./cmd/gcal-auth first?): %w", err)
	}
	cal := gcal.New(httpClient, gcal.DefaultBaseURL)
	cals, err := cal.ListCalendars(ctx)
	if err != nil {
		return nil, err
	}
	var events []gcal.Event
	for _, c := range cals {
		if !c.Selected || c.Summary == plannerCalendar {
			continue
		}
		evs, err := cal.ListEvents(ctx, c.ID, now, end)
		if err != nil {
			return nil, fmt.Errorf("calendar %q: %w", c.Summary, err)
		}
		events = append(events, evs...)
	}
	slices.SortFunc(events, func(a, b gcal.Event) int { return a.Start.Compare(b.Start) })
	return events, nil
}

func printPlan(blocks []planner.Block) {
	day := ""
	for _, b := range blocks {
		if d := b.Start.Format("Mon 2 Jan"); d != day {
			day = d
			fmt.Printf("\n%s\n", day)
		}
		fmt.Printf("  %s-%s  %-12s %s\n", b.Start.Format("15:04"), b.End.Format("15:04"), b.Type, b.Title)
		if b.Reason != "" {
			fmt.Printf("               why: %s\n", b.Reason)
		}
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// loadDotEnv sets KEY=VALUE lines from path that aren't already in the environment.
// A missing file is fine. Values are never printed.
func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf(".env line %d: no '='", n)
		}
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
			val = val[1 : len(val)-1]
		}
		if _, set := os.LookupEnv(key); !set {
			os.Setenv(key, val)
		}
	}
	return sc.Err()
}
