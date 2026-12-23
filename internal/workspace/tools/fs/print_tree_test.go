package fs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auth/internal/workspace/tooling"
)

func TestListFollowsSymlinkedDirectories(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "real", "nested")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "leaf.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(filepath.Join(root, "real"), link); err != nil {
		t.Skipf("symlink not available: %v", err)
	}

	out, err := ListTool().Execute(context.Background(), `{"path":".","depth":3}`, &tooling.Env{CWD: root})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(out, "linked/") {
		t.Fatalf("expected symlinked directory to be marked as a directory, got:\n%s", out)
	}
	if !strings.Contains(out, "nested/") || !strings.Contains(out, "leaf.txt") {
		t.Fatalf("expected symlinked directory's subtree to be listed, got:\n%s", out)
	}
}
