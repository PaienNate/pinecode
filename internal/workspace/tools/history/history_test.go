package history

import (
	"context"
	"strings"
	"testing"

	"auth/internal/workspace/tooling"
)

func TestSessionSearchAndReadTools(t *testing.T) {
	t.Parallel()

	var capturedSearch tooling.SessionSearchRequest
	var capturedRead tooling.SessionReadRequest
	env := &tooling.Env{
		SessionID: "ses_cur",
		SearchSessions: func(_ context.Context, req tooling.SessionSearchRequest) ([]tooling.SessionSearchHit, error) {
			capturedSearch = req
			return []tooling.SessionSearchHit{
				{
					SessionID:    "ses_old",
					SessionTitle: "Fix PTY shutdown",
					EntryID:      "msg_42",
					Role:         "assistant",
					CreatedAt:    1_700_000_000_000,
					Snippet:      "Close master fd before Wait to avoid race",
				},
			}, nil
		},
		ReadSession: func(_ context.Context, req tooling.SessionReadRequest) (tooling.SessionReadResult, error) {
			capturedRead = req
			return tooling.SessionReadResult{
				SessionID:    req.SessionID,
				SessionTitle: "Fix PTY shutdown",
				TotalEntries: 10,
				Entries: []tooling.SessionReadEntry{
					{EntryID: "msg_41", Role: "user", Text: "Why did PTY hang?"},
					{EntryID: "msg_42", Role: "assistant", Text: "Close master fd before Wait."},
				},
			}, nil
		},
	}

	searchTool := SessionSearchTool()
	out, err := searchTool.Execute(context.Background(), `{"query":"PTY shutdown","limit":50}`, env)
	if err != nil {
		t.Fatalf("session_search failed: %v", err)
	}
	if capturedSearch.Limit != maxSearchLimit {
		t.Fatalf("expected limit clamped to %d, got %d", maxSearchLimit, capturedSearch.Limit)
	}
	if capturedSearch.Scope != "project" {
		t.Fatalf("expected default scope=project, got %q", capturedSearch.Scope)
	}
	if !strings.Contains(out, "ses_old") || !strings.Contains(out, "msg_42") {
		t.Fatalf("unexpected search output: %s", out)
	}

	readTool := SessionReadTool()
	readOut, err := readTool.Execute(context.Background(), `{"session_id":"ses_old","around_entry_id":"msg_42","before":2,"after":2}`, env)
	if err != nil {
		t.Fatalf("session_read failed: %v", err)
	}
	if capturedRead.SessionID != "ses_old" || capturedRead.AroundEntryID != "msg_42" {
		t.Fatalf("unexpected read request: %+v", capturedRead)
	}
	if !strings.Contains(readOut, "Why did PTY hang?") || !strings.Contains(readOut, "Close master fd") {
		t.Fatalf("unexpected read output: %s", readOut)
	}
}
