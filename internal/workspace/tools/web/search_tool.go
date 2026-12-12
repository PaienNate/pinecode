package web

import (
	"context"
	"encoding/json"
	"strings"

	"auth/internal/workspace/tooling"
)

func WebSearchTool(settings Settings) *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "websearch",
			Description: "Search the public web across configured engines. Returns merged results with links and per-engine diagnostics. An unavailable engine does not mean the web has no results.",
			InputSchema: map[string]any{"type": "object", "required": []string{"query"}, "properties": map[string]any{
				"query":       map[string]any{"type": "string"},
				"page":        map[string]any{"type": "integer", "minimum": 1},
				"max_results": map[string]any{"type": "integer", "minimum": 1, "maximum": 25},
				"site":        map[string]any{"type": "string", "description": "Optional domain restriction"},
			}},
		},
		Execute: func(ctx context.Context, args string, env *tooling.Env) (string, error) {
			var input struct {
				Query      string `json:"query"`
				Page       int    `json:"page"`
				MaxResults int    `json:"max_results"`
				Site       string `json:"site"`
			}
			if err := json.Unmarshal([]byte(args), &input); err != nil {
				return "", err
			}
			result, err := Search(ctx, Query{Text: input.Query, Page: input.Page, MaxResults: input.MaxResults, Site: input.Site}, settings)
			if err != nil {
				return "", err
			}
			providers := make([]string, 0, len(result.Engines))
			for _, eng := range result.Engines {
				if eng.Engine != "" && (eng.Status == OutcomeOK || eng.Status == OutcomeEmpty) {
					providers = append(providers, eng.Engine)
				}
			}
			if len(providers) == 0 {
				for _, eng := range result.Engines {
					if eng.Engine != "" {
						providers = append(providers, eng.Engine)
					}
				}
			}
			if len(providers) > 0 {
				env.SetDetail("provider", strings.Join(providers, ", "))
			}
			env.SetDetail("count", len(result.Results))
			data, err := json.Marshal(result)
			return string(data), err
		},
	}
}
