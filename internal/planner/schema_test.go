package planner

import (
	"slices"
	"testing"
)

// Groq's strict mode rejects a schema unless every object lists all of its
// properties in "required" and sets "additionalProperties": false.
func checkStrict(t *testing.T, path string, node map[string]any) {
	t.Helper()
	if node["type"] == "object" {
		props, _ := node["properties"].(map[string]any)
		req, _ := node["required"].([]string)
		if node["additionalProperties"] != false {
			t.Errorf("%s: additionalProperties must be false", path)
		}
		for name, p := range props {
			if !slices.Contains(req, name) {
				t.Errorf("%s: property %q is not in required", path, name)
			}
			if child, ok := p.(map[string]any); ok {
				checkStrict(t, path+"."+name, child)
			}
		}
	}
	if items, ok := node["items"].(map[string]any); ok {
		checkStrict(t, path+"[]", items)
	}
}

func TestSchema(t *testing.T) {
	r := Rules{BlockTypes: []string{"leetcode", "workout"}}
	s := Schema(r)
	checkStrict(t, "schema", s)
	item := s["properties"].(map[string]any)["blocks"].(map[string]any)["items"].(map[string]any)
	enum, _ := item["properties"].(map[string]any)["type"].(map[string]any)["enum"].([]string)
	if !slices.Equal(enum, r.BlockTypes) {
		t.Errorf("type enum = %v, want the block types from rules.json %v", enum, r.BlockTypes)
	}
}
