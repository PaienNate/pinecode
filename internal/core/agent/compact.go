package agent

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"auth/internal/core/piagent"
	"auth/internal/core/prompts"
	"auth/internal/llm"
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
	// Cap reserveTokens to at most half the window so small-window models
	// (<= 16384 tokens) never compute byReserve <= 0 and compact every turn.
	if maxReserve := contextWindow / 2; maxReserve > 0 && reserveTokens > maxReserve {
		reserveTokens = maxReserve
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
		byPercent = 1
	}

	return contextTokens >= byPercent
}

// EffectiveKeepRecentTokens scales the kept-tail budget to at most 25% of the
// model's context window so small-window models do not retain a 20K tail that
// still exceeds the window after compaction.
func EffectiveKeepRecentTokens(contextWindow, requested int) int {
	if requested <= 0 {
		requested = DefaultKeepRecentTokens
	}
	if contextWindow > 0 {
		if capTokens := contextWindow / 4; capTokens > 0 && requested > capTokens {
			return capTokens
		}
	}
	return requested
}

const (
	// Per-message and total byte caps for the plain-text transcript handed to
	// the compaction summarizer, so an oversized paste or huge session cannot
	// overflow the summarizer itself.
	maxTranscriptUserBytes       = 16 * 1024
	maxTranscriptAssistantBytes  = 16 * 1024
	maxTranscriptToolArgBytes    = 4000
	maxTranscriptToolResultBytes = 4000
	maxTranscriptTotalBytes      = 256 * 1024
)

// Transcript renders the folded messages as plain text for the summarizer.
//
// Plain text rather than the provider's message shape: the summarizer does not
// need tool-call structure, and a text format cannot be rejected by one provider
// for a block another requires.
func Transcript(items []Item) string {
	return TranscriptWithBudget(items, maxTranscriptTotalBytes)
}

// TranscriptWithBudget renders the folded messages as plain text bounded to at
// most maxBytes UTF-8 bytes so the summarizer request fits smaller context windows.
func TranscriptWithBudget(items []Item, maxBytes int) string {
	if maxBytes <= 0 || maxBytes > maxTranscriptTotalBytes {
		maxBytes = maxTranscriptTotalBytes
	}
	var b strings.Builder
	for _, item := range items {
		writeTranscriptMessage(&b, item.Message)
	}

	out := strings.TrimSpace(b.String())
	if len(out) > maxBytes {
		out = truncateHeadTailUTF8(out, maxBytes)
	}
	return out
}

// writeTranscriptMessage writes one message in the summarizer's shape.
func writeTranscriptMessage(b *strings.Builder, message piagent.AgentMessage) {
	switch typed := message.(type) {
	case piagent.UserMessage:
		text := truncateUTF8(strings.TrimSpace(estimateUserText(typed.Content)), maxTranscriptUserBytes)
		fmt.Fprintf(b, "\n[user]\n%s\n", text)

	case piagent.AssistantMessage:
		text := truncateUTF8(strings.TrimSpace(contentText(typed.Content)), maxTranscriptAssistantBytes)
		var textSb84 strings.Builder
		for _, block := range typed.Content {
			call, ok := block.(piagent.ToolCall)
			if !ok {
				continue
			}
			args := truncateUTF8(string(call.Arguments), maxTranscriptToolArgBytes)
			fmt.Fprintf(&textSb84, "\n(called %s with %s)", call.Name, args)
		}
		text += textSb84.String()
		if strings.TrimSpace(text) != "" {
			fmt.Fprintf(b, "\n[assistant]\n%s\n", strings.TrimSpace(text))
		}

	case piagent.ToolResultMessage:
		text := truncateUTF8(contentText(typed.Content), maxTranscriptToolResultBytes)
		fmt.Fprintf(b, "\n[%s result]\n%s\n", typed.ToolName, strings.TrimSpace(text))
	}
}

func truncateUTF8(text string, limit int) string {
	if limit <= 0 || len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "\n...truncated for the summary..."
}

func truncateHeadTailUTF8(text string, limit int) string {
	if limit <= 0 || len(text) <= limit {
		return text
	}
	headLimit := limit / 2
	tailLimit := limit - headLimit
	headEnd := headLimit
	for headEnd > 0 && !utf8.RuneStart(text[headEnd]) {
		headEnd--
	}
	tailStart := len(text) - tailLimit
	for tailStart < len(text) && !utf8.RuneStart(text[tailStart]) {
		tailStart++
	}
	if headEnd >= tailStart {
		return text
	}
	return fmt.Sprintf("%s\n\n...[%d bytes omitted for the summary]...\n\n%s",
		strings.TrimRight(text[:headEnd], "\r\n"),
		tailStart-headEnd,
		strings.TrimLeft(text[tailStart:], "\r\n"),
	)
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
	return SummaryRequestWithBudget(items, previousSummary, 0)
}

// SummaryRequestWithBudget builds the summarizer request scaled to contextWindow
// (when positive) so compaction cannot itself overflow a smaller model's window,
// and bounds previousSummary so repeated folds cannot grow unboundedly.
func SummaryRequestWithBudget(items []Item, previousSummary string, contextWindow int) []llm.Message {
	system := prompts.Default("summary")
	totalBudget := maxTranscriptTotalBytes
	if contextWindow > 0 {
		// Conservative ~2 bytes/token (covers CJK, JSON, and code) at ~50% of
		// the model window, leaving ample room for system prompt and output.
		scaled := contextWindow * 2
		if scaled < 16*1024 {
			scaled = 16 * 1024
		}
		if scaled < totalBudget {
			totalBudget = scaled
		}
	}

	prev := strings.TrimSpace(previousSummary)
	if prev != "" {
		maxPrev := totalBudget / 4
		if maxPrev < 4096 {
			maxPrev = 4096
		}
		if len(prev) > maxPrev {
			prev = truncateHeadTailUTF8(prev, maxPrev)
		}
	}

	transcriptBudget := totalBudget - len(prev)
	if transcriptBudget < 8*1024 {
		transcriptBudget = 8 * 1024
	}
	body := TranscriptWithBudget(items, transcriptBudget)
	if prev != "" {
		system = prompts.Default("summary-update")
		body = "<previous-summary>\n" + prev + "\n</previous-summary>\n\n" +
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
	return SummaryMessageWithBackground(summary, files, "")
}

// SummaryMessageWithBackground wraps a compaction summary together with its
// tracked file operations and any active or unconsumed background jobs so the
// model retains full awareness of running servers/builds after compaction.
func SummaryMessageWithBackground(summary string, files FileOperations, backgroundWork string) piagent.AgentMessage {
	body := strings.TrimSpace(summary) + files.Render()
	if bg := strings.TrimSpace(backgroundWork); bg != "" {
		body += "\n\n<background-work>\n" + bg + "\n</background-work>"
	}
	return piagent.UserMessage{
		Content: piagent.UserText(
			"<conversation-summary>\n" + body + "\n</conversation-summary>",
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
