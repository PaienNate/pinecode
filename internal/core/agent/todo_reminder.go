package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	piagent "github.com/PaienNate/pineagent"
)

// todoReminderMaxChars bounds the injected plan so a long list cannot crowd out
// the conversation it is supposed to help follow.
const todoReminderMaxChars = 1200

// TodoReminderProvider injects the session's todo list as ephemeral background
// context on every request.
//
// The list is not stored anywhere: the tool keeps no server state, and the plan a
// reader sees is the argument of the latest completed `todowrite` call. Reading it
// back out of the transcript here uses the same single source of truth, so the
// model and the reader can never disagree about what the plan is.
//
// Why it has to be injected at all: `todowrite` answers with a one-line count, so
// a model that made a plan on turn 3 has no way to see it on turn 12. The plan
// silently decays into whatever the model remembers, which on a long task is the
// last thing it did rather than the whole job.
type TodoReminderProvider struct{}

// Name identifies the provider for diagnostics.
func (TodoReminderProvider) Name() string { return "todo" }

// todoRow is one entry of a plan, in the shape the tool accepts and the reader
// shows.
type todoRow struct {
	Content string `json:"content"`
	Status  string `json:"status"`
}

// Reusable arg shapes: the same decode is done for the injected list and for the
// tool's own validation.
type todoWriteArgs struct {
	Todos *[]todoRow `json:"todos"`
}

// Reminder renders the latest completed plan, or declines when the session has
// none or has finished it.
func (TodoReminderProvider) Reminder(messages []piagent.AgentMessage) (string, bool) {
	todos, ok := latestCompletedTodoList(messages)
	if !ok {
		return "", false
	}

	return renderTodoReminder(todos)
}

// latestCompletedTodoList finds the argument of the newest `todowrite` call that
// has a result message.
//
// Completion is checked rather than assumed: a call that is still running, or
// that failed validation and never produced a result, has not replaced the plan,
// and showing it would tell the model about a list the reader never saw.
func latestCompletedTodoList(messages []piagent.AgentMessage) ([]todoRow, bool) {
	answered := make(map[string]struct{}, len(messages))
	for _, message := range messages {
		if result, ok := message.(piagent.ToolResultMessage); ok {
			answered[result.ToolCallID] = struct{}{}
		}
	}

	for index := len(messages) - 1; index >= 0; index-- {
		assistant, ok := messages[index].(piagent.AssistantMessage)
		if !ok {
			continue
		}

		for block := len(assistant.Content) - 1; block >= 0; block-- {
			call, ok := assistant.Content[block].(piagent.ToolCall)
			if !ok || call.Name != "todowrite" {
				continue
			}
			if _, done := answered[call.ID]; !done {
				continue
			}

			var args todoWriteArgs
			if json.Unmarshal(call.Arguments, &args) != nil || args.Todos == nil {
				// A plan this code cannot read is not a plan it should restate.
				return nil, false
			}

			return *args.Todos, true
		}
	}

	return nil, false
}

// renderTodoReminder writes the plan as lines the model can scan.
//
// Closed items are dropped and finished plans produce nothing: the reminder
// exists to keep the live part of the job in view, and a list of done items is
// history, which the transcript already holds.
func renderTodoReminder(todos []todoRow) (string, bool) {
	live := make([]todoRow, 0, len(todos))
	for _, todo := range todos {
		switch todo.Status {
		case "in_progress", "pending":
			live = append(live, todo)
		}
	}
	if len(live) == 0 {
		return "", false
	}

	var b strings.Builder
	b.WriteString("Current todo list for this session (the reader sees the same list):\n")
	written := 0
	for _, todo := range live {
		line := fmt.Sprintf("- [%s] %s\n", todoStatusLabel(todo.Status), strings.TrimSpace(todo.Content))
		// Stop before the budget instead of truncating mid-line: half a task name
		// is worse than an honest "and more".
		if b.Len()+len(line) > todoReminderMaxChars {
			fmt.Fprintf(&b, "- and %d more\n", len(live)-written)
			break
		}
		b.WriteString(line)
		written++
	}

	return b.String(), true
}

// todoStatusLabel is the status as the model originally wrote it, so the injected
// list reads like its own plan rather than a translated one.
func todoStatusLabel(status string) string {
	if status == "in_progress" {
		return "in_progress"
	}

	return "pending"
}
