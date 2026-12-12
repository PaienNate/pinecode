// Package question exposes asking the reader as a tool.
//
// A model that needs a decision mid-turn has nowhere to put it otherwise: it
// either guesses or stops with a question in prose the reader has to answer by
// hand. This tool turns the question into a form the session UI renders, and
// hands the answer back as the tool result.
package question

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"auth/internal/workspace/tooling"
)

// AskTool puts structured questions to the reader and waits for the answers.
func AskTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: "question",
			Description: "Ask the user one or more multiple-choice questions and wait for answers. " +
				"Each question needs a prompt and at least one option label. The user can type an answer " +
				"of their own instead of picking an option unless the question sets custom to false, so do " +
				"not add an option such as \"Other\" for it; an answer that matches no option label is the " +
				"text the user typed.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"questions": map[string]any{
						"type":        "array",
						"description": "Questions to present in order",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"header": map[string]any{
									"type":        "string",
									"description": "Optional short heading above the question",
								},
								"question": map[string]any{
									"type":        "string",
									"description": "The question text",
								},
								"options": map[string]any{
									"type": "array",
									"items": map[string]any{
										"type": "object",
										"properties": map[string]any{
											"label":       map[string]any{"type": "string"},
											"description": map[string]any{"type": "string"},
										},
										"required": []string{"label"},
									},
								},
								"multiple": map[string]any{
									"type":        "boolean",
									"description": "When true, the user may pick more than one option for this question",
								},
								"custom": map[string]any{
									"type":        "boolean",
									"default":     true,
									"description": "Whether the user may type an answer of their own besides the options. Defaults to true; set false only when the answer must be one of the options",
								},
							},
							"required": []string{"question", "options"},
						},
					},
				},
				"required": []string{"questions"},
			},
		},
		Execute: executeAsk,
	}
}

type askArgs struct {
	Questions json.RawMessage `json:"questions"`
}

// prompt is one question as the model wrote it.
type prompt struct {
	Header   string `json:"header"`
	Question string `json:"question"`
	Options  []struct {
		Label       string `json:"label"`
		Description string `json:"description"`
	} `json:"options"`
	Multiple bool  `json:"multiple"`
	Custom   *bool `json:"custom"`
}

func executeAsk(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	var args askArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("parse args: %w", err)
	}

	prompts, err := decodePrompts(args.Questions, 0)
	if err != nil {
		return "", err
	}
	if len(prompts) == 0 {
		return "", errors.New("questions must be non-empty")
	}
	for index, item := range prompts {
		if strings.TrimSpace(item.Question) == "" {
			return "", fmt.Errorf("question %d: question text is required", index)
		}
		if len(item.Options) == 0 {
			return "", fmt.Errorf("question %d: at least one option is required", index)
		}
		for option, choice := range item.Options {
			if strings.TrimSpace(choice.Label) == "" {
				return "", fmt.Errorf("question %d option %d: label is required", index, option)
			}
		}
	}

	if env == nil || env.AskQuestions == nil {
		return "", errors.New("question requires a connected client")
	}

	ask := make([]tooling.QuestionPrompt, 0, len(prompts))
	for _, item := range prompts {
		options := make([]tooling.QuestionOption, 0, len(item.Options))
		for _, choice := range item.Options {
			options = append(options, tooling.QuestionOption{
				Label:       choice.Label,
				Description: choice.Description,
			})
		}
		// A missing custom key means the reader may answer in their own words:
		// the model has to turn that off explicitly.
		custom := true
		if item.Custom != nil {
			custom = *item.Custom
		}
		ask = append(ask, tooling.QuestionPrompt{
			Header:   item.Header,
			Question: item.Question,
			Options:  options,
			Multiple: item.Multiple,
			Custom:   custom,
		})
	}

	result, err := env.AskQuestions(ctx, ask)
	if err != nil {
		return "", err
	}

	if result.Cancelled {
		if message := strings.TrimSpace(result.Message); message != "" {
			return "", fmt.Errorf("%s", message)
		}
		return "", errors.New("the user dismissed this question without answering")
	}

	env.SetDetail("answers", result.Answers)
	return Format(ask, result), nil
}

// Format is the text the model reads back: each question paired with the answer
// it got, so the model does not have to match two lists positionally.
func Format(prompts []tooling.QuestionPrompt, result tooling.QuestionAnswer) string {
	pairs := make([]string, 0, len(prompts))
	for index, item := range prompts {
		answer := "Unanswered"
		if index < len(result.Answers) && len(result.Answers[index]) > 0 {
			answer = strings.Join(result.Answers[index], ", ")
		}
		pairs = append(pairs, fmt.Sprintf("%q=%q", item.Question, answer))
	}

	return fmt.Sprintf("User has answered your questions: %s. You can now continue with the user's answers in mind.",
		strings.Join(pairs, ", "))
}

// decodePrompts reads the questions argument the way models actually write it.
//
// The canonical shape is a JSON array, but a single question object, and either
// of those double-encoded inside a JSON string, are all seen in the wild. A
// strict decode turns each of them into a tool error the model cannot act on,
// so every shape is accepted here.
func decodePrompts(raw json.RawMessage, depth int) ([]prompt, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}

	switch trimmed[0] {
	case '[':
		var items []prompt
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("parse args: %w", err)
		}
		return items, nil

	case '{':
		var item prompt
		if err := json.Unmarshal(trimmed, &item); err != nil {
			return nil, fmt.Errorf("parse args: %w", err)
		}
		return []prompt{item}, nil

	case '"':
		if depth >= 1 {
			return nil, errors.New("parse args: questions is a string nested inside a string")
		}
		var inner string
		if err := json.Unmarshal(trimmed, &inner); err != nil {
			return nil, fmt.Errorf("parse args: %w", err)
		}
		return decodePrompts(json.RawMessage(inner), depth+1)
	}

	return nil, errors.New("parse args: questions must be an array of question objects")
}
