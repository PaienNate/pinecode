package contractimpl

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestBuildLogsZip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	nested := filepath.Join(dir, "2026-12-11")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nested, "info.log"), []byte("hello log\n"), 0o600); err != nil {
		t.Fatalf("write info.log: %v", err)
	}

	raw, err := buildLogsZip(dir, 1024*1024)
	if err != nil {
		t.Fatalf("buildLogsZip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "2026-12-11/info.log" {
		t.Fatalf("unexpected zip entries: %+v", zr.File)
	}

	// Empty directory still yields a valid ZIP containing README.txt.
	emptyRaw, err := buildLogsZip(t.TempDir(), 1024)
	if err != nil {
		t.Fatalf("buildLogsZip(empty): %v", err)
	}
	ezr, err := zip.NewReader(bytes.NewReader(emptyRaw), int64(len(emptyRaw)))
	if err != nil {
		t.Fatalf("open empty zip: %v", err)
	}
	if len(ezr.File) != 1 || ezr.File[0].Name != "README.txt" {
		t.Fatalf("unexpected empty zip entries: %+v", ezr.File)
	}
}
