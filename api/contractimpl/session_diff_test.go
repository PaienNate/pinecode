package contractimpl_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"auth/api/contract"
	"auth/model"
	"auth/service/session"
)

func TestSessionDiffUsesCompletedTurnSnapshots(t *testing.T) {
	app, dir, db := newAppWithDB(t)
	t.Chdir(dir)
	if err := os.Mkdir("data", 0700); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.SessionInboxModel{}, &model.TurnSnapshot{}); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	path := filepath.Join(dir, "example.txt")
	if err := os.WriteFile(path, []byte("original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := "second turn\n"
		if calls.Add(1) == 1 {
			value = "first turn\n"
		}
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if err := os.WriteFile(filepath.Join(dir, "data", "private.txt"), []byte(value), 0600); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()
	if err := db.Create(&model.ProviderModel{ID: "mock", Name: "mock", Type: "openai", BaseURL: upstream.URL + "/v1", APIKey: "fixture", DefaultModel: "fixture", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	row, err := session.Create(db, session.CreateInput{Directory: dir, Title: "Fixture"})
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"msg_turn_first", "msg_turn_second"} {
		if code, body := post(t, app, "/api/session/"+row.ID+"/prompt", map[string]string{"id": id, "text": id}); code >= 300 {
			t.Fatalf("prompt: %d %s", code, body)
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
				t.Fatal("turn did not settle")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if err := os.WriteFile(path, []byte("not part of either turn\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ query, from, to string }{{"from=msg_turn_first", "original", "first turn"}, {"", "first turn", "second turn"}, {"from=msg_turn_first&to=msg_turn_second", "original", "second turn"}} {
		code, body := get(t, app, "/api/session/"+row.ID+"/diff?"+tc.query)
		var diff contract.SessionDiffResponseBody
		err := json.Unmarshal(body, &diff)
		if code != 200 || err != nil || len(diff.Data) != 1 || diff.Data[0].File != "example.txt" || !strings.Contains(diff.Data[0].Patch, "-"+tc.from) || !strings.Contains(diff.Data[0].Patch, "+"+tc.to) || strings.Contains(diff.Data[0].Patch, "not part") {
			t.Fatalf("%s: %d %s (%v)", tc.query, code, body, err)
		}
	}
	var boundaries []model.SessionEntryModel
	if err := db.Where("session_id = ? AND type = ?", row.ID, "idle").Order("seq").Find(&boundaries).Error; err != nil || len(boundaries) != 2 {
		t.Fatalf("idle entries: %v %v", boundaries, err)
	}
	treePath := "/api/session/" + row.ID + "/tree"
	if code, body := post(t, app, treePath, contract.SessionTreeSelectBody{EntryID: boundaries[0].ID, ExpectedLeaf: boundaries[1].ID}); code != 204 {
		t.Fatalf("select first turn: %d %s", code, body)
	}
	diffPath := "/api/session/" + row.ID + "/diff"
	if code, body := get(t, app, diffPath); code != 200 || !strings.Contains(string(body), "+first turn") || strings.Contains(string(body), "+second turn") {
		t.Fatalf("diff on selected branch: %d %s", code, body)
	}
	if code, body := get(t, app, diffPath+"?from=msg_turn_second"); code != 404 {
		t.Fatalf("sibling prompt should be absent: %d %s", code, body)
	}
}
