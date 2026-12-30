package planner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/template"
	"time"
)

type Rules struct {
	DayStart          string `json:"day_start"`
	Bedtime           string `json:"bedtime"`
	RestGapMinutes    int    `json:"rest_gap_minutes"`
	MinBlockMinutes   int    `json:"min_block_minutes"`
	MaxBlockMinutes   int    `json:"max_block_minutes"`
	MaxWorkoutsPerDay int    `json:"max_workouts_per_day"`

	BlockTypes []string `json:"block_types"`
}

func LoadRules(path string) (Rules, error) {
	readFile, err := os.ReadFile(path)
	if err != nil {
		return Rules{}, err
	}
	var r Rules
	file := bytes.NewReader(readFile)
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	err = decoder.Decode(&r)
	if err != nil {
		return Rules{}, err
	}
	start, err := time.Parse("15:04", r.DayStart)
	if err != nil {
		return Rules{}, fmt.Errorf("day_start %q: want HH:MM: %w", r.DayStart, err)
	}
	end, err := time.Parse("15:04", r.Bedtime)
	if err != nil {
		return Rules{}, fmt.Errorf("bedtime %q: want HH:MM: %w", r.Bedtime, err)
	}
	if !start.Before(end) {
		return Rules{}, fmt.Errorf("day_start %q is not before bedtime %q", r.DayStart, r.Bedtime)
	}

	if r.RestGapMinutes < 0 || r.MinBlockMinutes <= 0 || r.MaxBlockMinutes < 0 || r.MaxWorkoutsPerDay < 0 || r.MinBlockMinutes > r.MaxBlockMinutes {
		return Rules{}, fmt.Errorf("invalid numeric values in rules")
	}

	if len(r.BlockTypes) == 0 {
		return Rules{}, fmt.Errorf("block_types must not be empty")
	}

	return r, nil
}

func RenderRules(md string, r Rules) (string, error) {
	t, err := template.New("rules").Parse(md)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	err = t.Execute(&sb, r) // r is a Rules value. {{.Bedtime}} means r.Bedtime
	if err != nil {
		return "", err
	}
	text := sb.String()
	return text, nil
}
