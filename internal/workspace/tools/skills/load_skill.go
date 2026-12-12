// Package skills exposes skill loading as a tool.
package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"auth/internal/workspace/tooling"
)

// SkillTool pulls a catalogued skill's full instructions into the turn.
//
// The catalog in the system prompt carries names and one-line descriptions only.
// This is how the model reads the steps of one skill without every turn paying
// for all of them.
//
// The name is "skill" because the session UI keeps a dedicated renderer for it;
// a tool called "load_skill" fell through to the generic one.
func SkillTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: "skill",
			Description: "Load the full instructions of a skill listed in this session's skill catalog. " +
				"Call this when the request matches a catalogued skill and you need its detailed steps before acting. " +
				"Returns the skill's markdown body.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{
						"type":        "string",
						"description": "Skill name from the catalog, with or without the leading slash.",
					},
				},
				"required": []any{"name"},
			},
		},
		Execute: execute,
	}
}

func execute(_ context.Context, argsJSON string, env *tooling.Env) (string, error) {
	var args struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("parse args: %w", err)
	}
	if strings.TrimSpace(args.Name) == "" {
		return "", errors.New("skill name is required")
	}
	if env == nil || env.LoadSkillBody == nil {
		return "", errors.New("no skills are available in this session")
	}

	body, available, found := env.LoadSkillBody(args.Name)
	if !found {
		if len(available) == 0 {
			return "", fmt.Errorf("unknown skill %q: this session has no skills", args.Name)
		}
		return "", fmt.Errorf("unknown skill %q; available: %s", args.Name, strings.Join(available, ", "))
	}

	canonical := strings.TrimPrefix(strings.TrimSpace(args.Name), "/")
	for _, candidate := range available {
		if strings.EqualFold(candidate, canonical) {
			canonical = candidate
			break
		}
	}
	env.SetDetail("name", canonical)
	return body, nil
}
