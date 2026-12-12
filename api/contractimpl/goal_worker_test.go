package contractimpl

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"auth/api/contract"
	"auth/internal/core/goal"
	"auth/model"
	"auth/service/session"
)

func TestGoalLongReplay(t *testing.T) {
	db := newCompactionDB(t)
	rows := make([]session.Entry, 0, replayLimit+2)
	for range replayLimit {
		rows = append(rows, session.Entry{Type: "idle"})
	}
	rows = append(rows, session.Entry{Type: "compaction", Data: map[string]string{"summary": "latest fold", "status": "completed"}}, session.Entry{ID: "tail", Type: "message", Data: map[string]any{"role": "user", "content": "tail", "timestamp": 1}})
	if err := session.Append(db, "ses_test", rows...); err != nil {
		t.Fatal(err)
	}
	items, fold, err := replayItems(db, "ses_test")
	if err != nil || fold.Summary != "latest fold" || len(items) != 1 || items[0].EntryID != "tail" {
		t.Fatalf("tail=%v summary=%q err=%v", items, fold.Summary, err)
	}
}
func TestGoalSupervisedTurns(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.SessionInboxModel{}, &model.ProviderModel{}); err != nil {
		t.Fatal(err)
	}
	var s model.SessionModel
	if err := db.First(&s).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Directory, "proof.txt"), []byte("fixture-result-704"), 0600); err != nil {
		t.Fatal(err)
	}
	var checks, turns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string
				Content any
			}
			Stream bool
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if !req.Stream {
			n := checks.Add(1)
			b, _ := json.Marshal(req.Messages)
			if !strings.Contains(string(b), "fixture-result-704") {
				t.Errorf("no observed file in digest: %s", b)
			}
			verdict := "not_met"
			if n == 3 {
				verdict = "met"
			}
			content := fmt.Sprintf(`{"verdict":%q,"reason":"check %d","checklist":[{"text":"read proof","status":"met","evidence":"fixture-result-704"}]}`, verdict, n)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": content}, "finish_reason": "stop"}}})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		var delta any
		finish := "stop"
		if req.Messages[len(req.Messages)-1].Role != "tool" {
			n := turns.Add(1)
			delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": fmt.Sprint("call_", n), "type": "function", "function": map[string]string{"name": "read", "arguments": `{"path":"proof.txt"}`}}}}
			finish = "tool_calls"
		} else {
			delta = map[string]string{"role": "assistant", "content": "checked"}
		}
		b, _ := json.Marshal(map[string]any{"id": "demo", "model": "fixture", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
	}))
	defer srv.Close()
	if err := db.Create(&model.ProviderModel{ID: "fixture", Name: "fixture", Enabled: true, Type: "openai", BaseURL: srv.URL + "/v1", APIKey: "test", DefaultModel: "test"}).Error; err != nil {
		t.Fatal(err)
	}
	call := New(Deps{DB: db})
	if _, err := call(context.Background(), "session.command", &contract.SessionCommandRequest{SessionID: "ses_test", Body: contract.SessionCommandRequestBody{Name: "goal", Text: "read proof"}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		g, err := goal.Latest(db, "ses_test")
		if err != nil {
			t.Fatal(err)
		}
		if g != nil && g.Status == "complete" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("goal=%+v turns=%d checks=%d", g, turns.Load(), checks.Load())
		}
		time.Sleep(25 * time.Millisecond)
	}
	time.Sleep(350 * time.Millisecond)
	if checks.Load() != 3 || turns.Load() != 3 {
		t.Fatalf("turns=%d checks=%d", turns.Load(), checks.Load())
	}
	var count int64
	if err := db.Model(&model.SessionInboxModel{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("synthetic inbox count=%d err=%v", count, err)
	}
}
