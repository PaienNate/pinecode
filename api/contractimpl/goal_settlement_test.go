package contractimpl

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/core/goal"
	"auth/model"
)

// Report actual worker usage on the wire, not through a hand-built turn result.
func goalUsageStream(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, `data: {"id":"a","choices":[{"index":0,"delta":{"role":"assistant","content":"observed"},"finish_reason":"stop"}]}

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

func TestGoalWrapupTransientFailureStops(t *testing.T) {
	var work, summaries atomic.Int32
	db := goalSettlementDB(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream   bool
			Tools    []json.RawMessage
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if !req.Stream {
			t.Error("budget-exhausted turn sent to judge")
			http.Error(w, "unexpected review", http.StatusBadRequest)
			return
		}
		if !strings.Contains(req.Messages[len(req.Messages)-1].Content, "Summarize progress") {
			work.Add(1)
			goalUsageStream(w)
			return
		}
		summaries.Add(1)
		if len(req.Tools) > 0 {
			t.Error("summary received tools")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"id":"summary","choices":[{"index":0,"delta":{"role":"assistant","content":"partial summary"}}]}

data: {"error":{"code":503,"message":"503 temporary outage"}}

`)
	})
	r := newRunRegistry()
	call := New(Deps{DB: db, Runs: r})
	goalCmd(t, call, "--tokens 10 check budget")
	waitGoalIdle(t, r)
	var markers int64
	if err := db.Model(&model.SessionEntryModel{}).Where("session_id = ? AND type = 'message' AND json_extract(data,'$.goal_turn.kind') = 'wrapup'", "ses_test").Count(&markers).Error; err != nil {
		t.Fatal(err)
	}
	g, err := goal.Latest(db, "ses_test")
	if err != nil || g == nil {
		t.Fatalf("goal=%+v err=%v", g, err)
	}
	t.Logf("work=%d summary calls=%d synthetic wrapups=%d status=%s failures=%d reason=%q", work.Load(), summaries.Load(), markers, g.Status, g.Failures, g.Reason)
	if markers != 1 || summaries.Load() != 1 || work.Load() != 1 || g.Status != "paused" || g.Failures != 0 || !strings.Contains(g.Reason, "temporary outage") || g.NextKind() != "" {
		t.Fatal("failed summary must be terminal")
	}
}
