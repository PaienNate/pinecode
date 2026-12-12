package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"auth/internal/core/piagent"
)

func TestTranscriptTruncatesUTF8SafelyAndCapsTotalSize(t *testing.T) {
	// 2000 Chinese chars = 6000 bytes; slicing raw bytes at 4000 would corrupt UTF-8.
	chineseResult := strings.Repeat("汉", 2000)
	items := []Item{
		{
			EntryID: "ent_u",
			Message: piagent.UserMessage{Content: piagent.UserText(strings.Repeat("问", 10_000))},
		},
		{
			EntryID: "ent_a",
			Message: piagent.AssistantMessage{
				Content: piagent.ContentList{
					piagent.TextContent{Text: strings.Repeat("答", 10_000)},
					piagent.ToolCall{
						ID:        "c1",
						Name:      "shell",
						Arguments: json.RawMessage(`{"command":"` + strings.Repeat("a", 8000) + `"}`),
					},
				},
			},
		},
		{
			EntryID: "ent_tr",
			Message: piagent.ToolResultMessage{
				ToolCallID: "c1",
				ToolName:   "shell",
				Content:    piagent.ContentList{piagent.TextContent{Text: chineseResult}},
			},
		},
	}

	got := Transcript(items)
	if !utf8.ValidString(got) {
		t.Fatalf("Transcript produced invalid UTF-8")
	}
	if !strings.Contains(got, "...truncated for the summary...") {
		t.Fatalf("expected truncation marker in transcript")
	}
	if len(got) > maxTranscriptUserBytes+maxTranscriptAssistantBytes+maxTranscriptToolArgBytes+maxTranscriptToolResultBytes+1024 {
		t.Fatalf("transcript unexpectedly large: %d bytes", len(got))
	}

	// Verify overall transcript cap on many large turns.
	many := make([]Item, 0, 40)
	for i := range 40 {
		many = append(many, Item{
			EntryID: "ent_big",
			Message: piagent.UserMessage{Content: piagent.UserText(strings.Repeat("测", 5000))},
		})
		_ = i
	}
	capped := Transcript(many)
	if !utf8.ValidString(capped) {
		t.Fatalf("capped Transcript produced invalid UTF-8")
	}
	if len(capped) > maxTranscriptTotalBytes+256 {
		t.Fatalf("capped Transcript exceeded ceiling: %d bytes", len(capped))
	}
	if !strings.Contains(capped, "bytes omitted for the summary") {
		t.Fatalf("expected head/tail omission marker in capped transcript")
	}
}

func TestResourceContentCountedInEstimateAndTranscript(t *testing.T) {
	body := strings.Repeat("func foo() {}\n", 2000)
	msg := piagent.UserMessage{
		Content: piagent.UserBlocks{
			piagent.TextContent{Text: "review this file"},
			piagent.ResourceContent{URI: "file:///repo/main.go", Name: "main.go", Text: body},
		},
	}
	if est := EstimateMessage(msg); est < 5000 {
		t.Fatalf("EstimateMessage(ResourceContent) = %d, want >= 5000", est)
	}
	transcript := Transcript([]Item{{EntryID: "e1", Message: msg}})
	if !strings.Contains(transcript, "[file: main.go]") || !strings.Contains(transcript, "func foo()") {
		t.Fatalf("Transcript omitted ResourceContent body: %q", transcript[:min(len(transcript), 200)])
	}
}

func TestShouldCompactAndSummaryBudgetScaleForSmallWindows(t *testing.T) {
	// Window <= DefaultReserveTokens (16384) must not compact on tiny context.
	if ShouldCompact(500, 16000, DefaultReserveTokens, DefaultThresholdPercent) {
		t.Fatalf("ShouldCompact(500, 16000) = true, want false")
	}
	if !ShouldCompact(9000, 16000, DefaultReserveTokens, DefaultThresholdPercent) {
		t.Fatalf("ShouldCompact(9000, 16000) = false, want true")
	}
	if got := EffectiveKeepRecentTokens(16000, DefaultKeepRecentTokens); got != 4000 {
		t.Fatalf("EffectiveKeepRecentTokens(16000) = %d, want 4000", got)
	}

	hugePrev := strings.Repeat("summary ", 20_000)
	req := SummaryRequestWithBudget([]Item{{
		EntryID: "e1",
		Message: piagent.UserMessage{Content: piagent.UserText(strings.Repeat("x", 100_000))},
	}}, hugePrev, 16_000)
	if len(req[1].Content) > 40*1024 {
		t.Fatalf("SummaryRequestWithBudget(16K) user body = %d bytes, want bounded <= 40KiB", len(req[1].Content))
	}
}

func TestEvictStaleImagesAndParallelLoopGuard(t *testing.T) {
	img := piagent.ImageContent{MIMEType: "image/png", Data: strings.Repeat("A", 10_000)}
	msgs := []piagent.AgentMessage{
		piagent.ToolResultMessage{ToolCallID: "c1", ToolName: "read", Content: piagent.ContentList{piagent.TextContent{Text: "img1"}, img}},
		piagent.ToolResultMessage{ToolCallID: "c2", ToolName: "mcp_shot", Content: piagent.ContentList{piagent.TextContent{Text: "img2"}, img}},
		piagent.ToolResultMessage{ToolCallID: "c3", ToolName: "read", Content: piagent.ContentList{piagent.TextContent{Text: "img3"}, img}},
	}
	pruned := EvictStaleImages(msgs, 1)
	if cnt, _ := contentImageStats(pruned[0].(piagent.ToolResultMessage).Content); cnt != 0 {
		t.Fatalf("oldest image was not evicted")
	}
	if cnt, _ := contentImageStats(pruned[1].(piagent.ToolResultMessage).Content); cnt != 0 {
		t.Fatalf("second oldest MCP image was not evicted")
	}
	if cnt, _ := contentImageStats(pruned[2].(piagent.ToolResultMessage).Content); cnt != 1 {
		t.Fatalf("newest image should remain intact")
	}

	g := NewLoopGuard()
	for i := range LoopStopAfter {
		g.StartTurn()
		if i%2 == 0 {
			g.ObserveCall("read", json.RawMessage(`{"path":"a"}`), "outA")
			g.ObserveCall("grep", json.RawMessage(`{"pattern":"b"}`), "outB")
		} else {
			// Reverse parallel completion order must still trigger batch loop guard.
			g.ObserveCall("grep", json.RawMessage(`{"pattern":"b"}`), "outB")
			g.ObserveCall("read", json.RawMessage(`{"path":"a"}`), "outA")
		}
		g.EndTurn()
	}
	if stopped, _ := g.Stopped(); !stopped {
		t.Fatalf("LoopGuard failed to stop reversed-order parallel batch loop")
	}
}

func TestEvictSupersededReadsAndProgressiveShake(t *testing.T) {
	body1 := strings.Repeat("old line\n", 100)
	body2 := strings.Repeat("new full file\n", 100)
	msgs := []piagent.AgentMessage{
		piagent.AssistantMessage{
			Content: piagent.ContentList{
				piagent.ToolCall{ID: "r1", Name: "read", Arguments: json.RawMessage(`{"path":"./src/app.go","offset":1,"limit":50}`)},
			},
		},
		piagent.ToolResultMessage{ToolCallID: "r1", ToolName: "read", Content: piagent.ContentList{piagent.TextContent{Text: body1}}},
		piagent.AssistantMessage{
			Content: piagent.ContentList{
				piagent.ToolCall{ID: "r2", Name: "read", Arguments: json.RawMessage(`{"path":"src/app.go"}`)},
			},
		},
		piagent.ToolResultMessage{ToolCallID: "r2", ToolName: "read", Content: piagent.ContentList{piagent.TextContent{Text: body2}}},
	}

	evicted := EvictSupersededReads(msgs)
	firstText := contentText(evicted[1].(piagent.ToolResultMessage).Content)
	if !strings.Contains(firstText, "superseded by a newer read") {
		t.Fatalf("expected r1 to be superseded, got: %q", firstText)
	}
	secondText := contentText(evicted[3].(piagent.ToolResultMessage).Content)
	if secondText != body2 {
		t.Fatalf("expected newer full read r2 to remain intact")
	}

	// Verify ProgressiveShake elides older large shell output while keeping newest tool result.
	bigShell := strings.Repeat("build log line\n", 400)
	shakeMsgs := []piagent.AgentMessage{
		piagent.ToolResultMessage{ToolCallID: "s1", ToolName: "shell", Content: piagent.ContentList{piagent.TextContent{Text: bigShell}}},
		piagent.ToolResultMessage{ToolCallID: "s2", ToolName: "shell", Content: piagent.ContentList{piagent.TextContent{Text: bigShell}}},
	}
	shaken := ProgressiveShake(shakeMsgs, 2000, 1)
	s1Text := contentText(shaken[0].(piagent.ToolResultMessage).Content)
	if !strings.Contains(s1Text, "elided locally") {
		t.Fatalf("expected older shell result to be elided, got len=%d", len(s1Text))
	}
	s2Text := contentText(shaken[1].(piagent.ToolResultMessage).Content)
	if s2Text != bigShell {
		t.Fatalf("expected protected newest shell result to stay untouched")
	}

	// Verify SummaryMessageWithBackground embeds <background-work>.
	sumMsg := SummaryMessageWithBackground("done", FileOperations{}, "- job_id=j1 status=running cmd=\"npm run dev\"").(piagent.UserMessage)
	gotSum := estimateUserText(sumMsg.Content)
	if !strings.Contains(gotSum, "<background-work>") || !strings.Contains(gotSum, "job_id=j1") {
		t.Fatalf("expected <background-work> in summary message, got: %s", gotSum)
	}
}
