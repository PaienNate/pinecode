// Package planmode is the read-only planning phase.
//
// It is the other half of a hand-off: prewalk decides *which* model does the
// work, plan mode decides *when* the work may start. Together they are the
// reference implementation's plan-yolo — plan on the strong model, approve, and
// implement on the cheap one without the plan being a draft the model edited
// into existence after already changing the tree.
//
// Plan mode is selected through the session's agent: the built-in Plan agent
// turns the phase on, and approving a plan switches the session back to Build.
package planmode

import "strings"

// AgentID is the built-in agent whose sessions run in plan mode.
const AgentID = "plan"

// BuildAgentID is the default agent that executes a normal session.
const BuildAgentID = "build"

// EntryType marks the log entry an approval leaves behind. It is not a
// "message", so the replay ignores it.
const EntryType = "plan"

// Active reports whether the session's agent runs the read-only planning phase.
func Active(agentID string) bool {
	return strings.EqualFold(strings.TrimSpace(agentID), AgentID)
}

// DefaultAgent is the agent a new session starts on: Plan when the deployment
// configured sessions to start planning, otherwise Build.
func DefaultAgent(enabled bool) string {
	if enabled {
		return AgentID
	}
	return BuildAgentID
}

// Prompt is injected while plan mode is active.
//
// It is model-facing and English like the rest of the prompt surface. The two
// rules that carry the design are "read-only" and "approval only through
// propose": a model that asks in prose keeps going, and the reader ends up
// answering a question that no longer applies.
const Prompt = `Plan mode is active.

The working tree is READ-ONLY: do not create, edit, delete or rename files under it, and do not run state-changing commands. Only local:// artifacts may be written, and that is where the plan lives.

Write the plan to local://<slug>-plan.md (short kebab-case slug, letters, digits, hyphens). Record findings as you learn them rather than deferring the whole file to the end.

A plan is an execution spec, not a design document. A competent engineer who never saw this conversation must be able to execute it top to bottom with zero design decisions: every choice is in the file. Decision-completeness beats brevity.

- Steps in execution order, grouped by behavior rather than by file. Each step names the exact edit, the existing code to reuse, and the callsites a signature change reaches.
- Risks and edge cases, each with the command that proves it landed.
- Verification: concrete input to expected observable output, not just "build and typecheck". Exact commands with their working directory and prerequisites.

Resolve discoverable facts (paths, signatures, behavior) by reading, not by asking. Ask only about preferences the code cannot answer, and batch those.

When the plan is decision-complete, submit it with the propose tool. Do not ask for approval in prose. After proposing, continue the task unless the plan says otherwise.`

// Approval is what the plan entry records.
type Approval struct {
	Slug  string `json:"slug"`
	Title string `json:"title,omitempty"`
}

// YoloHandoffPrompt is injected for the implementing model right after a
// plan-yolo approval so it knows where the approved plan lives and that full
// tool access has been restored.
func YoloHandoffPrompt(slug string) string {
	planPath := "local://" + slug + "-plan.md"
	return "Plan approved: **" + slug + "**.\n\n" +
		"Read `" + planPath + "`; full tool access restored. Implement plan now, exactly as written, top-to-bottom. Plan choices already made; you did not draft it. Do not request further approval or re-plan.\n\n" +
		"Before ending: re-read plan; confirm every step completed."
}
