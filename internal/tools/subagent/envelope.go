// Package subagent is the one contract between a cadre team's lead and the
// members it delegates to.
//
// A member is single-use: it runs one task, reports five fields, and is
// discarded. Everything the member did to reach those fields — the files it
// read, the commands it ran, the mistakes it made — stays in its own transcript
// and never enters the lead's context. That is the whole point of the seat, and
// this package is where the boundary is drawn: the report is bounded, the
// transcript is a pointer.
package subagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"auth/internal/tooling"
)

// maxEnvelopeBytes bounds one report.
//
// 400 tokens is the budget; this converts it with a deliberately pessimistic
// ratio (three bytes per token rather than four) because the tokenizer here is a
// guess while the cost of being wrong is the lead's context. Chinese text and
// code both tokenize worse than prose, so the guess errs short.
const maxEnvelopeBytes = 1200

// Request is one delegation.
type Request struct {
	// Agent optionally names which member to run. Empty picks the team's first.
	Agent string `json:"agent,omitempty"`
	// Description is one line for the timeline: what this run is doing.
	Description string `json:"description"`
	// Prompt is the task itself: the goal, the files, and the acceptance command
	// when there is one.
	Prompt string `json:"prompt"`
}

// Check is one command a member ran and how it ended.
type Check struct {
	Cmd  string `json:"cmd"`
	Exit int    `json:"exit"`
}

// Result is what a member reports.
type Result struct {
	// Status is ok, failed or blocked.
	Status string
	// Did is one sentence about what was done.
	Did string
	// Files are the paths the member changed.
	Files []string
	// Checks are the commands it ran.
	Checks []Check
	// Blocked is why, for a failure.
	Blocked string
	// TranscriptID is the child session a reader opens for the details. It is
	// what makes "sealed" different from "deleted".
	TranscriptID string
}

// Runner performs one member run. It is injected so this package owns the
// contract while the server owns the sessions.
type Runner func(ctx context.Context, req Request) (Result, error)

// ToolName is the name a lead's delegation tool is offered under.
//
// It is exported because the name is a fact about the whole build, not just this
// package: the tool-face validation has to recognize it as a real tool even
// though it is only attached when a team lead runs.
const ToolName = "subagent"

// Tool builds the delegation tool a lead is offered.
//
// The name is "subagent" and the arguments are agent/description/prompt because
// the session UI already renders exactly that shape: a folded row per run that
// opens the child session. A differently named tool would show up as a generic
// tool call and lose its run state, its elapsed time and its link.
func Tool(runner Runner) *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: ToolName,
			Description: "Delegate one task to a member of your team. The member is discarded when it " +
				"returns, so put everything it needs in the prompt: the goal, the files, and the " +
				"acceptance command if there is one. It answers with a short report, never a diff.",
			InputSchema: json.RawMessage(`{
	"type": "object",
	"properties": {
		"agent": {"type": "string", "description": "Which member to run. Empty runs the team's first member."},
		"description": {"type": "string", "description": "One line naming this run, shown in the timeline."},
		"prompt": {"type": "string", "description": "The task: goal, files, acceptance command."}
	},
	"required": ["description", "prompt"]
}`),
		},
		Execute: func(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
			result, err := runner.Run(ctx, []byte(argsJSON))
			if err != nil {
				return "", err
			}
			return Envelope(result), nil
		},
	}
}

// Run validates the delegation and keeps its structured result for the timeline.
func (runner Runner) Run(ctx context.Context, argsJSON json.RawMessage) (Result, error) {
	var req Request
	if err := json.Unmarshal(argsJSON, &req); err != nil {
		return Result{}, fmt.Errorf("subagent: read arguments: %w", err)
	}
	req.Description = strings.TrimSpace(req.Description)
	req.Prompt = strings.TrimSpace(req.Prompt)
	if req.Description == "" {
		return Result{}, errors.New("subagent: description is required")
	}
	if req.Prompt == "" {
		return Result{}, errors.New("subagent: prompt is required")
	}
	if runner == nil {
		return Result{}, errors.New("subagent: no runner configured")
	}

	result, err := runner(ctx, req)
	if err != nil {
		// A run that never reported is still a report the lead has to
		// read: returning the Go error would hide it behind a tool
		// failure the lead cannot distinguish from a bad argument.
		result = Result{Status: "failed", Blocked: err.Error()}
	}
	return result, nil
}

// Envelope renders the five fields a lead reads.
//
// It is deliberately not JSON on the wire to the model: a small model reading a
// JSON blob wastes its window on braces, and this text is read, not parsed. The
// same five fields are what the timeline row and the settings copy name.
func Envelope(result Result) string {
	status := strings.TrimSpace(result.Status)
	if status == "" {
		status = "blocked"
	}

	var b strings.Builder
	b.WriteString("status: ")
	b.WriteString(status)

	if did := oneLine(result.Did); did != "" {
		b.WriteString("\ndid: ")
		b.WriteString(did)
	}
	if files := cleanList(result.Files); len(files) > 0 {
		b.WriteString("\nfiles: ")
		b.WriteString(strings.Join(files, ", "))
	}
	if checks := cleanChecks(result.Checks); len(checks) > 0 {
		parts := make([]string, 0, len(checks))
		for _, check := range checks {
			parts = append(parts, fmt.Sprintf("%s (exit %d)", oneLine(check.Cmd), check.Exit))
		}
		b.WriteString("\nchecks: ")
		b.WriteString(strings.Join(parts, "; "))
	}
	if blocked := oneLine(result.Blocked); blocked != "" {
		b.WriteString("\nblocked: ")
		b.WriteString(blocked)
	}

	// The transcript pointer is appended after the cut, and its room is reserved
	// before it: a truncated report whose pointer was cut away sends the lead to
	// the files to guess, which is exactly what the seat exists to avoid.
	transcript := strings.TrimSpace(result.TranscriptID)
	pointer := ""
	if transcript != "" {
		pointer = "\ntranscript: " + transcript
	}

	return bound(b.String(), len(pointer)) + pointer
}

// bound keeps a report inside its budget.
//
// The cut keeps the first lines — status and what was done — and drops the tail,
// leaving room for whatever the caller appends afterwards.
func bound(text string, reserve int) string {
	budget := maxEnvelopeBytes - reserve
	if budget < 0 {
		budget = 0
	}
	if len(text) <= budget {
		return text
	}

	keep := budget - len("\n[truncated]")
	if keep < 0 {
		keep = 0
	}
	cut := text[:keep]
	if newline := strings.LastIndexByte(cut, '\n'); newline > 0 {
		cut = cut[:newline]
	}

	return cut + "\n[truncated]"
}

// oneLine flattens a field to the single line the envelope allows.
func oneLine(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func cleanList(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func cleanChecks(values []Check) []Check {
	out := make([]Check, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value.Cmd) == "" {
			continue
		}
		out = append(out, value)
	}
	return out
}
