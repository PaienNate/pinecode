package agent

import (
	"fmt"
	"strings"

	"auth/internal/llm"
	"auth/internal/piagent"
)

// Defaults for a fold. They mirror the reference implementation: a reserve wide
// enough that the request still has room to answer, and a kept tail wide enough
// that the exchange being answered survives verbatim.
const (
	// DefaultKeepRecentTokens is how much of the newest conversation a fold
	// leaves verbatim.
	DefaultKeepRecentTokens = 20000
	// DefaultReserveTokens is the room a request needs for its own answer.
	DefaultReserveTokens = 16384
	// DefaultThresholdPercent folds only once the context reaches this share of
	// the window, so a session does not pay for a fold it did not need.
	DefaultThresholdPercent = 80

	// DefaultEvictKeepRecent is how many of the newest rereadable tool results
	// stay intact.
	DefaultEvictKeepRecent = 3
	// DefaultEvictMinBytes is the size below which a result is not worth a
	// placeholder.
	DefaultEvictMinBytes = 2000
)

// ShouldCompact reports whether the context is close enough to the window that
// a fold is due.
//
// The gate uses both measures: a share of the window, and the reserve the answer
// needs. Whichever is reached first wins, so a window that is large in absolute
// terms does not wait for its own percentage.
func ShouldCompact(contextTokens, contextWindow, reserveTokens, thresholdPercent int) bool {
	if contextWindow <= 0 || contextTokens <= 0 {
		return false
	}
	if reserveTokens <= 0 {
		reserveTokens = DefaultReserveTokens
	}
	if thresholdPercent <= 0 || thresholdPercent > 100 {
		thresholdPercent = DefaultThresholdPercent
	}

	byPercent := contextWindow * thresholdPercent / 100
	byReserve := contextWindow - reserveTokens
	if byReserve < byPercent {
		byPercent = byReserve
	}
	if byPercent <= 0 {
		byPercent = byReserve
	}

	return contextTokens >= byPercent
}

// Transcript renders the folded messages as plain text for the summarizer.
//
// Plain text rather than the provider's message shape: the summarizer does not
// need tool-call structure, and a text format cannot be rejected by one provider
// for a block another requires.
func Transcript(items []Item) string {
	var b strings.Builder
	for _, item := range items {
		writeTranscriptMessage(&b, item.Message)
	}

	return strings.TrimSpace(b.String())
}

// writeTranscriptMessage writes one message in the summarizer's shape.
func writeTranscriptMessage(b *strings.Builder, message piagent.AgentMessage) {
	switch typed := message.(type) {
	case piagent.UserMessage:
		fmt.Fprintf(b, "\n[user]\n%s\n", strings.TrimSpace(estimateUserText(typed.Content)))

	case piagent.AssistantMessage:
		text := contentText(typed.Content)
		for _, block := range typed.Content {
			call, ok := block.(piagent.ToolCall)
			if !ok {
				continue
			}
			text += fmt.Sprintf("\n(called %s with %s)", call.Name, string(call.Arguments))
		}
		if strings.TrimSpace(text) != "" {
			fmt.Fprintf(b, "\n[assistant]\n%s\n", strings.TrimSpace(text))
		}

	case piagent.ToolResultMessage:
		text := contentText(typed.Content)
		if len(text) > 4000 {
			text = text[:4000] + "\n...truncated for the summary..."
		}
		fmt.Fprintf(b, "\n[%s result]\n%s\n", typed.ToolName, strings.TrimSpace(text))
	}
}

// estimateUserText is the readable text of a user body.
func estimateUserText(content piagent.UserContent) string {
	switch typed := content.(type) {
	case piagent.UserText:
		return string(typed)
	case piagent.UserBlocks:
		return contentText(piagent.ContentList(typed))
	}

	return ""
}

// summarizationPrompt instructs the summarizer.
//
// The section list is the reference implementation's, because it is what makes
// a summary usable by the next turn: goals and constraints first, then what is
// done and what is not, then the exact names needed to continue.
const summarizationPrompt = `You are compacting the conversation history of a coding agent so the session can continue in a smaller context window.

Write a structured checkpoint summary that another model will use to continue the work. Use this EXACT format:

## Goal
[What the user is trying to accomplish. More than one item when the session covered several tasks.]

## Constraints & Preferences
- [Constraints, preferences or requirements the user stated]
- [Or "(none)" if none were mentioned]

## Progress
### Done
- [x] [Completed work]

### In Progress
- [ ] [Work underway]

### Blocked
- [Anything preventing progress, if any]

## Key Decisions
- **[Decision]**: [Brief rationale]

## Next Steps
1. [Ordered list of what should happen next]

## Critical Context
- [Data, examples or references needed to continue]
- [Or "(none)" if not applicable]

Keep each section concise. Preserve exact file paths, function names, commands and error messages. Do not invent facts that are not in the transcript.`

// updateSummarizationPrompt is used when the conversation already carries a
// summary: the fold extends it instead of replacing it.
const updateSummarizationPrompt = `You are compacting more of a coding agent's conversation. A previous summary of the earlier part is provided first, followed by the new messages to fold in.

Update the existing summary with the new information. RULES:
- PRESERVE all existing information from the previous summary
- ADD new progress, decisions and context from the new messages
- MOVE items from "In Progress" to "Done" when they are finished
- Keep the exact section format below

## Goal
## Constraints & Preferences
## Progress
### Done
### In Progress
### Blocked
## Key Decisions
## Next Steps
## Critical Context

Keep each section concise. Preserve exact file paths, function names, commands and error messages. Do not invent facts.`

// SummaryRequest builds the messages sent to the summarizer.
//
// previousSummary is the summary this fold extends, when the conversation was
// already folded once; empty starts a fresh one.
func SummaryRequest(items []Item, previousSummary string) []llm.Message {
	system := summarizationPrompt
	body := Transcript(items)
	if strings.TrimSpace(previousSummary) != "" {
		system = updateSummarizationPrompt
		body = "<previous-summary>\n" + strings.TrimSpace(previousSummary) + "\n</previous-summary>\n\n" +
			"<new-messages>\n" + body + "\n</new-messages>"
	}

	return []llm.Message{
		{Role: llm.RoleSystem, Content: system},
		{Role: llm.RoleUser, Content: body},
	}
}

// Result is one finished fold.
type Result struct {
	// EntryID is the compaction entry that recorded the fold.
	EntryID string
	// Summary is the text the next request opens with.
	Summary string
	// FirstKeptEntryID is the entry a replay starts at.
	FirstKeptEntryID string
	// TokensBefore is the estimated size the fold replaced, for the reader.
	TokensBefore int
	// Folded is how many messages went into the summary.
	Folded int
}

// SummaryMessage wraps a summary as the message a replay injects.
//
// It is a user message on purpose: a system message would be folded into the
// request's instructions field by the Responses API, which hoists it above the
// conversation it is supposed to stand in for.
func SummaryMessage(summary string) piagent.AgentMessage {
	return piagent.UserMessage{
		Content: piagent.UserText("<conversation-summary>\n" + strings.TrimSpace(summary) + "\n</conversation-summary>"),
	}
}

// WorthFolding reports whether a summary is smaller than the messages it would
// replace.
//
// A structured summary has a fixed cost of its own, so folding a handful of
// short messages into one makes the context larger, not smaller. Such a fold
// buys nothing and loses detail, so it is refused.
func WorthFolding(folded []Item, summary string) bool {
	if len(folded) == 0 {
		return false
	}

	return EstimateText(summary) < EstimateMessages(MessagesOf(folded))
}
