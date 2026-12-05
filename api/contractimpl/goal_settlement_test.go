package contractimpl

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"auth/api/contract"
	"auth/internal/goal"
	"auth/model"
	"gorm.io/gorm"
)

// Report actual worker usage on the wire, not through a hand-built turn result.
func goalUsageStream(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, `data: {"id":"a","choices":[{"index":0,"delta":{"role":"assistant","content":"observed"},"finish_reason":"stop"}]}

data: {"id":"a","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":3,"total_tokens":15}}

data: [DONE]

`)
}
func goalSettlementDB(t *testing.T, handler http.HandlerFunc) *gorm.DB {
	t.Helper()
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.SessionInboxModel{}, &model.ProviderModel{}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	if err := db.Create(&model.ProviderModel{ID: "mock", Name: "mock", Enabled: true, Type: "openai", APIKey: "fixture", BaseURL: srv.URL + "/v1", DefaultModel: "fixture"}).Error; err != nil {
		t.Fatal(err)
	}
	return db
}
func goalCmd(t *testing.T, call contract.Handler, text string) {
	t.Helper()
	if _, err := call(context.Background(), "session.command", &contract.SessionCommandRequest{SessionID: "ses_test", Body: contract.SessionCommandRequestBody{Name: "goal", Text: text}}); err != nil {
		t.Fatal(err)
	}
}
func waitGoalIdle(t *testing.T, r *runRegistry) {
	t.Helper()
	end := time.Now().Add(10 * time.Second)
	for time.Now().Before(end) {
		r.mu.Lock()
		_, busy := r.workers["ses_test"]
		r.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("worker did not stop")
}
func TestGoalUsageSurvivesPauseResumeDuringReview(t *testing.T) {
	var turns, judges atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	db := goalSettlementDB(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Stream bool }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Stream {
			turns.Add(1)
			goalUsageStream(w)
			return
		}
		v := `{"verdict":"needs_user","reason":"new review"}`
		if judges.Add(1) == 1 {
			close(entered)
			<-release
			v = `{"verdict":"impossible","reason":"obsolete review"}`
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, v)
	})
	r := newRunRegistry()
	call := New(Deps{DB: db, Runs: r})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
		waitGoalIdle(t, r)
	}()
	goalCmd(t, call, "--tokens 100 check usage")
	select {
	case <-entered:
	case <-time.After(8 * time.Second):
		t.Fatal("judge never started")
	}
	check := func(status string, used int64) *goal.State {
		t.Helper()
		g, err := goal.Latest(db, "ses_test")
		if err != nil || g == nil {
			t.Fatalf("load goal: %v, %v", g, err)
		}
		if g.Status != status || g.TokensUsed != used {
			t.Errorf("status=%s used=%d, want %s %d", g.Status, g.TokensUsed, status, used)
		}
		return g
	}
	goalCmd(t, call, "pause")
	check("paused", 15)
	goalCmd(t, call, "resume")
	check("active", 15)
	close(release)
	waitGoalIdle(t, r)
	g := check("paused", 30)
	if turns.Load() != 2 || judges.Load() != 2 || g.Reason != "new review" || g.Rounds != 0 {
		t.Fatalf("late review applied: turns=%d reviews=%d goal=%+v", turns.Load(), judges.Load(), g)
	}
}
