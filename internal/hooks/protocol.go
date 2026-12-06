// Package hooks lets a deployment extend an agent turn with its own commands.
//
// A hook is a program the operator configures against one event. Before a tool
// call, after one, before a compaction, when a turn stops: PineCode hands the
// hook the event on stdin and reads the answer off its exit code and stdout.
// That is the whole protocol, and it is deliberately the one Claude Code and
// pigo use, so an existing script usually works unchanged.
//
// # Why a process, and not a Go interface
//
// Every other extension point in this program is compiled in. Hooks are not,
// because the things they are used for arrive without warning: audit the shell
// commands a team runs, refuse a write under a path that must never change,
// reformat a file after it is edited, stamp the branch name into the first
// prompt. Each of those is a five-line script for one deployment, and none of
// them justifies a release.
//
// # The trust boundary
//
// A hook runs with the agent's own privileges, so configuring one is equivalent
// to configuring the agent. Nothing about that is enforced here: what this
// package does enforce is that a hook cannot see a secret it has no business
// seeing. The payload carries observable state only — never a credential — and
// the child process environment is stripped of anything that looks like a key.
package hooks

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Event is one point in a turn a hook can attach to.
type Event string

const (
	// EventSessionStart fires once when a session's first turn begins.
	EventSessionStart Event = "SessionStart"
	// EventUserPromptSubmit fires before a submitted prompt becomes a turn, and
	// may refuse it.
	EventUserPromptSubmit Event = "UserPromptSubmit"
	// EventPreToolUse fires before a tool call runs, and may refuse it.
	EventPreToolUse Event = "PreToolUse"
	// EventPostToolUse fires after a tool call produced a result, and may add
	// context beside it.
	EventPostToolUse Event = "PostToolUse"
	// EventPreCompact fires before the conversation is folded, and may refuse.
	EventPreCompact Event = "PreCompact"
	// EventStop fires when a turn is about to end, and may force one more turn.
	EventStop Event = "Stop"
	// EventSessionEnd fires when a session is closed or abandoned.
	EventSessionEnd Event = "SessionEnd"
)

// Events is every event this build dispatches, in the order they occur in a turn.
func Events() []Event {
	return []Event{
		EventSessionStart,
		EventUserPromptSubmit,
		EventPreToolUse,
		EventPostToolUse,
		EventPreCompact,
		EventStop,
		EventSessionEnd,
	}
}

// Known reports whether a name is an event this build dispatches.
//
// It exists so a config with a misspelled event is refused at load instead of
// never firing: a hook that silently never runs is indistinguishable from one
// that ran and allowed, which makes it worthless for the audit case it was
// written for.
func Known(name string) bool {
	for _, event := range Events() {
		if string(event) == name {
			return true
		}
	}

	return false
}

// Input is the JSON a hook reads on stdin.
//
// Every field is observable state from the session. Credentials are absent by
// construction: nothing here is read from a keychain, and a hook that wants one
// has to go get it itself with whatever identity it already has.
type Input struct {
	// Event is which event fired.
	Event string `json:"event"`
	// SessionID identifies the session, for a hook that keeps its own state.
	SessionID string `json:"session_id,omitempty"`
	// ProjectDir is the working directory a session runs in.
	ProjectDir string `json:"project_dir,omitempty"`

	// ToolName, ToolInput and ToolResponse are set on the two tool events.
	ToolName     string          `json:"tool_name,omitempty"`
	ToolInput    json.RawMessage `json:"tool_input,omitempty"`
	ToolResponse json.RawMessage `json:"tool_response,omitempty"`

	// Prompt is the submitted text on UserPromptSubmit.
	Prompt string `json:"prompt,omitempty"`
	// Reason is why a turn is stopping, on Stop.
	Reason string `json:"stop_reason,omitempty"`
	// Trigger is "manual" or "auto" on PreCompact.
	Trigger string `json:"trigger,omitempty"`
	// Source is "startup" or "resume" on SessionStart.
	Source string `json:"source,omitempty"`
}

// Output is the optional JSON a hook may print on stdout.
//
// It is only read when the hook exited 0. On exit 2 the hook has already blocked;
// stdout would be a second, contradictory answer.
type Output struct {
	// Decision is "block" or empty. "block" is the same as exiting 2.
	Decision string `json:"decision,omitempty"`
	// Reason is shown to the model when the hook blocks, and to the reader in the
	// log. Without it a block reads as a tool that mysteriously failed.
	Reason string `json:"reason,omitempty"`
	// AdditionalContext is injected beside the event: as extra text on a tool
	// result, or as a note on a prompt. It is how a hook adds information without
	// refusing anything.
	AdditionalContext string `json:"additionalContext,omitempty"`
	// Continue, when false, blocks. It is the same decision spelled the other way
	// round, which is why both exist: scripts built for either convention work.
	Continue *bool `json:"continue,omitempty"`
}

// Blocked reports whether this output asks to block the event.
func (o Output) Blocked() bool {
	if strings.EqualFold(o.Decision, "block") {
		return true
	}

	return o.Continue != nil && !*o.Continue
}

// Decision is the merged answer of every hook that matched one event.
//
// Merging is permissive about context and strict about blocking: any hook that
// blocks wins, because a hook that says a command must not run has said
// something the others cannot take back.
type Decision struct {
	// Block refuses the event.
	Block bool
	// Reason is the accumulated blocking reasons, in hook order.
	Reason string
	// AdditionalContext is the accumulated context, in hook order.
	AdditionalContext string
}

// Refused reports whether the decision blocks.
func (d Decision) Refused() bool { return d.Block }

// Allowed reports whether the event may proceed.
func (d Decision) Allowed() bool { return !d.Block }

// parseOutput reads a hook's stdout.
//
// A hook that printed nothing, or printed prose, has expressed no decision: that
// is a legitimate hook (one that only audits), so it is not an error. Only a
// printing hook that produced invalid JSON is worth reporting, and it is reported
// by returning ok=false rather than by failing the event, because a broken audit
// script must not block the work it was watching.
func parseOutput(stdout []byte) (Output, bool) {
	trimmed := bytes.TrimSpace(stdout)
	if len(trimmed) == 0 {
		return Output{}, false
	}

	var out Output
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return Output{}, false
	}

	return out, true
}
