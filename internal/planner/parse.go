package planner

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type Block struct {
	// Type, Title string; Start, End time.Time; Reason string. JSON type, title, start, end, reason.
	Type   string    `json:"type"`
	Title  string    `json:"title"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Reason string    `json:"reason"`
}

func ParsePlan(content string, loc *time.Location) ([]Block, error) {
	var wire struct {
		Blocks []struct {
			Type   string `json:"type"`
			Title  string `json:"title"`
			Start  string `json:"start"`
			End    string `json:"end"`
			Reason string `json:"reason"`
		} `json:"blocks"`
	}
	decoder := json.NewDecoder(strings.NewReader(content))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&wire)
	if err != nil {
		return nil, err
	}

	blocks := make([]Block, 0, len(wire.Blocks))
	for i, wb := range wire.Blocks {
		start, err := time.ParseInLocation("2006-01-02T15:04", wb.Start, loc)
		if err != nil {
			return nil, fmt.Errorf("block %d (%q): bad start %q: want YYYY-MM-DDTHH:MM", i+1, wb.Title, wb.Start)
		}
		end, err := time.ParseInLocation("2006-01-02T15:04", wb.End, loc)
		if err != nil {
			return nil, fmt.Errorf("block %d (%q): bad end %q: want YYYY-MM-DDTHH:MM", i+1, wb.Title, wb.End)
		}
		blocks = append(blocks, Block{
			Type:   wb.Type,
			Title:  wb.Title,
			Start:  start,
			End:    end,
			Reason: wb.Reason,
		})
	}
	return blocks, nil
}
