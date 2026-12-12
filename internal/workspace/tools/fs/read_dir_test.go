package fs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auth/internal/workspace/tooling"
)

func TestReadRecursiveDirectorySkipsNodeModulesAndCapsEntries(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "node_modules", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "node_modules", "pkg", "index.js"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "keep.go"), []byte("package main"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := ReadTool().Execute(context.Background(), `{"path":".","recursive":true}`, &tooling.Env{CWD: root})
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if strings.Contains(out, "node_modules") {
		t.Fatalf("expected node_modules to be skipped, got: %q", out)
	}
	if !strings.Contains(out, "keep.go") {
		t.Fatalf("expected keep.go in output, got: %q", out)
	}

	// Verify entry cap stops cleanly on very large directories.
	bigDir := filepath.Join(root, "many")
	if err := os.MkdirAll(bigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range readDirMaxEntries + 20 {
		if err := os.WriteFile(filepath.Join(bigDir, fmt.Sprintf("f%04d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	capped, err := ReadTool().Execute(context.Background(), `{"path":"many","recursive":true}`, &tooling.Env{CWD: root})
	if err != nil {
		t.Fatalf("read big dir: %v", err)
	}
	if !strings.Contains(capped, "truncated at") {
		t.Fatalf("expected truncation notice for >%d entries", readDirMaxEntries)
	}
}
