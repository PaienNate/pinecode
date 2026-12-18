package contractimpl_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"auth/api/contract"
)

func TestWatchedFileChangeAndCancellation(t *testing.T) {
	app, dir := newApp(t)
	name := filepath.Join(dir, "watched.txt")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("first")
	events, cancel := contract.SubscribeEvents()
	defer cancel()
	path := "/api/experimental/fs/watch"
	if code, body := post(t, app, path, map[string]string{"path": "../watched.txt"}); code != 400 {
		t.Fatalf("outside path: %d %s", code, body)
	}
	if code, body := post(t, app, path, map[string]string{"path": "watched.txt"}); code != 204 {
		t.Fatalf("watch: %d %s", code, body)
	}
	write("second, longer")
	select {
	case event := <-events:
		if event["type"] != "filesystem.changed" || event["data"].(map[string]any)["file"] != name {
			t.Fatalf("unexpected event: %v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing file event")
	}
	q := httptest.NewRequest(http.MethodDelete, path, bytes.NewBufferString(`{"path":"watched.txt"}`))
	q.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	app.ServeHTTP(w, q)
	if w.Code != 204 {
		t.Fatalf("unwatch: %d %s", w.Code, w.Body)
	}
	write("third, even longer")
	select {
	case event := <-events:
		t.Fatalf("event after unwatch: %v", event)
	case <-time.After(600 * time.Millisecond):
	}
}

func TestWatchedDirectoryCreateAndRemove(t *testing.T) {
	app, dir := newApp(t)
	sub := filepath.Join(dir, "src")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	events, cancel := contract.SubscribeEvents()
	defer cancel()

	watchURL := "/api/experimental/fs/watch"
	// Watch workspace root "." and subdirectory "src"
	if code, body := post(t, app, watchURL, map[string]string{"path": "."}); code != 204 {
		t.Fatalf("watch root: %d %s", code, body)
	}
	if code, body := post(t, app, watchURL, map[string]string{"path": "src"}); code != 204 {
		t.Fatalf("watch sub: %d %s", code, body)
	}

	waitForEvent := func(wantFile, wantAction string) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case event := <-events:
				if event["type"] != "filesystem.changed" {
					continue
				}
				data, _ := event["data"].(map[string]any)
				if data["file"] == wantFile && data["event"] == wantAction {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for filesystem.changed file=%s event=%s", wantFile, wantAction)
			}
		}
	}

	// External / AI creation in root and subdirectory
	rootFile := filepath.Join(dir, "ai_created.txt")
	if err := os.WriteFile(rootFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForEvent(rootFile, "add")

	subFile := filepath.Join(sub, "module.go")
	if err := os.WriteFile(subFile, []byte("package src\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForEvent(subFile, "add")

	// Removal emits unlink
	if err := os.Remove(subFile); err != nil {
		t.Fatal(err)
	}
	waitForEvent(subFile, "unlink")

	// Unwatch subdirectory stops events for it
	del := httptest.NewRequest(http.MethodDelete, watchURL, bytes.NewBufferString(`{"path":"src"}`))
	del.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, del)
	if rec.Code != 204 {
		t.Fatalf("unwatch sub: %d %s", rec.Code, rec.Body)
	}
	afterFile := filepath.Join(sub, "after_unwatch.go")
	if err := os.WriteFile(afterFile, []byte("package src\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		data, _ := event["data"].(map[string]any)
		if data["file"] == afterFile {
			t.Fatalf("unexpected event after unwatch: %v", event)
		}
	case <-time.After(350 * time.Millisecond):
	}
}

func TestWatchedMultipleFilesGroupedAndResumesOnSubscriber(t *testing.T) {
	app, dir := newApp(t)
	fileA := filepath.Join(dir, "a.txt")
	fileB := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(fileA, []byte("a1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("b1"), 0o600); err != nil {
		t.Fatal(err)
	}

	watchURL := "/api/experimental/fs/watch"
	if code, body := post(t, app, watchURL, map[string]string{"path": "a.txt"}); code != 204 {
		t.Fatalf("watch a: %d %s", code, body)
	}
	if code, body := post(t, app, watchURL, map[string]string{"path": "b.txt"}); code != 204 {
		t.Fatalf("watch b: %d %s", code, body)
	}

	// Modify both files while no SSE subscriber is connected, then subscribe
	// and verify both changes are detected on the resumed tick.
	if err := os.WriteFile(fileA, []byte("a2-updated"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("b2-updated"), 0o600); err != nil {
		t.Fatal(err)
	}

	events, cancel := contract.SubscribeEvents()
	defer cancel()

	seen := map[string]bool{}
	deadline := time.After(3 * time.Second)
	for len(seen) < 2 {
		select {
		case event := <-events:
			if event["type"] != "filesystem.changed" {
				continue
			}
			data, _ := event["data"].(map[string]any)
			if f, ok := data["file"].(string); ok && (f == fileA || f == fileB) {
				seen[f] = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for both file events, seen=%v", seen)
		}
	}
}
