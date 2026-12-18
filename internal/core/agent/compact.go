package agent

import (
	"strings"

	piagent "github.com/PaienNate/pineagent"
	"github.com/PaienNate/pineagent/ctxutil"

	"auth/internal/core/prompts"
	"auth/internal/llm"
)

// Re-export generic context & compaction types, defaults, and helpers from
// github.com/PaienNate/pineagent/ctxutil so PineCode shares a single source of
// truth with other pineagent consumers.
const (
	DefaultKeepRecentTokens = ctxutil.DefaultKeepRecentTokens
	DefaultReserveTokens    = ctxutil.DefaultReserveTokens
	DefaultThresholdPercent = ctxutil.DefaultThresholdPercent
	DefaultEvictKeepRecent  = ctxutil.DefaultEvictKeepRecent
	DefaultEvictMinBytes    = ctxutil.DefaultEvictMinBytes

	LoopWarnAfter = ctxutil.LoopWarnAfter
	LoopStopAfter = ctxutil.LoopStopAfter
)

type (
	Item       = ctxutil.Item
	Result     = ctxutil.CompactionResult
	LoopGuard  = ctxutil.LoopGuard
	CostBudget = ctxutil.CostBudget
)

func EstimateText(text string) int { return ctxutil.EstimateText(text) }

func EstimateContent(blocks piagent.ContentList) int { return ctxutil.EstimateContent(blocks) }

func EstimateMessage(message piagent.AgentMessage) int { return ctxutil.EstimateMessage(message) }

func EstimateMessages(messages []piagent.AgentMessage) int { return ctxutil.EstimateMessages(messages) }

func ContextTokens(messages []piagent.AgentMessage) int { return ctxutil.ContextTokens(messages) }

func FindCut(items []Item, keepRecentTokens int) (int, bool) {
	return ctxutil.FindCut(items, keepRecentTokens)
}

func IsValidCut(message piagent.AgentMessage) bool { return ctxutil.IsValidCut(message) }

func MessagesOf(items []Item) []piagent.AgentMessage { return ctxutil.MessagesOf(items) }

func ShouldCompact(contextTokens, contextWindow, reserveTokens, thresholdPercent int) bool {
	return ctxutil.ShouldCompact(contextTokens, contextWindow, reserveTokens, thresholdPercent)
}

func EffectiveKeepRecentTokens(contextWindow, requested int) int {
	return ctxutil.EffectiveKeepRecentTokens(contextWindow, requested)
}

func Transcript(items []Item) string { return ctxutil.Transcript(items) }

func TranscriptWithBudget(items []Item, maxBytes int) string {
	return ctxutil.TranscriptWithBudget(items, maxBytes)
}

func WorthFolding(folded []Item, summary string) bool { return ctxutil.WorthFolding(folded, summary) }

func NewLoopGuard() *LoopGuard { return ctxutil.NewLoopGuard() }

func NewCostBudget(limitUSD, initialSpentUSD float64) *CostBudget {
	return ctxutil.NewCostBudget(limitUSD, initialSpentUSD)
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
	totalBudget := ctxutil.DefaultMaxTranscriptTotalBytes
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
			prev = ctxutil.TruncateHeadTailUTF8(prev, maxPrev)
		}
	}

	transcriptBudget := totalBudget - len(prev)
	if transcriptBudget < 8*1024 {
		transcriptBudget = 8 * 1024
	}
	body := ctxutil.TranscriptWithBudget(items, transcriptBudget)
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

// SummaryMessage wraps a summary as the message a replay injects.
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
