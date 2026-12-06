package agent

import (
	"strings"
	"testing"

	"auth/internal/piagent"
)

func user(text string) piagent.AgentMessage {
	return piagent.UserMessage{Content: piagent.UserText(text), Timestamp: 1}
}

func assistant(text string) piagent.AgentMessage {
	return piagent.AssistantMessage{Content: piagent.ContentList{piagent.TextContent{Text: text}}}
}

func toolResult(id, name, text string) piagent.AgentMessage {
	return piagent.ToolResultMessage{
		ToolCallID: id,
		ToolName:   name,
		Content:    piagent.ContentList{piagent.TextContent{Text: text}},
	}
}

func system(text string) piagent.AgentMessage {
	return piagent.SystemMessage{Content: text}
}

func TestEstimateTextCountsWideRunesOnTheirOwn(t *testing.T) {
	if got := EstimateText(""); got != 0 {
		t.Errorf("EstimateText(\"\") = %d, want 0", got)
	}
	// Four ASCII bytes to a token.
	if got := EstimateText("abcd"); got != 1 {
		t.Errorf("EstimateText(abcd) = %d, want 1", got)
	}
	// A Han character is one token, not three bytes.
	if got := EstimateText("中文"); got != 2 {
		t.Errorf("EstimateText(中文) = %d, want 2", got)
	}
}

// The provider reports the request it answered; everything after it is
// estimated. Without that anchor the whole log is estimated.
func TestContextTokensUsesTheReportedUsageAsAnAnchor(t *testing.T) {
	messages := []piagent.AgentMessage{
		user(strings.Repeat("a", 4000)), // ~1000 tokens, counted only if no anchor
		piagent.AssistantMessage{
			Content: piagent.ContentList{piagent.TextContent{Text: "ok"}},
			Usage:   piagent.Usage{Input: 9000},
		},
		user(strings.Repeat("b", 400)), // ~100 tokens after the anchor
	}

	got := ContextTokens(messages)
	if got < 9100 {
		t.Errorf("ContextTokens = %d, want the reported 9000 plus the tail", got)
	}
	if got > 9300 {
		t.Errorf("ContextTokens = %d, want the reported 9000 plus the estimated tail", got)
	}

	withoutAnchor := ContextTokens(messages[2:])
	if withoutAnchor <= 0 {
		t.Errorf("ContextTokens with no anchor = %d, want an estimate", withoutAnchor)
	}
}

func TestFindCutPrefersAUserBoundary(t *testing.T) {
	items := []Item{
		{EntryID: "e1", Message: user(strings.Repeat("a", 4000))},
		{EntryID: "e2", Message: assistant(strings.Repeat("b", 4000))},
		{EntryID: "e3", Message: user(strings.Repeat("c", 400))},
		{EntryID: "e4", Message: assistant(strings.Repeat("d", 400))},
	}

	cut, ok := FindCut(items, 2000)
	if !ok {
		t.Fatal("FindCut found no boundary")
	}
	if cut != 2 {
		t.Fatalf("cut = %d, want 2 (the newest user message inside the budget)", cut)
	}
}

// A cut must never land on a tool result: it has to stay with the call that
// produced it, or the provider rejects the request.
func TestFindCutNeverLandsOnAToolResult(t *testing.T) {
	items := []Item{
		{EntryID: "e1", Message: user(strings.Repeat("a", 4000))},
		{EntryID: "e2", Message: assistant("calling")},
		{EntryID: "e3", Message: toolResult("call_1", "read", strings.Repeat("x", 4000))},
		{EntryID: "e4", Message: assistant("done")},
	}

	for budget := 200; budget <= 20000; budget += 200 {
		cut, ok := FindCut(items, budget)
		if !ok {
			continue
		}
		if cut < 0 || cut >= len(items) {
			t.Fatalf("budget %d: cut %d out of range", budget, cut)
		}
		if items[cut].Message.Role() == "toolResult" {
			t.Fatalf("budget %d: cut landed on a tool result at %d", budget, cut)
		}
	}
}

// One user turn larger than the whole budget still folds, at an assistant
// boundary inside it.
func TestFindCutFallsBackInsideOneHugeUserTurn(t *testing.T) {
	items := []Item{
		{EntryID: "e1", Message: user(strings.Repeat("a", 40000))},
		{EntryID: "e2", Message: assistant(strings.Repeat("b", 400))},
		{EntryID: "e3", Message: assistant(strings.Repeat("c", 400))},
	}

	cut, ok := FindCut(items, 2000)
	if !ok {
		t.Fatal("FindCut found no boundary inside a single user turn")
	}
	if cut != 1 && cut != 2 {
		t.Fatalf("cut = %d, want an assistant boundary inside the turn", cut)
	}
}

func TestFindCutFindsNothingForAShortLog(t *testing.T) {
	items := []Item{{EntryID: "e1", Message: user("hi")}}
	if _, ok := FindCut(items, 20000); ok {
		t.Fatal("FindCut folded a log that fits the budget")
	}
}

func TestEvictResultsKeepsTheNewestAndShrinksTheRest(t *testing.T) {
	big := strings.Repeat("x", 5000)
	messages := []piagent.AgentMessage{
		user("start"),
		assistant("calling"),
		toolResult("c1", "read", big),
		toolResult("c2", "read", big),
		toolResult("c3", "read", big),
	}

	out := EvictResults(messages, EvictOptions{KeepRecent: 1, MinBytes: 2000})
	if &out[0] == &messages[0] {
		t.Fatal("EvictResults returned the caller's slice")
	}

	// The newest result stays verbatim; the two older ones shrink.
	if text := contentText(out[4].(piagent.ToolResultMessage).Content); text != big {
		t.Errorf("newest result was rewritten")
	}
	for _, index := range []int{2, 3} {
		result := out[index].(piagent.ToolResultMessage)
		if contentText(result.Content) == big {
			t.Errorf("result %d was not evicted", index)
		}
		if result.ToolCallID != messages[index].(piagent.ToolResultMessage).ToolCallID {
			t.Errorf("result %d lost its tool call id", index)
		}
	}

	// The stored slice is untouched.
	if contentText(messages[2].(piagent.ToolResultMessage).Content) != big {
		t.Error("EvictResults modified the caller's messages")
	}
}

// A shell command or an MCP tool may not give the same answer twice, so its
// output is never replaced by a placeholder.
func TestEvictResultsLeavesUnrereadableToolsAlone(t *testing.T) {
	big := strings.Repeat("x", 5000)
	messages := []piagent.AgentMessage{
		toolResult("c1", "shell", big),
		toolResult("c2", "goland_read_file", big),
		toolResult("c3", "read", big),
		toolResult("c4", "read", big),
	}

	out := EvictResults(messages, EvictOptions{KeepRecent: 1, MinBytes: 2000})
	for _, index := range []int{0, 1, 3} {
		if contentText(out[index].(piagent.ToolResultMessage).Content) != big {
			t.Errorf("result %d was evicted, but its tool cannot be repeated", index)
		}
	}
}

func TestEvictResultsLeavesSmallResultsAlone(t *testing.T) {
	messages := []piagent.AgentMessage{
		toolResult("c1", "read", "small"),
		toolResult("c2", "read", strings.Repeat("x", 5000)),
	}

	out := EvictResults(messages, EvictOptions{KeepRecent: 1, MinBytes: 2000})
	if contentText(out[0].(piagent.ToolResultMessage).Content) != "small" {
		t.Error("a result below the size floor was evicted")
	}
}

func TestShouldCompactUsesTheReserveOrThePercent(t *testing.T) {
	// 80% of 200k is 160k, but the 16k reserve caps it at 184k; the smaller wins.
	if !ShouldCompact(161000, 200000, DefaultReserveTokens, DefaultThresholdPercent) {
		t.Error("a context past 80% was not due")
	}
	if ShouldCompact(100000, 200000, DefaultReserveTokens, DefaultThresholdPercent) {
		t.Error("a context well inside the window was due")
	}
	// A small window is decided by the reserve.
	if !ShouldCompact(32300, 32768, DefaultReserveTokens, DefaultThresholdPercent) {
		t.Error("a context inside the reserve was not due")
	}
	if ShouldCompact(1000, 0, DefaultReserveTokens, DefaultThresholdPercent) {
		t.Error("an unknown window must not make the context due")
	}
}

// The summary has to be a user message: a system message would be folded into
// the Responses API's instructions field and hoisted above the conversation it
// stands in for.
func TestSummaryMessageIsAUserMessage(t *testing.T) {
	message := SummaryMessage("## Goal\nship it", FileOperations{})
	if message.Role() != "user" {
		t.Fatalf("summary role = %q, want user", message.Role())
	}

	userMessage, ok := message.(piagent.UserMessage)
	if !ok {
		t.Fatalf("summary is %T, want UserMessage", message)
	}
	if !strings.Contains(string(userMessage.Content.(piagent.UserText)), "ship it") {
		t.Error("the summary text is missing from the message")
	}
}

// The files a folded prefix touched ride inside the summary message: a replay
// that carried one without the other would describe a conversation that never
// happened.
func TestSummaryMessageCarriesTheFilesItCovers(t *testing.T) {
	message := SummaryMessage("## 目标\nship it", FileOperations{
		Read:     []string{"internal/agent/cut.go"},
		Modified: []string{"internal/agent/compact.go"},
	})

	text := string(message.(piagent.UserMessage).Content.(piagent.UserText))
	for _, want := range []string{
		"<read-files>\ninternal/agent/cut.go\n</read-files>",
		"<modified-files>\ninternal/agent/compact.go\n</modified-files>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("summary is missing %q\n%s", want, text)
		}
	}
}

func TestSummaryRequestCarriesThePreviousSummaryWhenUpdating(t *testing.T) {
	items := []Item{{EntryID: "e1", Message: user("do the thing")}}

	fresh := SummaryRequest(items, "")
	assertStructuredSummaryTemplate(t, "fresh", fresh[0].Content)

	updated := SummaryRequest(items, "## Goal\nolder goal")
	assertStructuredSummaryTemplate(t, "updating", updated[0].Content)
	if !strings.Contains(updated[0].Content, "旧摘要里仍然有效的信息一条都不要丢") {
		t.Error("an updating fold does not ask to preserve the earlier summary")
	}
	if !strings.Contains(updated[1].Content, "older goal") {
		t.Error("the previous summary is not in the request")
	}
	if !strings.Contains(updated[1].Content, "do the thing") {
		t.Error("the new messages are not in the request")
	}
}

// Every section the template mandates is checked by name: the value of a
// structured summary is that the next model can find "Next Steps" without
// reading the prose, so a heading the summarizer was never told to write is a
// silent regression that a word such as "structured" would not catch.
func assertStructuredSummaryTemplate(t *testing.T, which, prompt string) {
	t.Helper()

	for _, section := range []string{
		"## 目标",
		"## 约束与偏好",
		"## 进展",
		"### 已完成",
		"### 进行中",
		"## 关键决定",
		"## 下一步",
		"## 必要上下文",
	} {
		if !strings.Contains(prompt, section) {
			t.Errorf("%s fold template is missing section %q", which, section)
		}
	}
}

// A structured summary has a fixed cost, so folding a handful of short messages
// into one makes the context bigger. Such a fold must be refused.
func TestWorthFoldingRefusesASummaryBiggerThanItsInput(t *testing.T) {
	small := []Item{
		{EntryID: "e1", Message: user("ok")},
		{EntryID: "e2", Message: assistant("ok")},
	}
	longSummary := strings.Repeat("## Goal\nsomething\n", 20)
	if WorthFolding(small, longSummary) {
		t.Error("a summary larger than the messages it replaces was accepted")
	}

	large := make([]Item, 0, 50)
	for index := 0; index < 50; index++ {
		large = append(large, Item{EntryID: "e", Message: user(strings.Repeat("x", 4000))})
	}
	if !WorthFolding(large, longSummary) {
		t.Error("a summary much smaller than its input was refused")
	}

	if WorthFolding(nil, "anything") {
		t.Error("folding nothing was accepted")
	}
}

func TestTranscriptRendersEachRole(t *testing.T) {
	text := Transcript([]Item{
		{EntryID: "e1", Message: user("hello")},
		{EntryID: "e2", Message: assistant("working")},
		{EntryID: "e3", Message: toolResult("c1", "read", "file body")},
	})

	for _, want := range []string{"[user]", "[assistant]", "[read result]", "hello", "working", "file body"} {
		if !strings.Contains(text, want) {
			t.Errorf("transcript is missing %q:\n%s", want, text)
		}
	}
}

// A system message never becomes part of the transcript: the summarizer reads
// the conversation, not the runtime's own bookkeeping.
func TestTranscriptSkipsSystemMessages(t *testing.T) {
	text := Transcript([]Item{{EntryID: "e1", Message: system("tool declaration")}})
	if strings.Contains(text, "tool declaration") {
		t.Error("a system message reached the summarizer")
	}
}
