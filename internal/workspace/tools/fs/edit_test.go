package fs

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auth/internal/workspace/hashline"
	"auth/internal/workspace/tooling"
)

func TestEditToolExecutesHashlineInput(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample.txt")
	const original = "before\nafter\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	tag := hashline.ForSession("hashline-tool-test").Record(path, original, nil)
	input := "[sample.txt#" + tag + "]\nPUT 2.=2:\n+updated"
	args, err := json.Marshal(map[string]string{"input": input})
	if err != nil {
		t.Fatal(err)
	}

	tool := EditTool()
	schema, ok := tool.Definition.InputSchema.(map[string]interface{})
	if !ok {
		t.Fatalf("schema has type %T", tool.Definition.InputSchema)
	}
	properties, ok := schema["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("edit schema has no properties")
	}
	if _, ok := properties["input"]; !ok {
		t.Fatal("edit schema does not expose input")
	}
	if _, err := tool.Execute(context.Background(), string(args), &tooling.Env{
		CWD:       root,
		SessionID: "hashline-tool-test",
	}); err != nil {
		t.Fatalf("execute hashline edit: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "before\nupdated\n" {
		t.Fatalf("file = %q", got)
	}
}

func TestHashlineSnapshotUsesCanonicalPathAcrossAliases(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample.txt")
	const original = "before\nafter\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	sessionID := "hashline-path-alias-test"
	t.Cleanup(func() { hashline.Forget(sessionID) })
	out, err := ReadTool().Execute(context.Background(), `{"path":"sample.txt"}`, &tooling.Env{CWD: root, SessionID: sessionID})
	if err != nil {
		t.Fatal(err)
	}
	tag := hashline.Tag(original)
	if !strings.HasPrefix(out, "[sample.txt#"+tag+"]\n") {
		t.Fatalf("read returned %q", out)
	}
	args, err := json.Marshal(map[string]string{"input": "[" + path + "#" + tag + "]\nPUT 2.=2:\n+updated"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EditTool().Execute(context.Background(), string(args), &tooling.Env{CWD: root, SessionID: sessionID}); err != nil {
		t.Fatalf("absolute-path patch after canonical read: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "before\nupdated\n" {
		t.Fatalf("file = %q, err = %v", got, err)
	}
}

func TestHashlineRejectsSectionsThatResolveToSameFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample.txt")
	const original = "one\ntwo\nthree\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	sessionID := "hashline-canonical-section-conflict-test"
	key, err := canonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	tag := hashline.ForSession(sessionID).Record(key, original, nil)
	input := "[sample.txt#" + tag + "]\nPUT 1.=1:\n+ONE\n[" + path + "#" + tag + "]\nPUT 3.=3:\n+THREE"
	args, err := json.Marshal(map[string]string{"input": input})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EditTool().Execute(context.Background(), string(args), &tooling.Env{CWD: root, SessionID: sessionID}); err == nil || !strings.Contains(err.Error(), "resolve to the same file") {
		t.Fatalf("expected duplicate physical file rejection, got %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != original {
		t.Fatalf("file = %q, err = %v", got, err)
	}
}

func TestEditToolHashlineRespectsPlanModeForFileOperations(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample.txt")
	const original = "before\nafter\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	sessionID := "hashline-plan-mode-test"
	tag := hashline.ForSession(sessionID).Record(path, original, nil)
	for _, operation := range []string{"REM", "MV moved.txt"} {
		t.Run(operation, func(t *testing.T) {
			args, err := json.Marshal(map[string]string{"input": "[sample.txt#" + tag + "]\n" + operation})
			if err != nil {
				t.Fatal(err)
			}
			_, err = EditTool().Execute(context.Background(), string(args), &tooling.Env{
				CWD:       root,
				SessionID: sessionID,
				PlanMode:  true,
			})
			if err == nil {
				t.Fatal("file operation was allowed in plan mode")
			}
			got, readErr := os.ReadFile(path)
			if readErr != nil || string(got) != original {
				t.Fatalf("source changed: %q, %v", got, readErr)
			}
		})
	}
}

func TestEditToolHashlineMoveRefusesExistingDestination(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.txt")
	destination := filepath.Join(root, "destination.txt")
	if err := os.WriteFile(source, []byte("source\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destination, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sessionID := "hashline-move-destination-test"
	tag := hashline.ForSession(sessionID).Record(source, "source\n", nil)
	args, err := json.Marshal(map[string]string{"input": "[source.txt#" + tag + "]\nMV destination.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EditTool().Execute(context.Background(), string(args), &tooling.Env{CWD: root, SessionID: sessionID}); err == nil {
		t.Fatal("move overwrote an existing destination")
	}
	got, err := os.ReadFile(destination)
	if err != nil || string(got) != "keep\n" {
		t.Fatalf("destination = %q, %v", got, err)
	}
}

func TestEditToolHashlineSurfacesParserWarnings(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample.txt")
	const original = "one\ntwo\nthree\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	sessionID := "hashline-warnings-test"
	t.Cleanup(func() { hashline.Forget(sessionID) })
	tag := hashline.ForSession(sessionID).Record(path, original, nil)
	args, err := json.Marshal(map[string]string{"input": "[sample.txt#" + tag + "]\nPUT 2.=2:\nTWO"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := EditTool().Execute(context.Background(), string(args), &tooling.Env{CWD: root, SessionID: sessionID})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(out, "Warning: Auto-prefixed bare body") {
		t.Fatalf("expected warning in tool output, got %q", out)
	}
}

func TestWriteAndLegacyEditSyncHashlineStore(t *testing.T) {
	root := t.TempDir()
	sessionID := "hashline-write-legacy-sync"
	t.Cleanup(func() { hashline.Forget(sessionID) })
	env := &tooling.Env{CWD: root, SessionID: sessionID}

	writeArgs, _ := json.Marshal(map[string]string{"path": "demo.txt", "content": "one\ntwo\n"})
	writeOut, err := WriteTool().Execute(context.Background(), string(writeArgs), env)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	tagAfterWrite := hashline.Tag("one\ntwo\n")
	if !strings.Contains(writeOut, "[demo.txt#"+tagAfterWrite+"]") {
		t.Fatalf("write output missing hashline header: %q", writeOut)
	}

	// Legacy string-replace edit updates the hashline store to the new tag.
	legacyArgs, _ := json.Marshal(map[string]string{"path": "demo.txt", "oldString": "two", "newString": "TWO"})
	legacyOut, err := EditTool().Execute(context.Background(), string(legacyArgs), env)
	if err != nil {
		t.Fatalf("legacy edit: %v", err)
	}
	tagAfterLegacy := hashline.Tag("one\nTWO\n")
	if !strings.Contains(legacyOut, "[demo.txt#"+tagAfterLegacy+"]") {
		t.Fatalf("legacy edit output missing hashline header: %q", legacyOut)
	}

	// Follow-up hashline edit against tagAfterLegacy succeeds immediately without re-read.
	patchArgs, _ := json.Marshal(map[string]string{"input": "[demo.txt#" + tagAfterLegacy + "]\nPUT 1.=1:\n+ONE"})
	if _, err := EditTool().Execute(context.Background(), string(patchArgs), env); err != nil {
		t.Fatalf("follow-up hashline edit failed: %v", err)
	}
}

func TestSystemRGArgsAlwaysIncludesWithFilename(t *testing.T) {
	args := systemRGArgs(grepArgs{Pattern: "foo"}, "/tmp/single.go", 10)
	found := false
	for _, arg := range args {
		if arg == "--with-filename" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("systemRGArgs missing --with-filename: %v", args)
	}
}
