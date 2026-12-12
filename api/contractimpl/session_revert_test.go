package contractimpl_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"auth/api/contract"
	"auth/model"
	"auth/service/session"
)

func deleteHTTP(t *testing.T, app http.Handler, path string) (int, []byte) {
	t.Helper()
	req := httptest.NewRequest(http.MethodDelete, path, nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func TestSessionRevertSurgicalUndoRedoAndCommit(t *testing.T) {
	app, dir, db := newAppWithDB(t)
	t.Chdir(dir)
	if err := os.Mkdir("data", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.SessionModel{}, &model.SessionInboxModel{}, &model.TurnSnapshot{}); err != nil {
		t.Fatal(err)
	}

	// Non-git workspace: proves snapshot + revert works even without git!
	appFile := filepath.Join(dir, "app.txt")
	userFile := filepath.Join(dir, "notes.md")
	turn1File := filepath.Join(dir, "created_t1.txt")
	turn2File := filepath.Join(dir, "sub", "created_t2.txt")

	if err := os.WriteFile(appFile, []byte("v0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userFile, []byte("user v0\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch calls.Add(1) {
		case 1:
			_ = os.WriteFile(appFile, []byte("v1\n"), 0o600)
			_ = os.WriteFile(turn1File, []byte("from turn 1\n"), 0o600)
		case 2:
			_ = os.WriteFile(appFile, []byte("v2\n"), 0o600)
			_ = os.MkdirAll(filepath.Dir(turn2File), 0o755)
			_ = os.WriteFile(turn2File, []byte("from turn 2\n"), 0o600)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()

	if err := db.Create(&model.ProviderModel{
		ID:           "mock",
		Name:         "mock",
		Type:         "openai",
		BaseURL:      upstream.URL + "/v1",
		APIKey:       "fixture",
		DefaultModel: "fixture",
		Enabled:      true,
	}).Error; err != nil {
		t.Fatal(err)
	}

	row, err := session.Create(db, session.CreateInput{Directory: dir, Title: "Revert Fixture"})
	if err != nil {
		t.Fatal(err)
	}

	for i, id := range []string{"msg_rev_turn1", "msg_rev_turn2"} {
		if code, body := post(t, app, "/api/session/"+row.ID+"/prompt", map[string]string{"id": id, "text": id}); code >= 300 {
			t.Fatalf("prompt %s: %d %s", id, code, body)
		}
		deadline := time.Now().Add(6 * time.Second)
		for {
			var count int64
			if err := db.Model(&model.SessionEntryModel{}).Where("session_id = ? AND type = ?", row.ID, "idle").Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			if count == int64(i+1) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("turn %s did not settle", id)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// User manually edits notes.md in IDE after both AI turns.
	if err := os.WriteFile(userFile, []byte("user manual edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	readFile := func(p string) string {
		t.Helper()
		b, rErr := os.ReadFile(p)
		if rErr != nil {
			t.Fatalf("read %s: %v", p, rErr)
		}
		return string(b)
	}
	assertAbsent := func(p string) {
		t.Helper()
		if _, sErr := os.Stat(p); !os.IsNotExist(sErr) {
			t.Fatalf("expected %s to be absent, stat err = %v", p, sErr)
		}
	}

	stageURL := "/api/session/" + row.ID + "/revert/stage"
	clearURL := "/api/session/" + row.ID + "/revert"
	commitURL := "/api/session/" + row.ID + "/revert/commit"

	// 1. Undo Turn 2: app.txt -> v1, sub/created_t2.txt deleted, created_t1.txt kept, notes.md untouched!
	code, body := post(t, app, stageURL, map[string]any{"messageID": "msg_rev_turn2"})
	if code != 200 {
		t.Fatalf("stage turn2: %d %s", code, body)
	}
	var stageResp contract.SessionRevertStageResponseBody
	if err := json.Unmarshal(body, &stageResp); err != nil {
		t.Fatalf("decode stage response: %v", err)
	}
	if stageResp.Data.Snapshot == nil || *stageResp.Data.Snapshot == "" || len(stageResp.Data.Files) != 2 {
		t.Fatalf("expected snapshot + 2 reverted files, got %+v", stageResp.Data)
	}
	if got := readFile(appFile); got != "v1\n" {
		t.Fatalf("app.txt after undo turn2 = %q, want v1", got)
	}
	if got := readFile(turn1File); got != "from turn 1\n" {
		t.Fatalf("created_t1.txt = %q", got)
	}
	assertAbsent(turn2File)
	assertAbsent(filepath.Dir(turn2File))
	if got := readFile(userFile); got != "user manual edit\n" {
		t.Fatalf("notes.md was clobbered: %q", got)
	}

	// 2. Continue Undo to Turn 1: app.txt -> v0, created_t1.txt deleted, notes.md STILL untouched!
	code, body = post(t, app, stageURL, map[string]any{"messageID": "msg_rev_turn1"})
	if code != 200 {
		t.Fatalf("stage turn1: %d %s", code, body)
	}
	if got := readFile(appFile); got != "v0\n" {
		t.Fatalf("app.txt after undo turn1 = %q, want v0", got)
	}
	assertAbsent(turn1File)
	assertAbsent(turn2File)
	if got := readFile(userFile); got != "user manual edit\n" {
		t.Fatalf("notes.md was clobbered after second undo: %q", got)
	}

	// 3. Switch staged target forward back to Turn 2: app.txt -> v1, created_t1.txt recreated!
	code, body = post(t, app, stageURL, map[string]any{"messageID": "msg_rev_turn2"})
	if code != 200 {
		t.Fatalf("re-stage turn2: %d %s", code, body)
	}
	if got := readFile(appFile); got != "v1\n" {
		t.Fatalf("app.txt after re-stage turn2 = %q, want v1", got)
	}
	if got := readFile(turn1File); got != "from turn 1\n" {
		t.Fatalf("created_t1.txt not recreated: %q", got)
	}
	assertAbsent(turn2File)

	// 4. Redo (clear): restores workspace completely back to pre-undo (v2 + both created files + user edit)!
	code, body = deleteHTTP(t, app, clearURL)
	if code != 204 && code != 200 {
		t.Fatalf("clear revert: %d %s", code, body)
	}
	if got := readFile(appFile); got != "v2\n" {
		t.Fatalf("app.txt after redo = %q, want v2", got)
	}
	if got := readFile(turn1File); got != "from turn 1\n" {
		t.Fatalf("created_t1.txt after redo = %q", got)
	}
	if got := readFile(turn2File); got != "from turn 2\n" {
		t.Fatalf("created_t2.txt after redo = %q", got)
	}
	if got := readFile(userFile); got != "user manual edit\n" {
		t.Fatalf("notes.md after redo = %q", got)
	}

	// 5. files=false (takeBack) must leave disk completely untouched.
	code, body = post(t, app, stageURL, map[string]any{"messageID": "msg_rev_turn2", "files": false})
	if code != 200 {
		t.Fatalf("stage files=false: %d %s", code, body)
	}
	if got := readFile(appFile); got != "v2\n" {
		t.Fatalf("files=false unexpectedly changed app.txt: %q", got)
	}
	if got := readFile(turn2File); got != "from turn 2\n" {
		t.Fatalf("files=false unexpectedly changed created_t2.txt: %q", got)
	}

	// 6. Stage with files=true and Commit: keeps v1 on disk, rewinds leaf, clears revert columns.
	code, body = post(t, app, stageURL, map[string]any{"messageID": "msg_rev_turn2"})
	if code != 200 {
		t.Fatalf("stage before commit: %d %s", code, body)
	}
	code, body = post(t, app, commitURL, map[string]any{})
	if code != 204 && code != 200 {
		t.Fatalf("commit revert: %d %s", code, body)
	}
	if got := readFile(appFile); got != "v1\n" {
		t.Fatalf("app.txt after commit = %q, want v1", got)
	}
	assertAbsent(turn2File)
	if got := readFile(userFile); got != "user manual edit\n" {
		t.Fatalf("notes.md after commit = %q", got)
	}
}
