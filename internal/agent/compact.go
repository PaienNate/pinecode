package agent

import (
	"fmt"
	"strings"

	"auth/internal/llm"
	"auth/internal/piagent"
	"auth/internal/prompts"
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
		var textSb84 strings.Builder
		for _, block := range typed.Content {
			call, ok := block.(piagent.ToolCall)
			if !ok {
				continue
			}
			textSb84.WriteString(fmt.Sprintf("\n(called %s with %s)", call.Name, string(call.Arguments)))
		}
		text += textSb84.String()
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

// SummaryRequest builds the messages sent to the summarizer.
//
// previousSummary is the summary this fold extends, when the conversation was
// already folded once; empty starts a fresh one.
func SummaryRequest(items []Item, previousSummary string) []llm.Message {
	system := prompts.Default("summary")
	body := Transcript(items)
	if strings.TrimSpace(previousSummary) != "" {
		system = prompts.Default("summary-update")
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
//
// The file operations ride along inside the same message rather than in one of
// their own. A summary and the files it covers are one fact about one prefix: a
// replay that carried the summary without them, or them without it, would be
// describing a conversation that never happened.
func SummaryMessage(summary string, files FileOperations) piagent.AgentMessage {
	return piagent.UserMessage{
		Content: piagent.UserText(
			"<conversation-summary>\n" + strings.TrimSpace(summary) + files.Render() + "\n</conversation-summary>",
		),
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
