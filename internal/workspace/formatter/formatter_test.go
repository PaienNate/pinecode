package formatter

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormatFileFormatsGoWithGofmt(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("gofmt"); err != nil {
		t.Skip("gofmt not installed")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.go")
	unformatted := "package sample\n\nfunc   Add(a,b int)int{\nreturn a+b\n}\n"
	if err := os.WriteFile(path, []byte(unformatted), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	res := FormatFile(context.Background(), path, dir)
	if !res.Formatted || res.Tool != "gofmt" {
		t.Fatalf("expected gofmt to format file, got %+v", res)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(got), "func Add(a, b int) int {") {
		t.Fatalf("unexpected formatted output:\n%s", string(got))
	}
}
