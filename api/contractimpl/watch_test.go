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
