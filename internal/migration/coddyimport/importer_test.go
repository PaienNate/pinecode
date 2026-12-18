package coddyimport

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/model"
	"auth/service/session"
	"auth/utils"
)

func openTestDB(t *testing.T) {
	t.Helper()
	cfg := &utils.AppConfig{
		DSN:         filepath.Join(t.TempDir(), "test.db"),
		AutoMigrate: true,
	}
	if err := model.DBInit(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.DBClose)
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestScanAndImportEndToEnd(t *testing.T) {
	openTestDB(t)
	db := model.GetDB()

	// Seed a matching PineCode provider so selectedModelId resolves cleanly.
	prov := model.ProviderModel{
		ID:          "prov_deepseek",
		Name:        "deepseek",
		DisplayName: "DeepSeek",
		Type:        "deepseek",
		BaseURL:     "https://api.deepseek.com",
	}
	if err := db.Create(&prov).Error; err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	workDir := t.TempDir()

	// 1. Main session bundle with compaction, reasoning, tool calls, orphaned tool call,
	//    truncated assistant continuation, ACP agent tool, image part, and subagent.
	mainDir := filepath.Join(root, "sess-main-1")
	imgPath := filepath.Join(mainDir, "assets", "shot.png")
	if err := os.MkdirAll(filepath.Dir(imgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	// Minimal PNG header bytes.
	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00}
	if err := os.WriteFile(imgPath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(mainDir, "todos"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mainDir, "todos", "active.md"), []byte("- [ ] finish migration\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeJSON(t, filepath.Join(mainDir, "tool_calls", "call_1", "meta.json"), coddyToolMeta{
		ToolCallID: "call_1",
		Name:       "read",
		Status:     "completed",
		StartedAt:  "2026-12-01T10:00:02.000Z",
		FinishedAt: "2026-12-01T10:00:02.250Z",
	})

	msgCount := 9
	writeJSON(t, filepath.Join(mainDir, "session.json"), coddyMeta{
		Version:           1,
		ID:                "sess-main-1",
		CWD:               workDir,
		Title:             "auto title",
		TitlePinned:       "Pinned Migration Title",
		SelectedModelID:   "deepseek/deepseek-chat",
		SelectedReasoning: "high",
		Tags:              []string{"migration", "backend"},
		Pinned:            true,
		CreatedAt:         "2026-12-01T10:00:00Z",
		UpdatedAt:         "2026-12-01T10:05:00Z",
		MessageCount:      &msgCount,
	})
	writeJSON(t, filepath.Join(mainDir, "messages.json"), coddyMessagesFile{
		Version: 1,
		Messages: []coddyMessage{
			{
				Role:      "user",
				Content:   "Earlier question",
				CreatedAt: "2026-12-01T10:00:01Z",
			},
			{
				Role:      "assistant",
				Content:   "Earlier answer",
				Model:     "deepseek/deepseek-chat",
				CreatedAt: "2026-12-01T10:00:02Z",
			},
			{
				Role:              "user",
				Content:           "Summary of earlier work.",
				CompactionSummary: true,
				CreatedAt:         "2026-12-01T10:01:00Z",
			},
			{
				Role:    "user",
				Content: "Look at this screenshot and check main.go",
				ImageParts: []coddyImagePart{
					{Name: "shot.png", FilePath: imgPath, MIMEType: "image/png"},
					{Name: "inline.png", DataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)},
				},
				CreatedAt: "2026-12-01T10:02:00Z",
			},
			{
				Role:                "assistant",
				Content:             "Checking file...",
				Reasoning:           "Let me read main.go first.",
				ReasoningSignature:  "sig_abc",
				ReasoningDurationMs: 420,
				ReasoningTokens:     33,
				Model:               "deepseek/deepseek-chat",
				ToolCalls: []coddyToolCall{
					{ID: "call_1", Name: "read", InputJSON: `{"path":"main.go"}`},
					{ID: "call_orphan", Name: "bash", InputJSON: `{"command":"pwd"}`},
				},
				CreatedAt: "2026-12-01T10:02:02Z",
			},
			{
				Role:       "tool",
				ToolCallID: "call_1",
				Content:    "package main",
				CreatedAt:  "2026-12-01T10:02:03Z",
			},
			{
				Role:      "assistant",
				Content:   "Part 1 ",
				Truncated: true,
				Model:     "deepseek/deepseek-chat",
				CreatedAt: "2026-12-01T10:02:04Z",
			},
			{
				Role:    "assistant",
				Content: "Part 2 done.",
				Model:   "deepseek/deepseek-chat",
				AgentTools: []coddyAgentTool{
					{ID: "acp_1", Title: "search", Kind: "search", Status: "completed", Input: `{"q":"main"}`, Output: "main.go:1"},
				},
				CreatedAt: "2026-12-01T10:02:05Z",
			},
		},
	})

	// 2. Subagent nested bundle.
	subDir := filepath.Join(mainDir, "subagents", "sub-1")
	subCount := 2
	writeJSON(t, filepath.Join(subDir, "session.json"), coddyMeta{
		Version:         1,
		ID:              "sub-1",
		CWD:             workDir,
		SubagentRun:     true,
		ParentSessionID: "sess-main-1",
		SubagentName:    "explorer",
		CreatedAt:       "2026-12-01T10:03:00Z",
		UpdatedAt:       "2026-12-01T10:03:30Z",
		MessageCount:    &subCount,
	})
	writeJSON(t, filepath.Join(subDir, "messages.json"), coddyMessagesFile{
		Version: 1,
		Messages: []coddyMessage{
			{Role: "user", Content: "Explore repo", CreatedAt: "2026-12-01T10:03:01Z"},
			{Role: "assistant", Content: "Found 3 files.", CreatedAt: "2026-12-01T10:03:10Z"},
		},
	})

	// 3. Scheduler bundle (should be excluded by default).
	schedDir := filepath.Join(root, "sched_daily")
	writeJSON(t, filepath.Join(schedDir, "session.json"), coddyMeta{
		Version:      1,
		ID:           "sched_daily",
		CWD:          workDir,
		SchedulerRun: true,
		CreatedAt:    "2026-12-01T08:00:00Z",
		UpdatedAt:    "2026-12-01T08:01:00Z",
	})

	// Scan first.
	scan, err := Scan(db, ScanOptions{
		SourceDir:        root,
		IncludeSubagents: true,
		IncludeArchived:  true,
		IncludeScheduler: false,
	})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if scan.TotalSessions != 1 || scan.SubagentSessions != 1 || scan.SchedulerSkipped != 1 {
		t.Fatalf("unexpected scan counts: %+v", scan)
	}

	mediaCount := 0
	saveMedia := func(mimeType string, data []byte) (string, error) {
		mediaCount++
		return "hash_" + string(rune('a'+mediaCount)), nil
	}

	// Import first time.
	res, err := Import(context.Background(), db, ImportOptions{
		SourceDir:        root,
		IncludeSubagents: true,
		IncludeArchived:  true,
		Mode:             ConflictSkip,
		SaveMedia:        saveMedia,
	})
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if res.Imported != 2 || res.Failed != 0 || res.MediaSaved != 2 {
		t.Fatalf("unexpected import result: %+v", res)
	}

	// Verify main session & entries.
	mainID := DeterministicSessionID("sess-main-1")
	gotMain, err := session.Get(db, mainID)
	if err != nil {
		t.Fatalf("get main session: %v", err)
	}
	if gotMain.Title != "Pinned Migration Title" || !gotMain.TitleAttempted {
		t.Fatalf("unexpected title: %q attempted=%v", gotMain.Title, gotMain.TitleAttempted)
	}
	if gotMain.Model == "" {
		t.Fatalf("expected resolved model JSON on session")
	}

	entries, err := session.ListEntries(db, mainID, "asc", 0)
	if err != nil {
		t.Fatalf("list entries: %v", err)
	}

	var compactions, idles, toolResults, agentToolCount int
	foundMergedAssistant := false
	for _, ent := range entries {
		switch ent.Type {
		case "compaction":
			compactions++
			var cd struct {
				Summary          string `json:"summary"`
				FirstKeptEntryID string `json:"firstKeptEntryID"`
			}
			if err := json.Unmarshal([]byte(ent.Data), &cd); err != nil {
				t.Fatalf("decode compaction: %v", err)
			}
			if cd.FirstKeptEntryID == "" {
				t.Fatalf("compaction missing firstKeptEntryID: %s", ent.Data)
			}
		case "idle":
			idles++
		case "message":
			decoded, decErr := piagent.DecodeAgentMessage(json.RawMessage(ent.Data))
			if decErr != nil {
				t.Fatalf("entry %s failed piagent.DecodeAgentMessage: %v\nraw=%s", ent.ID, decErr, ent.Data)
			}
			if tr, ok := decoded.(piagent.ToolResultMessage); ok {
				toolResults++
				_ = tr
			}
			if am, ok := decoded.(piagent.AssistantMessage); ok {
				for _, block := range am.Content {
					if tc, ok := block.(piagent.TextContent); ok && tc.Text == "Part 1 Part 2 done." {
						foundMergedAssistant = true
					}
					if call, ok := block.(piagent.ToolCall); ok && call.ID == "acp_1" {
						t.Fatalf("ACP agent_tool should not be emitted as replayable ToolCall block")
					}
				}
				var rawPayload struct {
					AgentTools []struct {
						ID     string `json:"id"`
						Output string `json:"output"`
					} `json:"agentTools"`
				}
				if err := json.Unmarshal([]byte(ent.Data), &rawPayload); err == nil {
					agentToolCount += len(rawPayload.AgentTools)
				}
			}
		}
	}
	if compactions != 1 {
		t.Fatalf("expected 1 compaction entry, got %d", compactions)
	}
	if idles < 2 {
		t.Fatalf("expected >= 2 idle boundary entries, got %d", idles)
	}
	// call_1 (real) + call_orphan (synthesized) = 2 tool results; acp_1 stays in agentTools.
	if toolResults != 2 {
		t.Fatalf("expected 2 toolResult entries (1 real + 1 orphan), got %d", toolResults)
	}
	if agentToolCount != 1 {
		t.Fatalf("expected 1 persisted agentTool on assistant entry, got %d", agentToolCount)
	}
	if !foundMergedAssistant {
		t.Fatalf("expected truncated assistant parts merged into 'Part 1 Part 2 done.'")
	}

	// Verify child session linked via parent_id.
	subID := DeterministicSessionID("sub-1")
	gotSub, err := session.Get(db, subID)
	if err != nil {
		t.Fatalf("get subagent session: %v", err)
	}
	if gotSub.ParentID != mainID {
		t.Fatalf("subagent parent_id = %q, want %q", gotSub.ParentID, mainID)
	}

	// Re-run with ConflictSkip -> both skipped.
	res2, err := Import(context.Background(), db, ImportOptions{
		SourceDir:        root,
		IncludeSubagents: true,
		Mode:             ConflictSkip,
	})
	if err != nil || res2.Skipped != 2 || res2.Imported != 0 {
		t.Fatalf("expected idempotent skip=2, got %+v err=%v", res2, err)
	}

	// Advance UpdatedAt in main session and run ConflictUpdate -> 1 updated, 1 skipped.
	writeJSON(t, filepath.Join(mainDir, "session.json"), coddyMeta{
		Version:      1,
		ID:           "sess-main-1",
		CWD:          workDir,
		TitlePinned:  "Updated Title",
		CreatedAt:    "2026-12-01T10:00:00Z",
		UpdatedAt:    "2026-12-02T10:00:00Z",
		MessageCount: &msgCount,
	})
	res3, err := Import(context.Background(), db, ImportOptions{
		SourceDir:        root,
		IncludeSubagents: true,
		Mode:             ConflictUpdate,
	})
	if err != nil || res3.Updated != 1 || res3.Skipped != 1 {
		t.Fatalf("expected update=1 skip=1, got %+v err=%v", res3, err)
	}
	gotUpdated, _ := session.Get(db, mainID)
	if gotUpdated.Title != "Updated Title" {
		t.Fatalf("updated title = %q, want 'Updated Title'", gotUpdated.Title)
	}
}
