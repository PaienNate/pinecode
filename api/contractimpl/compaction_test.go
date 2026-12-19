package contractimpl

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/core/agent"
	"auth/internal/llm"
	"auth/model"
	"auth/service/session"
)

// newCompactionDB opens a throwaway database with the tables a fold touches.
func newCompactionDB(t *testing.T) *gorm.DB {
	t.Helper()

	path := filepath.Join(t.TempDir(), "compaction.db")
	handle, err := gorm.Open(gormlite.Open(path), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		if pool, poolErr := handle.DB(); poolErr == nil {
			_ = pool.Close()
		}
	})

	if err := handle.AutoMigrate(&model.TurnSnapshot{}, &model.SessionModel{}, &model.PromptOverrideModel{}, &model.SessionEntryModel{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := handle.Create(&model.SessionModel{ID: "ses_test", Directory: t.TempDir()}).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}

	return handle
}

// appendMessage stores one message under a known entry id.
func appendMessage(t *testing.T, db *gorm.DB, id string, message piagent.AgentMessage) {
	t.Helper()

	encoded, err := piagent.EncodeAgentMessage(message)
	if err != nil {
		t.Fatalf("encode %s: %v", id, err)
	}
	if err := session.Append(db, "ses_test", session.Entry{ID: id, Type: "message", Data: encoded}); err != nil {
		t.Fatalf("append %s: %v", id, err)
	}
}

// appendFold records a compaction entry the way runCompaction does.
func appendFold(t *testing.T, db *gorm.DB, id, summary, firstKept string) {
	t.Helper()

	if err := session.Append(db, "ses_test", session.Entry{
		ID:   id,
		Type: "compaction",
		Data: compactionData{
			Summary:          summary,
			FirstKeptEntryID: firstKept,
			TokensBefore:     1234,
			Status:           "completed",
		},
	}); err != nil {
		t.Fatalf("append fold %s: %v", id, err)
	}
}

func TestReplayMessagesHonoursAFold(t *testing.T) {
	db := newCompactionDB(t)

	appendMessage(t, db, "ent_a", piagent.UserMessage{Content: piagent.UserText("old question")})
	appendMessage(t, db, "ent_b", piagent.AssistantMessage{Content: piagent.ContentList{piagent.TextContent{Text: "old answer"}}})
	appendMessage(t, db, "ent_c", piagent.UserMessage{Content: piagent.UserText("new question")})
	appendMessage(t, db, "ent_d", piagent.AssistantMessage{Content: piagent.ContentList{piagent.TextContent{Text: "new answer"}}})

	appendFold(t, db, "cmp_1", "## Goal\nold work", "ent_c")

	messages, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}

	if len(messages) != 3 {
		t.Fatalf("replayed %d messages, want 3 (summary plus the kept pair): %v", len(messages), messages)
	}

	// The summary opens the replay and is a user message: a system message would
	// be folded into the Responses API's instructions and hoisted out of order.
	summary := messages[0]
	if summary.Role() != "user" {
		t.Fatalf("summary role = %q, want user", summary.Role())
	}
	if !strings.Contains(agentSummaryText(summary), "old work") {
		t.Errorf("the summary text is missing from the replay: %v", summary)
	}

	// The folded messages are gone; the kept ones survive in order.
	if strings.Contains(agentSummaryText(messages[1]), "old question") {
		t.Error("a folded message was replayed")
	}
	if !strings.Contains(agentSummaryText(messages[1]), "new question") {
		t.Errorf("the kept boundary message is missing: %v", messages[1])
	}
}

// A fold that keeps nothing points at its own entry, so the replay after it
// starts clean.
func TestReplayMessagesHonoursARetainNoneFold(t *testing.T) {
	db := newCompactionDB(t)

	appendMessage(t, db, "ent_a", piagent.UserMessage{Content: piagent.UserText("gone")})
	appendFold(t, db, "cmp_1", "## Goal\nnothing kept", "cmp_1")
	appendMessage(t, db, "ent_b", piagent.UserMessage{Content: piagent.UserText("after")})

	messages, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}

	if len(messages) != 2 {
		t.Fatalf("replayed %d messages, want the summary and one message: %v", len(messages), messages)
	}
	if strings.Contains(agentSummaryText(messages[1]), "gone") {
		t.Error("a message before the retain-none fold was replayed")
	}
	if !strings.Contains(agentSummaryText(messages[1]), "after") {
		t.Error("a message after the fold was lost")
	}
}

// A session folded twice replays from the newest boundary only, and carries the
// newest summary: earlier summaries are already folded into it.
func TestReplayMessagesUsesTheNewestFold(t *testing.T) {
	db := newCompactionDB(t)

	appendMessage(t, db, "ent_a", piagent.UserMessage{Content: piagent.UserText("first")})
	appendMessage(t, db, "ent_b", piagent.UserMessage{Content: piagent.UserText("second")})
	appendMessage(t, db, "ent_c", piagent.UserMessage{Content: piagent.UserText("third")})

	appendFold(t, db, "cmp_1", "summary one", "ent_b")
	appendFold(t, db, "cmp_2", "summary two", "ent_c")

	messages, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}
	if len(messages) != 2 {
		t.Fatalf("replayed %d messages, want 2: %v", len(messages), messages)
	}
	if !strings.Contains(agentSummaryText(messages[0]), "summary two") {
		t.Errorf("the newest summary was not used: %v", messages[0])
	}
}

// A session that was never folded replays whole, with no injected summary.
func TestReplayMessagesWithoutAFold(t *testing.T) {
	db := newCompactionDB(t)

	appendMessage(t, db, "ent_a", piagent.UserMessage{Content: piagent.UserText("hello")})

	messages, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}
	if len(messages) != 1 || messages[0].Role() != "user" {
		t.Fatalf("messages = %v, want the one stored message", messages)
	}
}

// A messy log must not make the window point at nothing: an unreadable fold is
// skipped rather than trusted.
func TestCompactionWindowSkipsAnUnfinishedFold(t *testing.T) {
	rows := []model.SessionEntryModel{
		{ID: "ent_a", Type: "message"},
		{ID: "cmp_1", Type: "compaction", Data: mustJSON(t, compactionData{
			Summary:          "half written",
			FirstKeptEntryID: "ent_a",
			Status:           "running",
		})},
	}

	fold := compactionWindow(rows)
	if fold.Start != 0 || fold.Summary != "" {
		t.Fatalf("window = (%d, %q), want (0, \"\")", fold.Start, fold.Summary)
	}
}

// Trimming for a replay limit never splits a tool call from its result.
func TestTrimReplayKeepsToolCallsWithTheirResults(t *testing.T) {
	messages := []piagent.AgentMessage{
		piagent.UserMessage{Content: piagent.UserText("one")},
		piagent.AssistantMessage{Content: piagent.ContentList{piagent.TextContent{Text: "a"}}},
		piagent.ToolResultMessage{ToolCallID: "c1", ToolName: "read", Content: piagent.ContentList{piagent.TextContent{Text: "r"}}},
		piagent.UserMessage{Content: piagent.UserText("two")},
		piagent.AssistantMessage{Content: piagent.ContentList{piagent.TextContent{Text: "b"}}},
	}

	trimmed := trimReplay(messages, 3)
	if len(trimmed) != 2 {
		t.Fatalf("trimmed to %d messages, want the last user turn (2): %v", len(trimmed), trimmed)
	}
	if trimmed[0].Role() != "user" {
		t.Fatalf("trim started at %q, want a user message", trimmed[0].Role())
	}
	if agentSummaryText(trimmed[0]) != "two" {
		t.Errorf("trim kept the wrong turn: %v", trimmed[0])
	}
}

func TestReplayStripsLegacySyntheticACPTools(t *testing.T) {
	db := newCompactionDB(t)
	appendMessage(t, db, "ent_u1", piagent.UserMessage{Content: piagent.UserText("hello")})
	appendMessage(t, db, "ent_a1", piagent.AssistantMessage{
		StopReason: piagent.StopStop,
		Content: piagent.ContentList{
			piagent.TextContent{Text: "done"},
			piagent.ToolCall{ID: "acp_call_1", Name: "edit", Arguments: json.RawMessage(`{"path":"a.go"}`)},
			piagent.ToolCall{ID: "call_real", Name: "read", Arguments: json.RawMessage(`{"path":"b.go"}`)},
		},
	})
	appendMessage(t, db, "ent_tr_acp", piagent.ToolResultMessage{
		ToolCallID: "acp_call_1",
		ToolName:   "edit",
		Content:    piagent.ContentList{piagent.TextContent{Text: strings.Repeat("diff", 10000)}},
	})
	appendMessage(t, db, "ent_tr_real", piagent.ToolResultMessage{
		ToolCallID: "call_real",
		ToolName:   "read",
		Content:    piagent.ContentList{piagent.TextContent{Text: "package b"}},
	})

	replayed, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}
	if len(replayed) != 3 {
		t.Fatalf("replayed %d messages, want 3 (user + assistant + real toolResult)", len(replayed))
	}
	asst, ok := replayed[1].(piagent.AssistantMessage)
	if !ok {
		t.Fatalf("replayed[1] = %T, want AssistantMessage", replayed[1])
	}
	if len(asst.Content) != 2 {
		t.Fatalf("assistant content len = %d, want 2 (text + real toolCall)", len(asst.Content))
	}
	tr, ok := replayed[2].(piagent.ToolResultMessage)
	if !ok || tr.ToolCallID != "call_real" {
		t.Fatalf("replayed[2] = %#v, want call_real toolResult", replayed[2])
	}
}

// agentSummaryText is the readable text of a message, for assertions.
func agentSummaryText(message piagent.AgentMessage) string {
	switch typed := message.(type) {
	case piagent.UserMessage:
		if text, ok := typed.Content.(piagent.UserText); ok {
			return string(text)
		}
	case piagent.AssistantMessage:
		for _, block := range typed.Content {
			if text, ok := block.(piagent.TextContent); ok {
				return text.Text
			}
		}
	}

	return ""
}

// A fold is only worth making if the replay it leaves behind is smaller. This
// measures the saving on a long session without spending a model call.
func TestReplayAfterAFoldIsMuchSmaller(t *testing.T) {
	db := newCompactionDB(t)

	// Twelve turns of real size, which is what a working session looks like.
	ids := make([]string, 0, 24)
	for index := range 12 {
		userID := fmt.Sprintf("ent_u%d", index)
		answerID := fmt.Sprintf("ent_a%d", index)
		appendMessage(t, db, userID, piagent.UserMessage{
			Content: piagent.UserText(strings.Repeat("question ", 1000)),
		})
		appendMessage(t, db, answerID, piagent.AssistantMessage{
			Content: piagent.ContentList{piagent.TextContent{Text: strings.Repeat("answer ", 1000)}},
		})
		ids = append(ids, userID, answerID)
	}

	before, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}
	beforeTokens := agentEstimate(before)

	// Fold everything but the newest turn, the way a budget fold would.
	appendFold(t, db, "cmp_1", "## Goal\nsummary", ids[len(ids)-2])

	after, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}
	afterTokens := agentEstimate(after)

	if afterTokens*4 >= beforeTokens {
		t.Fatalf("the replay after the fold is %d tokens, not much smaller than %d", afterTokens, beforeTokens)
	}
	if len(after) > 4 {
		t.Fatalf("the replay kept %d messages, want the summary and the last turn", len(after))
	}
}

// agentEstimate is the token estimate of a message list, for assertions.
func agentEstimate(messages []piagent.AgentMessage) int {
	total := 0
	for _, message := range messages {
		total += agent.EstimateMessage(message)
	}

	return total
}

// fakeSummarizer stands in for the model a fold asks for a summary.
type fakeSummarizer struct {
	calls   int
	summary string
}

func (f *fakeSummarizer) Complete(_ context.Context, _ []llm.Message, _ []llm.ToolDefinition) (*llm.Response, error) {
	f.calls++

	return &llm.Response{Content: f.summary}, nil
}

func (f *fakeSummarizer) Stream(
	ctx context.Context,
	messages []llm.Message,
	tools []llm.ToolDefinition,
	onChunk func(llm.StreamChunk),
) (*llm.Response, error) {
	return f.Complete(ctx, messages, tools)
}

// A conversation of ordinary questions ends each run without ever reaching
// PrepareNextTurn, so the check before a new request is the only place the
// automatic trigger can fire for it. This guards that half.
func TestCompactBeforePromptFoldsAConversationOverTheThreshold(t *testing.T) {
	db := newCompactionDB(t)

	// Three exchanges of real size: enough to pass both the 80% gate and the
	// reserve on the small window the test asks for.
	for index := range 3 {
		appendMessage(t, db, fmt.Sprintf("ent_u%d", index), piagent.UserMessage{
			Content: piagent.UserText(strings.Repeat("x", 8000)),
		})
		appendMessage(t, db, fmt.Sprintf("ent_a%d", index), piagent.AssistantMessage{
			Content: piagent.ContentList{piagent.TextContent{Text: strings.Repeat("y", 8000)}},
		})
	}

	summarizer := &fakeSummarizer{summary: "## Goal\nthe work"}
	compactBeforePrompt(context.Background(), db, "ses_test", summarizer, "mock", "test-model",
		20000, agent.DefaultReserveTokens, agent.DefaultThresholdPercent, 2500)

	if summarizer.calls != 1 {
		t.Fatalf("the summarizer was called %d times, want once", summarizer.calls)
	}

	rows, err := session.ListEntries(db, "ses_test", "asc", 0)
	if err != nil {
		t.Fatalf("list entries: %v", err)
	}
	folds := 0
	for _, row := range rows {
		if row.Type == "compaction" {
			folds++
		}
	}
	if folds != 1 {
		t.Fatalf("appended %d compaction entries, want 1", folds)
	}

	messages, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}
	if len(messages) == 0 || messages[0].Role() != "user" {
		t.Fatalf("the replay does not open with the summary: %v", messages)
	}
	if !strings.Contains(agentSummaryText(messages[0]), "the work") {
		t.Errorf("the summary is missing from the replay: %v", messages[0])
	}
}

func TestReplayClearsStalePreCompactionUsageOnKeptTail(t *testing.T) {
	db := newCompactionDB(t)

	appendMessage(t, db, "ent_u1", piagent.UserMessage{Content: piagent.UserText("early")})
	appendMessage(t, db, "ent_a1", piagent.AssistantMessage{
		Content: piagent.ContentList{piagent.TextContent{Text: "early reply"}},
		Usage:   piagent.Usage{Input: 150_000, Output: 500},
	})
	appendMessage(t, db, "ent_u2", piagent.UserMessage{Content: piagent.UserText("recent question")})
	appendMessage(t, db, "ent_a2", piagent.AssistantMessage{
		Content: piagent.ContentList{piagent.TextContent{Text: "recent answer"}},
		Usage:   piagent.Usage{Input: 175_000, Output: 400},
	})
	appendFold(t, db, "cmp_1", "## Goal\nshort summary", "ent_u2")

	replayed, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}
	if got := agent.ContextTokens(replayed); got > 5_000 {
		t.Fatalf("ContextTokens after compaction = %d, want small re-estimated value (stale pre-compaction Usage.Input was not cleared)", got)
	}

	summarizer := &fakeSummarizer{summary: "should not be called"}
	compactBeforePrompt(context.Background(), db, "ses_test", summarizer, "mock", "test-model",
		200_000, agent.DefaultReserveTokens, agent.DefaultThresholdPercent, agent.DefaultKeepRecentTokens)
	if summarizer.calls != 0 {
		t.Fatalf("compactBeforePrompt called summarizer %d times immediately after compaction", summarizer.calls)
	}
}

func TestReplayDropsLeadingOrphanToolResult(t *testing.T) {
	db := newCompactionDB(t)

	appendMessage(t, db, "ent_tr_orphan", piagent.ToolResultMessage{
		ToolCallID: "call_missing",
		ToolName:   "read",
		Content:    piagent.ContentList{piagent.TextContent{Text: "orphan output"}},
	})
	appendMessage(t, db, "ent_u1", piagent.UserMessage{Content: piagent.UserText("next turn")})

	replayed, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}
	if len(replayed) != 1 || replayed[0].Role() != "user" {
		t.Fatalf("replayed = %#v, want leading orphan toolResult dropped", replayed)
	}
}

// A conversation well inside the window is left alone: a fold costs a model
// call and detail the reader still needs.
func TestCompactBeforePromptLeavesASmallConversationAlone(t *testing.T) {
	db := newCompactionDB(t)
	appendMessage(t, db, "ent_u0", piagent.UserMessage{Content: piagent.UserText("hello")})
	appendMessage(t, db, "ent_a0", piagent.AssistantMessage{Content: piagent.ContentList{piagent.TextContent{Text: "hi"}}})

	summarizer := &fakeSummarizer{summary: "## Goal\nnothing"}
	compactBeforePrompt(context.Background(), db, "ses_test", summarizer, "mock", "test-model",
		200000, agent.DefaultReserveTokens, agent.DefaultThresholdPercent, agent.DefaultKeepRecentTokens)

	if summarizer.calls != 0 {
		t.Fatalf("the summarizer was called %d times on a small conversation", summarizer.calls)
	}
}

func TestCompactBeforePromptExcludingPreservesIncomingPromptWithoutDuplication(t *testing.T) {
	db := newCompactionDB(t)
	appendMessage(t, db, "ent_u0", piagent.UserMessage{Content: piagent.UserText("prior question " + strings.Repeat("a", 8_000))})
	appendMessage(t, db, "ent_a0", piagent.AssistantMessage{
		Content: piagent.ContentList{piagent.TextContent{Text: "prior answer " + strings.Repeat("b", 60_000)}},
		Usage:   piagent.Usage{Input: 25_000, Output: 5_000},
	})
	// Simulate claimPrompts appending the incoming prompt before compactBeforePrompt runs.
	appendMessage(t, db, "ent_u_incoming", piagent.UserMessage{Content: piagent.UserText("brand new incoming notice")})

	exclude := map[string]bool{"ent_u_incoming": true}

	// Case 1: window is large enough that compaction does not trigger -> returns false,
	// and replayMessagesExcluding omits ent_u_incoming so agent.Prompt won't send it twice.
	noopSummarizer := &fakeSummarizer{summary: "unused"}
	if compacted := compactBeforePromptExcluding(
		context.Background(), db, "ses_test", noopSummarizer, "mock", "test-model",
		200_000, agent.DefaultReserveTokens, agent.DefaultThresholdPercent, agent.DefaultKeepRecentTokens,
		exclude, "ent_u_incoming", 500,
	); compacted {
		t.Fatalf("expected compacted=false on large window")
	}
	if noopSummarizer.calls != 0 {
		t.Fatalf("summarizer called %d times on large window", noopSummarizer.calls)
	}
	preTurn, err := replayMessagesExcluding(db, "ses_test", exclude)
	if err != nil {
		t.Fatalf("replayMessagesExcluding: %v", err)
	}
	if len(preTurn) != 2 {
		t.Fatalf("replayMessagesExcluding len = %d, want 2 (prior turn only)", len(preTurn))
	}

	// Case 2: tight window triggers a forced retain-none fold of prior history
	// (ent_a0 alone exceeds keepRecent). The current turn replay must contain only
	// the summary (excluding ent_u_incoming), while a subsequent full replay (next
	// turn / reload) must still retain ent_u_incoming via firstPendingID.
	summarizer := &fakeSummarizer{summary: "## Goal\nfolded prior history"}
	if compacted := compactBeforePromptExcluding(
		context.Background(), db, "ses_test", summarizer, "mock", "test-model",
		30_000, 4_000, agent.DefaultThresholdPercent, 20_000,
		exclude, "ent_u_incoming", 500,
	); !compacted {
		t.Fatalf("expected compacted=true on tight window")
	}
	if summarizer.calls != 1 {
		t.Fatalf("summarizer calls = %d, want 1", summarizer.calls)
	}
	afterFoldCurrentTurn, err := replayMessagesExcluding(db, "ses_test", exclude)
	if err != nil {
		t.Fatalf("replayMessagesExcluding after fold: %v", err)
	}
	if len(afterFoldCurrentTurn) != 1 || !strings.Contains(agentSummaryText(afterFoldCurrentTurn[0]), "folded prior history") {
		t.Fatalf("current turn replay after fold = %#v, want summary only without incoming prompt", afterFoldCurrentTurn)
	}
	nextTurnReplay, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages next turn: %v", err)
	}
	if len(nextTurnReplay) != 2 {
		t.Fatalf("next turn replay len = %d, want 2 (summary + incoming prompt); got %#v", len(nextTurnReplay), nextTurnReplay)
	}
	if u, ok := nextTurnReplay[1].(piagent.UserMessage); !ok || u.Content != piagent.UserText("brand new incoming notice") {
		t.Fatalf("next turn replay[1] = %#v, want incoming prompt preserved", nextTurnReplay[1])
	}
}

// Reproduces the single-turn giant tool-result scenario: the newest tool result
// alone exceeds keepRecentTokens, so FindCut cannot keep any tail. autoCompact
// must fall back to a forced fold rather than silently returning nil and letting
// the next provider request crash with HTTP 400.
func TestAutoCompactForcesFoldWhenTailExceedsKeepRecent(t *testing.T) {
	db := newCompactionDB(t)

	appendMessage(t, db, "ent_u1", piagent.UserMessage{Content: piagent.UserText("inspect opencode db")})
	appendMessage(t, db, "ent_a1", piagent.AssistantMessage{
		Content: piagent.ContentList{
			piagent.ToolCall{ID: "c1", Name: "shell", Arguments: json.RawMessage(`{"command":"python3 ..."}`)},
		},
		Usage: piagent.Usage{Input: 1000, Output: 100},
	})
	hugeToolResult := piagent.ToolResultMessage{
		ToolCallID: "c1",
		ToolName:   "shell",
		Content:    piagent.ContentList{piagent.TextContent{Text: strings.Repeat("x", 120_000)}},
	}
	appendMessage(t, db, "ent_tr1", hugeToolResult)

	turnMessages := []piagent.AgentMessage{
		piagent.SystemMessage{Content: "base system prompt"},
		piagent.UserMessage{Content: piagent.UserText("inspect opencode db")},
		piagent.AssistantMessage{
			Content: piagent.ContentList{
				piagent.ToolCall{ID: "c1", Name: "shell", Arguments: json.RawMessage(`{"command":"python3 ..."}`)},
			},
			Usage: piagent.Usage{Input: 1000, Output: 100},
		},
		hugeToolResult,
	}

	summarizer := &fakeSummarizer{summary: "## Goal\ncompacted oversized tool turn"}
	update, err := autoCompact(
		context.Background(), db, "ses_test", summarizer, "mock", "test-model",
		30_000, 4_000, agent.DefaultThresholdPercent, 20_000,
		piagent.AgentTurnContext{Context: piagent.AgentContext{Messages: turnMessages}},
	)
	if err != nil {
		t.Fatalf("autoCompact: %v", err)
	}
	if summarizer.calls != 1 {
		t.Fatalf("summarizer calls = %d, want 1", summarizer.calls)
	}
	if update == nil || update.Context == nil {
		t.Fatalf("expected autoCompact to return compacted context update, got nil")
	}
	if len(update.Context.Messages) != 2 {
		t.Fatalf("compacted messages = %d, want 2 (system prompt + summary)", len(update.Context.Messages))
	}
	if !strings.Contains(agentSummaryText(update.Context.Messages[1]), "compacted oversized tool turn") {
		t.Fatalf("expected summary message after forced fold, got %#v", update.Context.Messages[1])
	}
}

func TestModelResolverImageRefusal(t *testing.T) {
	prov := model.ProviderModel{ID: "prv_1", Name: "dafeiyu", Type: "openai", Enabled: true}
	r := newModelResolver([]model.ProviderModel{prov}, "")

	r.setCurrentTarget(piagent.ModelRef{ID: "deepseek-chat", Provider: prov.ID, API: "openai"}, "")
	if err := r.imageRefusal(); err == nil {
		t.Fatalf("expected imageRefusal to reject text-only model deepseek-chat")
	}

	r.setCurrentTarget(piagent.ModelRef{ID: "unknown-text-model", Provider: prov.ID, API: "openai"}, "")
	if err := r.imageRefusal(); err == nil {
		t.Fatalf("expected imageRefusal to reject unmarked unknown model")
	}

	r.setCurrentTarget(piagent.ModelRef{ID: "gpt-4o", Provider: prov.ID, API: "openai"}, "")
	if err := r.imageRefusal(); err != nil {
		t.Fatalf("expected imageRefusal to allow multimodal model gpt-4o, got %v", err)
	}

	r.setCurrentTarget(piagent.ModelRef{ID: "custom-acp", Provider: prov.ID, API: "acp"}, "")
	if err := r.imageRefusal(); err != nil {
		t.Fatalf("expected imageRefusal to allow acp model, got %v", err)
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()

	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	return string(encoded)
}

// An ACP turn's Usage.Input is the ACP agent's own internal context size, not
// the PineCode transcript's. Replaying after switching back to a regular model
// must estimate from the actual messages instead of trusting that anchor.
func TestReplayIgnoresACPUsageAnchorAfterSwitchingModel(t *testing.T) {
	db := newCompactionDB(t)

	appendMessage(t, db, "ent_u1", piagent.UserMessage{Content: piagent.UserText("question")})
	appendMessage(t, db, "ent_acp", piagent.AssistantMessage{
		API:     "acp",
		Content: piagent.ContentList{piagent.TextContent{Text: "short answer"}},
		Usage:   piagent.Usage{Input: 990_000, Output: 300},
	})

	replayed, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}
	if got := agent.ContextTokens(replayed); got > 5_000 {
		t.Fatalf("ContextTokens = %d, want transcript estimate (ACP internal usage anchor leaked)", got)
	}

	summarizer := &fakeSummarizer{summary: "should not be called"}
	compactBeforePrompt(context.Background(), db, "ses_test", summarizer, "mock", "test-model",
		200_000, agent.DefaultReserveTokens, agent.DefaultThresholdPercent, agent.DefaultKeepRecentTokens)
	if summarizer.calls != 0 {
		t.Fatalf("switching from ACP to a regular model triggered compaction (%d summarizer calls)", summarizer.calls)
	}
}

// Only ACP usage is ignored during replay; a regular provider's usage anchor
// still tells compaction the context size without re-estimating every message.
func TestReplayKeepsRegularProviderUsageAnchor(t *testing.T) {
	db := newCompactionDB(t)

	appendMessage(t, db, "ent_u1", piagent.UserMessage{Content: piagent.UserText("question")})
	appendMessage(t, db, "ent_a1", piagent.AssistantMessage{
		API:     "openai",
		Content: piagent.ContentList{piagent.TextContent{Text: "answer"}},
		Usage:   piagent.Usage{Input: 150_000, Output: 500},
	})

	replayed, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}
	if got := agent.ContextTokens(replayed); got < 150_000 {
		t.Fatalf("ContextTokens = %d, want regular provider Usage.Input anchor preserved", got)
	}
}
