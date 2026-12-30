package planner

import (
	"strings"
	"time"

	"github.com/Rububzz/Personal-API/internal/gcal"
)

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Input struct {
	Now, End         time.Time
	Fixed            []gcal.Event
	Goals, RulesText string
}

const TokenBudget = 4000

func eventLine(e gcal.Event, loc *time.Location) string {
	title := e.Summary
	if title == "" {
		title = "(no title)"
	}
	start := e.Start.In(loc)
	end := e.End.In(loc)

	if e.AllDay {
		last := end.AddDate(0, 0, -1)
		if last.Equal(start) {
			return "- " + last.Format("Mon 2006-01-02") + " (all day) " + title
		}
		return "- " + start.Format("Mon 2006-01-02") + " to " + last.Format("Mon 2006-01-02") + " (all day) " + title
	}
	startYear, startMonth, startDate := start.Date()
	endYear, endMonth, endDate := end.Date()
	if startDate != endDate || startMonth != endMonth || startYear != endYear {
		return "- " + start.Format("Mon 2006-01-02 15:04") + " to " + end.Format("Mon 2006-01-02 15:04") + " " + title
	}
	return "- " + start.Format("Mon 2006-01-02 15:04") + "-" + end.Format("15:04") + " " + title
}

func BuildPrompt(in Input) []Message {
	loc := in.Now.Location()

	sbUser := strings.Builder{}
	sbUser.WriteString("Plan window: " + in.Now.Format("Mon 2006-01-02 15:04") + " to " + in.End.In(loc).Format("Mon 2006-01-02 15:04") + "\n\n")
	sbUser.WriteString("Fixed events:\n")
	count := 0
	for _, e := range in.Fixed {
		if !e.End.After(in.Now) || !e.Start.Before(in.End) {
			continue
		}
		sbUser.WriteString(eventLine(e, loc) + "\n")
		count++
	}
	if count == 0 {
		sbUser.WriteString("- none\n")
	}
	sbUser.WriteString("\nGoals:\n")
	sbUser.WriteString(in.Goals + "\n")

	return []Message{
		{Role: "system", Content: in.RulesText},
		{Role: "user", Content: sbUser.String()},
	}
}

func EstimateTokens(msgs []Message) int {
	tokens := 0
	for _, m := range msgs {
		tokens += ((len(m.Content) + 3) / 4)
	}
	return tokens
}
