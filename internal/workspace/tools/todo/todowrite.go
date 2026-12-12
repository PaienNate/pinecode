// Package todo exposes the session todo list as a tool.
//
// The tool keeps no server state. The list a reader sees is the input of the
// latest completed call, which the session UI reads back out of the transcript
// (ui/packages/app/src/session/composer/todos.ts). That is why the tool only
// echoes what it was given: storing it twice would let the two copies drift.
package todo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"auth/internal/workspace/tooling"
)

// WriteTool is the `todowrite` tool: it replaces the session's todo list.
func WriteTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: "todowrite",
			Description: "Create and update a todo list for the current session. The user sees it as your working plan.\n\n" +
				"Use it proactively when a task has 3 or more distinct steps, or when the user gives several tasks " +
				"or asks for a todo list. Skip it for a single simple task or a purely conversational request. " +
				"When in doubt, use it.\n\n" +
				"- Send the full list on every call; it replaces the previous one.\n" +
				"- Mark items `in_progress` when you start them and `completed` as soon as they're actually done.\n" +
				"- Only call it when the list changes.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"todos": map[string]any{
						"type":        "array",
						"description": "The updated todo list",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"content": map[string]any{
									"type":        "string",
									"description": "Brief description of the task",
								},
								"status": map[string]any{
									"type":        "string",
									"enum":        []string{"pending", "in_progress", "completed", "cancelled"},
									"description": "Current status of the task: pending, in_progress, completed, cancelled",
								},
							},
							"required": []string{"content", "status"},
						},
					},
				},
				"required": []string{"todos"},
			},
		},
		Execute: executeWrite,
	}
}

// Todo is one row of the list, in the shape the session UI reads.
type Todo struct {
	Content string `json:"content"`
	Status  string `json:"status"`
}

type writeArgs struct {
	Todos *[]Todo `json:"todos"`
}

func executeWrite(_ context.Context, argsJSON string, _ *tooling.Env) (string, error) {
	var args writeArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("parse args: %w", err)
	}
	if args.Todos == nil {
		return "", errors.New("todos is required")
	}

	todos := *args.Todos
	for index, todo := range todos {
		if strings.TrimSpace(todo.Content) == "" {
			return "", fmt.Errorf("todo %d: content is required", index)
		}
		switch todo.Status {
		case "pending", "in_progress", "completed", "cancelled":
		default:
			return "", fmt.Errorf("todo %d: unknown status %q", index, todo.Status)
		}
	}

	return Summarize(todos), nil
}

// Summarize is the text the model reads back. It states the counts and names
// what is in progress, which is the part a model loses track of on a long list.
func Summarize(todos []Todo) string {
	if len(todos) == 0 {
		return "Todos cleared"
	}

	count := func(status string) int {
		var n int
		for _, todo := range todos {
			if todo.Status == status {
				n++
			}
		}
		return n
	}

	parts := []string{fmt.Sprintf("%d/%d completed", count("completed"), len(todos))}
	for _, status := range []string{"in_progress", "pending", "cancelled"} {
		if n := count(status); n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, strings.ReplaceAll(status, "_", " ")))
		}
	}

	out := "Todos updated: " + strings.Join(parts, ", ")
	active := make([]string, 0, 1)
	for _, todo := range todos {
		if todo.Status == "in_progress" {
			active = append(active, fmt.Sprintf("%q", todo.Content))
		}
	}
	if len(active) > 0 {
		out += ". In progress: " + strings.Join(active, ", ")
	}

	return out
}
