package agent

import (
	"encoding/json"
	"strings"
	"testing"

	piagent "github.com/PaienNate/pineagent"
)

// todoCall is an assistant message asking to replace the plan.
func todoCall(id, args string) piagent.AgentMessage {
	return piagent.AssistantMessage{
		Content: piagent.ContentList{
			piagent.ToolCall{ID: id, Name: "todowrite", Arguments: json.RawMessage(args)},
		},
	}
}

// todoResult is the result message that makes a call count as completed.
func todoResult(id string) piagent.AgentMessage {
	return piagent.ToolResultMessage{
		ToolCallID: id,
		ToolName:   "todowrite",
		Content:    piagent.ContentList{piagent.TextContent{Text: "Todos updated: 0/2 completed"}},
	}
}

func TestInjectRemindersAppendsOneMessageAndLeavesTheInputAlone(t *testing.T) {
	messages := []piagent.AgentMessage{
		user("do the thing"),
		todoCall("c1", `{"todos":[{"content":"do the thing","status":"in_progress"}]}`),
		todoResult("c1"),
	}

	injected := InjectReminders(messages, []ReminderProvider{
		TodoReminderProvider{},
	})

	if len(messages) != 3 {
		t.Fatalf("the stored log grew to %d messages; a reminder must never be stored", len(messages))
	}
	if len(injected) != 4 {
		t.Fatalf("injected log = %d messages, want 4", len(injected))
	}

	last, ok := injected[3].(piagent.UserMessage)
	if !ok {
		t.Fatalf("reminder is %T, want a user message", injected[3])
	}
	text := string(last.Content.(piagent.UserText))
	if !strings.Contains(text, "<system-reminder>") || !strings.Contains(text, "NOT a message or instruction from the user") {
		t.Errorf("reminder is not marked as harness context: %s", text)
	}
}

// A session with no plan has nothing to say, and saying it anyway would cost
// tokens on every request of every session that never made one.
func TestInjectRemindersAddsNothingWithoutAPlan(t *testing.T) {
	messages := []piagent.AgentMessage{user("hello")}

	if injected := InjectReminders(messages, []ReminderProvider{TodoReminderProvider{}}); len(injected) != len(messages) {
		t.Fatalf("injected %d messages for a session with no plan", len(injected)-len(messages))
	}
}

func TestTodoReminderReadsTheLatestCompletedPlan(t *testing.T) {
	messages := []piagent.AgentMessage{
		user("start"),
		todoCall("c1", `{"todos":[{"content":"old plan","status":"pending"}]}`),
		todoResult("c1"),
		todoCall("c2", `{"todos":[{"content":"write the parser","status":"in_progress"},{"content":"add tests","status":"pending"},{"content":"ship it","status":"completed"}]}`),
		todoResult("c2"),
	}

	body, ok := (TodoReminderProvider{}).Reminder(messages)
	if !ok {
		t.Fatal("the latest completed plan produced no reminder")
	}
	for _, want := range []string{"write the parser", "add tests"} {
		if !strings.Contains(body, want) {
			t.Errorf("reminder is missing %q: %s", want, body)
		}
	}
	// A closed item is history the transcript already holds; repeating it spends
	// context on work that is done.
	if strings.Contains(body, "ship it") {
		t.Errorf("a completed item was injected: %s", body)
	}
	if strings.Contains(body, "old plan") {
		t.Errorf("a superseded plan was injected: %s", body)
	}
}

// A call with no result has not replaced the plan: the reader never saw it, so
// showing it to the model would describe a plan that does not exist.
func TestTodoReminderIgnoresAnUnansweredCall(t *testing.T) {
	messages := []piagent.AgentMessage{
		todoCall("c1", `{"todos":[{"content":"the real plan","status":"in_progress"}]}`),
		todoResult("c1"),
		todoCall("c2", `{"todos":[{"content":"the rejected plan","status":"in_progress"}]}`),
	}

	body, ok := (TodoReminderProvider{}).Reminder(messages)
	if !ok {
		t.Fatal("the completed plan was dropped because a later call was unanswered")
	}
	if !strings.Contains(body, "the real plan") {
		t.Errorf("the completed plan is missing: %s", body)
	}
	if strings.Contains(body, "the rejected plan") {
		t.Errorf("an unanswered call replaced the plan: %s", body)
	}
}

// A finished plan is not background context any more; keeping it would tell the
// model the job is still running after it ended.
func TestTodoReminderDeclinesWhenThePlanIsFinished(t *testing.T) {
	messages := []piagent.AgentMessage{
		todoCall("c1", `{"todos":[{"content":"a","status":"completed"},{"content":"b","status":"cancelled"}]}`),
		todoResult("c1"),
	}

	if body, ok := (TodoReminderProvider{}).Reminder(messages); ok {
		t.Fatalf("a finished plan was injected: %s", body)
	}
}

// A plan this code cannot read is not a plan it should restate: guessing at a
// half-parsed list would put words in the model's own mouth.
func TestTodoReminderDeclinesOnUnreadableArguments(t *testing.T) {
	messages := []piagent.AgentMessage{
		todoCall("c1", `not json`),
		todoResult("c1"),
	}

	if body, ok := (TodoReminderProvider{}).Reminder(messages); ok {
		t.Fatalf("unreadable arguments produced a plan: %s", body)
	}
}

// The injected list is budgeted: a fifty-item plan must not push the
// conversation it describes out of the window.
func TestTodoReminderStopsAtTheBudget(t *testing.T) {
	todos := make([]map[string]string, 0, 200)
	for range 200 {
		todos = append(todos, map[string]string{
			"content": strings.Repeat("a long task name ", 3),
			"status":  "pending",
		})
	}
	encoded, err := json.Marshal(map[string]any{"todos": todos})
	if err != nil {
		t.Fatal(err)
	}

	messages := []piagent.AgentMessage{
		todoCall("c1", string(encoded)),
		todoResult("c1"),
	}

	body, ok := (TodoReminderProvider{}).Reminder(messages)
	if !ok {
		t.Fatal("a long plan produced no reminder")
	}
	if len(body) > todoReminderMaxChars+200 {
		t.Errorf("reminder is %d chars, over the %d budget", len(body), todoReminderMaxChars)
	}
	if !strings.Contains(body, "and ") || !strings.Contains(body, " more") {
		t.Errorf("a truncated plan does not say how much it left out: %s", body)
	}
}
