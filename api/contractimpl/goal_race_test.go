package contractimpl

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"auth/api/contract"
	"auth/internal/core/goal"
	"auth/model"
)

func TestGoalRaces(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.SessionInboxModel{}, &model.ProviderModel{}); err != nil {
		t.Fatal(err)
	}
	var turns atomic.Int32
	review := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Stream bool }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Stream {
			turns.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"id\":\"t\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"claimed\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		select {
		case review <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"{\"verdict\":\"not_met\",\"reason\":\"continue now\"}"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	if err := db.Create(&model.ProviderModel{ID: "mock", Name: "mock", Enabled: true, Type: "openai", APIKey: "fixture", BaseURL: srv.URL + "/v1", DefaultModel: "mock"}).Error; err != nil {
		t.Fatal(err)
	}
	runs := newRunRegistry()
	call := New(Deps{DB: db, Runs: runs})
	ctx := context.Background()
	if _, err := call(ctx, "session.command", &contract.SessionCommandRequest{SessionID: "ses_test", Body: contract.SessionCommandRequestBody{Name: "goal", Text: "stop while checking"}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-review:
	case <-time.After(7 * time.Second):
		t.Fatal("judge never started")
	}
	if _, err := call(ctx, "session.interrupt", &contract.SessionInterruptRequest{SessionID: "ses_test"}); err != nil {
		t.Fatal(err)
	}
	close(release)
	limit := time.Now().Add(5 * time.Second)
	for {
		runs.mu.Lock()
		_, active := runs.workers["ses_test"]
		runs.mu.Unlock()
		if !active {
			break
		}
		if time.Now().After(limit) {
			t.Fatal("worker did not stop")
		}
		time.Sleep(10 * time.Millisecond)
	}
	g, err := goal.Latest(db, "ses_test")
	if err != nil || g == nil || g.Status != "paused" || g.Rounds != 0 || turns.Load() != 1 || g.Reason != "Interrupted by user" {
		t.Fatalf("after late verdict: %+v turns=%d err=%v", g, turns.Load(), err)
	}
}
