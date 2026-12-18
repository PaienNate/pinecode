package agent

import (
	"encoding/json"
	"strings"
	"testing"

	piagent "github.com/PaienNate/pineagent"
)

// toolCallMessage is an assistant message that asked for one tool call.
func toolCallMessage(name, args string) piagent.AgentMessage {
	return piagent.AssistantMessage{
		Content: piagent.ContentList{
			piagent.ToolCall{ID: "call_" + name, Name: name, Arguments: json.RawMessage(args)},
		},
	}
}

// The extraction is deterministic, so its whole contract can be pinned: which
// tools name a file, in which list, and in what order.
func TestExtractFileOperationsSortsByWhatTheCallDid(t *testing.T) {
	items := []Item{
		{EntryID: "1", Message: user("look at the cut logic")},
		{EntryID: "2", Message: toolCallMessage("read", `{"path":"internal/agent/cut.go"}`)},
		{EntryID: "3", Message: toolCallMessage("edit", `{"path":"internal/agent/compact.go","oldString":"a","newString":"b"}`)},
		{EntryID: "4", Message: toolCallMessage("write", `{"path":"internal/agent/fileops.go","content":"package agent"}`)},
		{EntryID: "5", Message: toolCallMessage("apply_patch", `{"path":"api/contractimpl/compaction.go","patch":"*** Begin Patch"}`)},
		// A search names a directory to look in, not a file a later turn reopens.
		{EntryID: "6", Message: toolCallMessage("grep", `{"pattern":"FindCut","path":"internal"}`)},
		// A shell command may edit anything; nothing in the call says which file.
		{EntryID: "7", Message: toolCallMessage("shell", `{"command":"gofmt -w ./internal"}`)},
	}

	operations := ExtractFileOperations(items)

	if want := []string{"internal/agent/cut.go"}; !equalPaths(operations.Read, want) {
		t.Errorf("read = %v, want %v", operations.Read, want)
	}
	want := []string{
		"internal/agent/compact.go",
		"internal/agent/fileops.go",
		"api/contractimpl/compaction.go",
	}
	if !equalPaths(operations.Modified, want) {
		t.Errorf("modified = %v, want %v", operations.Modified, want)
	}
}

// A path named twice is one entry: the list is a working set, not an audit log.
func TestExtractFileOperationsListsAPathOnce(t *testing.T) {
	items := []Item{
		{EntryID: "1", Message: toolCallMessage("read", `{"path":"a.go"}`)},
		{EntryID: "2", Message: toolCallMessage("read", `{"path":"a.go"}`)},
		{EntryID: "3", Message: toolCallMessage("read", `{"path":"b.go"}`)},
	}

	operations := ExtractFileOperations(items)
	if want := []string{"a.go", "b.go"}; !equalPaths(operations.Read, want) {
		t.Errorf("read = %v, want %v", operations.Read, want)
	}
}

// Malformed arguments are a call this extraction cannot read, not a reason to
// stop reading the rest of the log.
func TestExtractFileOperationsSkipsUnreadableArguments(t *testing.T) {
	items := []Item{
		{EntryID: "1", Message: toolCallMessage("read", `not json`)},
		{EntryID: "2", Message: toolCallMessage("read", `{"path":""}`)},
		{EntryID: "3", Message: toolCallMessage("read", `{"path":"a.go"}`)},
	}

	operations := ExtractFileOperations(items)
	if want := []string{"a.go"}; !equalPaths(operations.Read, want) {
		t.Errorf("read = %v, want %v", operations.Read, want)
	}
}

// A second fold only sees the messages since the first boundary. Without the
// merge, every file the earlier folds covered would be forgotten exactly when
// the conversation is long enough to need them.
func TestMergeKeepsTheEarlierFoldsWork(t *testing.T) {
	earlier := FileOperations{
		Read:     []string{"a.go", "b.go"},
		Modified: []string{"b.go"},
	}
	later := FileOperations{
		Read:     []string{"b.go", "c.go"},
		Modified: []string{"c.go"},
	}

	merged := later.Merge(earlier)

	if want := []string{"a.go", "b.go", "c.go"}; !equalPaths(merged.Read, want) {
		t.Errorf("read = %v, want %v", merged.Read, want)
	}
	if want := []string{"b.go", "c.go"}; !equalPaths(merged.Modified, want) {
		t.Errorf("modified = %v, want %v", merged.Modified, want)
	}
}

func TestFileOperationsRenderLeavesOutEmptyLists(t *testing.T) {
	if rendered := (FileOperations{}).Render(); rendered != "" {
		t.Errorf("empty operations rendered %q, want nothing", rendered)
	}

	rendered := FileOperations{Modified: []string{"a.go"}}.Render()
	if strings.Contains(rendered, "<read-files>") {
		t.Errorf("a fold that read nothing must not announce reads: %s", rendered)
	}
	if !strings.Contains(rendered, "<modified-files>\na.go\n</modified-files>") {
		t.Errorf("modified list missing: %s", rendered)
	}
}

// equalPaths compares two path lists, treating nil and empty as the same.
func equalPaths(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}

	return true
}

func TestExtractFileOperationsIncludesHashlineEdits(t *testing.T) {
	items := []Item{
		{
			Message: piagent.AssistantMessage{
				Content: piagent.ContentList{
					piagent.ToolCall{
						Name:      "edit",
						Arguments: []byte(`{"input":"[src/a.go#1A2B]\nPUT 1.=1:\n+x\n[src/old.go#2B3C]\nMV src/new.go\n"}`),
					},
				},
			},
		},
	}
	ops := ExtractFileOperations(items)
	want := []string{"src/a.go", "src/old.go", "src/new.go"}
	if !equalPaths(ops.Modified, want) {
		t.Fatalf("Modified = %v, want %v", ops.Modified, want)
	}
}
