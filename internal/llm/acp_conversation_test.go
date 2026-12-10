package llm

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestACPPromptBlocksBoundsHugeHistoryAndPreservesLatestTurn(t *testing.T) {
	var history []Message
	for i := 1; i <= 120; i++ {
		history = append(history,
			Message{Role: RoleUser, Content: fmt.Sprintf("第%d轮用户需求：调整页面布局和接口数据，%s", i, strings.Repeat("需求细节", 40))},
			Message{
				Role:    RoleAssistant,
				Content: fmt.Sprintf("第%d轮助手回复：已完成模块 %d 的实现与验证。%s", i, i, strings.Repeat("实现说明", 80)),
				ToolCalls: []ToolCall{{
					ID:        fmt.Sprintf("call_%d", i),
					Name:      "edit",
					InputJSON: fmt.Sprintf(`{"path":"file_%d.vue","content":"%s"}`, i, strings.Repeat("代码内容", 1000)),
				}},
			},
			Message{
				Role:       RoleTool,
				ToolCallID: fmt.Sprintf("call_%d", i),
				Content:    fmt.Sprintf("turn %d tool diff: %s", i, strings.Repeat("diff-line-中文测试\n", 4000)),
			},
		)
	}
	latestPrompt := "你还记得这是在做什么吗？请直接回答。"
	history = append(history, Message{Role: RoleUser, Content: latestPrompt})

	blocks := acpPromptBlocks(acpPromptPlan{send: history, fresh: true}, nil, false, false)
	if len(blocks) != 2 {
		t.Fatalf("len(blocks) = %d, want 2 (transcript + latest user message)", len(blocks))
	}

	transcript := blocks[0].Text
	answerBlock := blocks[1].Text

	if !utf8.ValidString(transcript) {
		t.Fatalf("transcript contains invalid UTF-8 after truncation")
	}
	if len(transcript) > acpTranscriptMaxBytes+1024 {
		t.Fatalf("transcript too large: %d bytes (limit %d)", len(transcript), acpTranscriptMaxBytes)
	}
	if !strings.Contains(transcript, "第120轮用户需求") || !strings.Contains(transcript, "第120轮助手回复") {
		t.Fatalf("transcript dropped the newest historical turn")
	}
	if !strings.Contains(transcript, "Earlier conversation history omitted") {
		t.Fatalf("expected omission notice when earlier messages were dropped")
	}
	if answerBlock != "## User (the message to answer)\n"+latestPrompt {
		t.Fatalf("latest user prompt altered: %q", answerBlock)
	}
}

func TestACPPromptBlocksSmallHistoryUntouched(t *testing.T) {
	history := []Message{
		{Role: RoleUser, Content: "first"},
		{Role: RoleAssistant, Content: "second"},
		{Role: RoleUser, Content: "third"},
	}
	blocks := acpPromptBlocks(acpPromptPlan{send: history, fresh: true}, nil, false, false)
	if len(blocks) != 2 {
		t.Fatalf("len(blocks) = %d, want 2", len(blocks))
	}
	if strings.Contains(blocks[0].Text, "omitted") || strings.Contains(blocks[0].Text, "truncated") {
		t.Fatalf("small history should not be truncated: %s", blocks[0].Text)
	}
	if !strings.Contains(blocks[0].Text, "## User\nfirst") || !strings.Contains(blocks[0].Text, "## Assistant\nsecond") {
		t.Fatalf("unexpected transcript: %s", blocks[0].Text)
	}
	if blocks[1].Text != "## User (the message to answer)\nthird" {
		t.Fatalf("unexpected answer block: %q", blocks[1].Text)
	}
}

func TestTruncateUTF8PreservesValidChineseRunes(t *testing.T) {
	src := strings.Repeat("工况诊断能耗监控测试", 500)
	got := truncateUTF8(src, 100)
	if !utf8.ValidString(got) {
		t.Fatalf("truncateUTF8 produced invalid UTF-8")
	}
	gotHT := truncateHeadTailUTF8(src, 101)
	if !utf8.ValidString(gotHT) {
		t.Fatalf("truncateHeadTailUTF8 produced invalid UTF-8")
	}
	if !strings.Contains(gotHT, "omitted") {
		t.Fatalf("expected omitted marker in head+tail truncation: %q", gotHT)
	}
}

func TestACPPromptBlocksEmbeddedContextCapabilityGating(t *testing.T) {
	msg := Message{
		Role:    RoleUser,
		Content: "review this file",
		ResourceParts: []ResourcePart{{
			URI:      "file:///repo/main.go",
			MIMEType: "text/x-go",
			Text:     "package main\nfunc main() {}",
			Name:     "main.go",
		}},
	}
	plan := acpPromptPlan{send: []Message{msg}, fresh: true}

	// Agent advertising embeddedContext gets a standard ACP resource block.
	withEmbed := acpPromptBlocks(plan, nil, false, true)
	if len(withEmbed) != 2 || withEmbed[1].Type != "resource" || withEmbed[1].URI != "file:///repo/main.go" {
		t.Fatalf("expected resource block when embeddedContext=true, got %+v", withEmbed)
	}
	sdkBlocks := acpSDKBlocks(withEmbed)
	if len(sdkBlocks) != 2 || sdkBlocks[1].Resource == nil || sdkBlocks[1].Resource.Resource.TextResourceContents == nil {
		t.Fatalf("expected SDK EmbeddedResource block, got %+v", sdkBlocks)
	}

	// Minimal ACP agent (embeddedContext=false) gets plain text degradation only.
	withoutEmbed := acpPromptBlocks(plan, nil, false, false)
	if len(withoutEmbed) != 2 || withoutEmbed[1].Type != "text" || !strings.Contains(withoutEmbed[1].Text, "package main") {
		t.Fatalf("expected plain text fallback when embeddedContext=false, got %+v", withoutEmbed)
	}
	for _, b := range withoutEmbed {
		if b.Type == "resource" {
			t.Fatalf("minimal ACP must not receive resource blocks: %+v", withoutEmbed)
		}
	}
}
