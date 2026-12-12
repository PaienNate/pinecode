// Package plan holds the plan-mode tools.
package plan

import (
	"context"
	"errors"
	"strings"

	"auth/internal/workspace/tooling"
)

// ProposeTool submits the plan for approval.
//
// Approval goes through a tool rather than prose because prose cannot end a
// turn: a model that asked "shall I proceed?" in text would keep going, and the
// reader would be answering a question that no longer applies.
func ProposeTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: "propose",
			Description: "Submit the plan for approval. Call it once the plan file under local:// is complete and decision-complete: " +
				"a reader who never saw this conversation must be able to execute it without making a single design decision. " +
				"The slug must match the plan file you wrote.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"slug": map[string]interface{}{
						"type":        "string",
						"description": "The plan file's slug, without local:// and without the -plan.md suffix",
					},
					"title": map[string]interface{}{
						"type":        "string",
						"description": "One line naming what the plan does",
					},
				},
				"required": []string{"slug"},
			},
		},
		Execute: executePropose,
	}
}

type proposeArgs struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
}

func executePropose(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	args, err := tooling.ParseArgs[proposeArgs](argsJSON)
	if err != nil {
		return "", err
	}

	slug := strings.TrimSpace(args.Slug)
	if slug == "" {
		return "", errors.New("propose: slug is required")
	}
	for _, r := range slug {
		ok := r == '-' || r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			return "", errors.New("propose: slug may hold only letters, digits, hyphen and underscore")
		}
	}
	if env == nil || env.ProposePlan == nil {
		return "", errors.New("propose: plan mode is not active")
	}

	note, err := env.ProposePlan(ctx, slug)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(note) == "" {
		note = "plan " + slug + " submitted for approval"
	}
	return note, nil
}
