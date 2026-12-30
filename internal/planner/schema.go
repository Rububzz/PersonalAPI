package planner

// Schema is the JSON schema for Groq's structured outputs (response_format
// json_schema, strict: true). Strict mode needs every property in "required"
// and "additionalProperties": false on every object. The type enum comes from
// rules.json, so the model can only pick block types the validator knows.
// (Claude wrote this; 15c sends it.)
func Schema(r Rules) map[string]any {
	str := map[string]any{"type": "string"}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"blocks": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"type":   map[string]any{"type": "string", "enum": r.BlockTypes},
						"title":  str,
						"start":  str,
						"end":    str,
						"reason": str,
					},
					"required":             []string{"type", "title", "start", "end", "reason"},
					"additionalProperties": false,
				},
			},
		},
		"required":             []string{"blocks"},
		"additionalProperties": false,
	}
}
