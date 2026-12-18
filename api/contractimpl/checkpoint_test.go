package contractimpl

// The checkpoint is what makes a long session resumable: a fold records the
// distilled prefix, and every later replay starts from that record instead of
// rebuilding the whole transcript. Two things have to hold for that to be worth
// anything, and neither is visible from the entry alone:
//
//   - a replay must carry the folded files into the next request, or the model
//     forgets what the conversation already touched the moment it is folded;
//   - a second fold must inherit the first one's files, because it only ever sees
//     the messages since the previous boundary.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/core/agent"
	"auth/service/session"
)

// appendMessageWithCall stores an assistant message that asked for one tool call.
func appendMessageWithCall(t *testing.T, db *gorm.DB, id, tool, args string) {
	t.Helper()

	appendMessage(t, db, id, piagent.AssistantMessage{
		Content: piagent.ContentList{
			piagent.ToolCall{ID: "call_" + id, Name: tool, Arguments: json.RawMessage(args)},
		},
	})
}

// A replay opens with the summary and the files it covers, so a resumed session
// knows what the folded prefix already looked at.
func TestReplayCarriesTheFilesTheFoldCovered(t *testing.T) {
	db := newCompactionDB(t)

	appendMessage(t, db, "ent_a", piagent.UserMessage{Content: piagent.UserText("old question")})
	appendMessage(t, db, "ent_b", piagent.UserMessage{Content: piagent.UserText("new question")})

	if err := session.Append(db, "ses_test", session.Entry{
		ID:   "cmp_1",
		Type: "compaction",
		Data: compactionData{
			Summary:          "## 目标\nship it",
			FirstKeptEntryID: "ent_b",
			Status:           "completed",
			ReadFiles:        []string{"internal/agent/cut.go"},
			ModifiedFiles:    []string{"internal/agent/compact.go"},
		},
	}); err != nil {
		t.Fatalf("append fold: %v", err)
	}

	messages, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}
	if len(messages) == 0 {
		t.Fatal("the replay is empty")
	}

	summary := agentSummaryText(messages[0])
	for _, want := range []string{
		"internal/agent/cut.go",
		"internal/agent/compact.go",
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("the replayed summary does not name %q:\n%s", want, summary)
		}
	}
	// The folded message itself stays folded; only its files survive.
	if strings.Contains(agentSummaryText(messages[1]), "old question") {
		t.Error("a folded message was replayed")
	}
}

// A second fold only sees the messages since the first boundary, so it has to
// inherit the first fold's files. Without that, the working set shrinks every
// time the conversation gets long enough to need it.
func TestASecondFoldKeepsTheFirstFoldsFiles(t *testing.T) {
	db := newCompactionDB(t)

	// The first fold, standing in for a session that was already folded once.
	if err := session.Append(db, "ses_test", session.Entry{
		ID:   "cmp_1",
		Type: "compaction",
		Data: compactionData{
			Summary:          "## 目标\nearlier work",
			FirstKeptEntryID: "ent_u1",
			Status:           "completed",
			ReadFiles:        []string{"earlier_read.go"},
			ModifiedFiles:    []string{"earlier_write.go"},
		},
	}); err != nil {
		t.Fatalf("append first fold: %v", err)
	}

	appendMessage(t, db, "ent_u1", piagent.UserMessage{Content: piagent.UserText("carry on")})
	appendMessageWithCall(t, db, "ent_a1", "write", `{"path":"later_write.go","content":"package x"}`)
	appendMessage(t, db, "ent_r1", piagent.ToolResultMessage{
		ToolCallID: "call_ent_a1",
		ToolName:   "write",
		Content:    piagent.ContentList{piagent.TextContent{Text: "wrote it"}},
	})

	// A budget of one token means no whole turn fits, so force folds everything
	// since the first boundary. That makes the folded range exactly the messages
	// above, and the extraction deterministic.
	summarizer := &fakeSummarizer{summary: "## 目标\nlater work"}
	if _, err := runCompaction(context.Background(), db, "ses_test", summarizer, compactionSettings{
		keepRecentTokens: 1,
		force:            true,
		model:            "test-model",
	}); err != nil {
		t.Fatalf("runCompaction: %v", err)
	}

	rows, err := session.ListEntries(db, "ses_test", "desc", 0)
	if err != nil {
		t.Fatalf("list entries: %v", err)
	}

	var latest compactionData
	found := false
	for _, row := range rows {
		if row.Type != "compaction" {
			continue
		}
		if err := json.Unmarshal([]byte(row.Data), &latest); err != nil {
			t.Fatalf("decode fold: %v", err)
		}
		found = true
		break
	}
	if !found {
		t.Fatal("no compaction entry was appended")
	}

	readSet := strings.Join(latest.ReadFiles, " ")
	modifiedSet := strings.Join(latest.ModifiedFiles, " ")

	if !strings.Contains(readSet, "earlier_read.go") {
		t.Errorf("the first fold's reads were dropped: %v", latest.ReadFiles)
	}
	if !strings.Contains(modifiedSet, "earlier_write.go") {
		t.Errorf("the first fold's writes were dropped: %v", latest.ModifiedFiles)
	}
	if !strings.Contains(modifiedSet, "later_write.go") {
		t.Errorf("the new fold's write was not recorded: %v", latest.ModifiedFiles)
	}

	// And the replay hands all of it to the next request.
	messages, err := replayMessages(db, "ses_test")
	if err != nil {
		t.Fatalf("replayMessages: %v", err)
	}
	summary := agentSummaryText(messages[0])
	for _, want := range []string{"earlier_read.go", "earlier_write.go", "later_write.go"} {
		if !strings.Contains(summary, want) {
			t.Errorf("the resumed summary does not name %q:\n%s", want, summary)
		}
	}
}

// A fold a hook refused writes no entry, so the next replay is exactly what it
// was before: refusing costs nothing.
func TestARefusedFoldLeavesTheLogAlone(t *testing.T) {
	db := newCompactionDB(t)

	// One message only: no boundary to cut at, so the fold is refused before any
	// summary is requested. That is the same early exit a PreCompact refusal takes,
	// and it is the case where a caller must not append anything.
	appendMessage(t, db, "ent_u1", piagent.UserMessage{Content: piagent.UserText("hello")})

	before, err := session.ListEntries(db, "ses_test", "asc", 0)
	if err != nil {
		t.Fatalf("list before: %v", err)
	}

	// No hook is configured in a test, so this exercises the fold path itself: a
	// session with nothing whole to remove refuses without writing.
	summarizer := &fakeSummarizer{summary: "## 目标\nx"}
	_, refusal := runCompaction(context.Background(), db, "ses_test", summarizer, compactionSettings{
		keepRecentTokens: agent.DefaultKeepRecentTokens,
		model:            "test-model",
	})
	if refusal == nil {
		t.Fatal("a session with no whole turn to fold reported a successful fold")
	}
	if summarizer.calls != 0 {
		t.Errorf("the summarizer was called %d times for a fold that was refused", summarizer.calls)
	}

	after, err := session.ListEntries(db, "ses_test", "asc", 0)
	if err != nil {
		t.Fatalf("list after: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("a refused fold appended %d entries", len(after)-len(before))
	}
}

// A fold's bookkeeping survives the round trip through the store, including the
// file lists a resumed session depends on.
func TestCompactionDataRoundTripsTheFileLists(t *testing.T) {
	encoded, err := json.Marshal(compactionData{
		Summary:       "## 目标\nx",
		ReadFiles:     []string{"a.go"},
		ModifiedFiles: []string{"b.go"},
	})
	if err != nil {
		t.Fatal(err)
	}

	var decoded compactionData
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.ReadFiles) != 1 || decoded.ReadFiles[0] != "a.go" {
		t.Errorf("read files = %v", decoded.ReadFiles)
	}
	if len(decoded.ModifiedFiles) != 1 || decoded.ModifiedFiles[0] != "b.go" {
		t.Errorf("modified files = %v", decoded.ModifiedFiles)
	}
}
