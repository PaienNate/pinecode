package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

func openTestRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("OpenRoot(%s): %v", dir, err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func TestTooBroadRejectsRootAndHome(t *testing.T) {
	t.Parallel()

	if !TooBroad("/") {
		t.Fatal("expected / to be rejected as too broad")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if !TooBroad(home) {
			t.Fatalf("expected home dir %q to be rejected as too broad", home)
		}
	}
	if TooBroad(t.TempDir()) {
		t.Fatal("temp dir unexpectedly rejected as too broad")
	}
}

func TestCaptureNonGitWalkerIncrementalAndRestore(t *testing.T) {
	t.Parallel()

	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	work := t.TempDir()
	// Non-git workspace with a .gitignore and ignored directory.
	if err := os.WriteFile(filepath.Join(work, ".gitignore"), []byte("ignored.log\nsecret/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "main.go"), []byte("package main\n// v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "user.md"), []byte("user original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "ignored.log"), []byte("skip me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(work, "secret"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "secret", "key.txt"), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Oversized untracked file (> 2 MiB) should be skipped without failing Capture.
	big := bytes.Repeat([]byte("a"), int(DefaultUntrackedFileLimit)+1024)
	if err := os.WriteFile(filepath.Join(work, "huge.bin"), big, 0o600); err != nil {
		t.Fatal(err)
	}

	root := openTestRoot(t, work)
	ctx := context.Background()

	m1, err := store.Capture(ctx, root, work, nil, nil)
	if err != nil {
		t.Fatalf("Capture #1: %v", err)
	}
	if _, ok := m1.Files["main.go"]; !ok {
		t.Fatalf("missing main.go in %+v", m1.Files)
	}
	if _, ok := m1.Files["ignored.log"]; ok {
		t.Fatal("ignored.log should have been skipped by .gitignore")
	}
	if _, ok := m1.Files["secret/key.txt"]; ok {
		t.Fatal("secret/key.txt should have been skipped by .gitignore")
	}
	if !slices.Contains(m1.Skipped, "huge.bin") {
		t.Fatalf("expected huge.bin in Skipped, got %v", m1.Skipped)
	}

	// Simulate AI turn: edit main.go, add nested/new.txt; user manually edits user.md.
	if err := os.WriteFile(filepath.Join(work, "main.go"), []byte("package main\n// v2 by AI\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(work, "nested", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "nested", "sub", "new.txt"), []byte("created by AI\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	m2, err := store.Capture(ctx, root, work, m1, nil)
	if err != nil {
		t.Fatalf("Capture #2: %v", err)
	}
	changed := ChangedPathsManifest(m1, m2)
	if !slices.Equal(changed, []string{"main.go", "nested/sub/new.txt"}) {
		t.Fatalf("changed = %v, want [main.go nested/sub/new.txt]", changed)
	}

	// User now edits user.md AFTER the AI turn.
	if err := os.WriteFile(filepath.Join(work, "user.md"), []byte("user manual edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Surgical restore: only restore files changed by the AI turn back to m1.
	eMain := m1.Files["main.go"]
	applied, err := store.Restore(ctx, root, work, map[string]*Entry{
		"main.go":            &eMain,
		"nested/sub/new.txt": nil, // delete newly created file
	})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if !slices.Equal(applied, []string{"main.go", "nested/sub/new.txt"}) {
		t.Fatalf("applied = %v", applied)
	}

	// main.go is back to v1; nested/sub/new.txt AND empty nested/ are gone; user.md is untouched!
	gotMain, err := os.ReadFile(filepath.Join(work, "main.go"))
	if err != nil || string(gotMain) != "package main\n// v1\n" {
		t.Fatalf("main.go after restore = %q (%v)", string(gotMain), err)
	}
	if _, err := os.Stat(filepath.Join(work, "nested")); !os.IsNotExist(err) {
		t.Fatalf("expected empty parent dir nested/ to be removed, stat err = %v", err)
	}
	gotUser, err := os.ReadFile(filepath.Join(work, "user.md"))
	if err != nil || string(gotUser) != "user manual edit\n" {
		t.Fatalf("user.md was clobbered! got %q (%v)", string(gotUser), err)
	}

	// Diff between m1 and m2 matches expected unified patch.
	b1, _ := EncodeManifest(m1)
	b2, _ := EncodeManifest(m2)
	diffs, err := store.DiffSnapshots(b1, b2, nil, 3)
	if err != nil || len(diffs) != 2 {
		t.Fatalf("DiffSnapshots = %+v (%v)", diffs, err)
	}
	if diffs[0].File != "main.go" || !strings.Contains(diffs[0].Patch, "-// v1") || !strings.Contains(diffs[0].Patch, "+// v2 by AI") {
		t.Fatalf("unexpected diff for main.go: %+v", diffs[0])
	}
}

func TestCaptureGitTrackedAllowsLargerThanUntrackedLimit(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	work := t.TempDir()
	if out, err := exec.Command("git", "-C", work, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	// 3 MiB tracked file (> 2 MiB untracked cap, < 16 MiB tracked cap) must be captured.
	data := bytes.Repeat([]byte("x"), 3<<20)
	if err := os.WriteFile(filepath.Join(work, "tracked.dat"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", work, "add", "tracked.dat").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v %s", err, out)
	}

	root := openTestRoot(t, work)
	m, err := store.Capture(context.Background(), root, work, nil, nil)
	if err != nil {
		t.Fatalf("Capture git: %v", err)
	}
	if _, ok := m.Files["tracked.dat"]; !ok {
		t.Fatalf("expected 3 MiB tracked.dat to be captured, skipped=%v", m.Skipped)
	}
}

func TestRestoreFailFastOnMissingBlobAndSweep(t *testing.T) {
	t.Parallel()

	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "keep.txt"), []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := openTestRoot(t, work)

	missingHash := strings.Repeat("a", 64)
	_, err = store.Restore(context.Background(), root, work, map[string]*Entry{
		"keep.txt": {Hash: missingHash, Size: 3},
	})
	if !errors.Is(err, ErrBlobNotFound) {
		t.Fatalf("expected ErrBlobNotFound, got %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(work, "keep.txt"))
	if string(got) != "original" {
		t.Fatalf("workspace mutated despite fail-fast error: %q", string(got))
	}

	// Test Sweep removes unreferenced blobs when grace == 0 and keeps referenced ones.
	hKeep, err := store.PutBlob([]byte("keep-blob"))
	if err != nil {
		t.Fatal(err)
	}
	hDrop, err := store.PutBlob([]byte("drop-blob"))
	if err != nil {
		t.Fatal(err)
	}
	removed, err := store.Sweep(map[string]struct{}{hKeep: {}}, 0)
	if err != nil || removed != 1 {
		t.Fatalf("Sweep = (%d, %v), want (1, nil)", removed, err)
	}
	if !store.HasBlob(hKeep) || store.HasBlob(hDrop) {
		t.Fatalf("Sweep state wrong: keep=%v drop=%v", store.HasBlob(hKeep), store.HasBlob(hDrop))
	}

	// Grace period protects newly written unreferenced blobs.
	hFresh, err := store.PutBlob([]byte("fresh-blob"))
	if err != nil {
		t.Fatal(err)
	}
	removed, err = store.Sweep(map[string]struct{}{}, time.Hour)
	if err != nil || removed != 0 || !store.HasBlob(hFresh) {
		t.Fatalf("grace period failed: removed=%d err=%v has=%v", removed, err, store.HasBlob(hFresh))
	}
}

func TestReadBlobLegacyLargeWindowAndConcurrentPut(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	store, err := NewStore(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Compress a >2 MiB payload with the legacy default 8 MiB zstd window and
	// verify the low-memory decoder still reads and validates it cleanly.
	legacyEnc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		t.Fatalf("new legacy zstd writer: %v", err)
	}
	defer func() { _ = legacyEnc.Close() }()

	payload := bytes.Repeat([]byte("pinecode-legacy-snapshot-payload-0123456789\n"), 60_000)
	sum := sha256.Sum256(payload)
	hash := hex.EncodeToString(sum[:])
	target, err := store.blobPath(hash)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		t.Fatal(err)
	}
	compressed := legacyEnc.EncodeAll(payload, nil)
	if err := os.WriteFile(target, compressed, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := store.ReadBlob(hash)
	if err != nil {
		t.Fatalf("ReadBlob legacy 8 MiB blob: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("legacy blob mismatch: got %d bytes, want %d", len(got), len(payload))
	}

	// Verify concurrent PutBlob/ReadBlob works safely under concurrency=2.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			data := bytes.Repeat([]byte{byte('a' + idx), '\n'}, 128*1024)
			h, putErr := store.PutBlob(data)
			if putErr != nil {
				errs <- putErr
				return
			}
			out, readErr := store.ReadBlob(h)
			if readErr != nil {
				errs <- readErr
				return
			}
			if !bytes.Equal(out, data) {
				errs <- errors.New("concurrent roundtrip mismatch")
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent snapshot error: %v", e)
	}
}
