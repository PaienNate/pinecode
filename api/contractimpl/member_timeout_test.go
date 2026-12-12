package contractimpl

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"

	"strings"
	"testing"
	"time"

	"auth/internal/host/agentconfig"
	"auth/internal/workspace/tools/subagent"
	"auth/model"
)

func TestMemberDeadlineStaysLocal(t *testing.T) {
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	ctx, release := memberContext(parent, time.Millisecond)
	defer release()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("member deadline ignored")
	}
	if parent.Err() != nil || !strings.Contains(context.Cause(ctx).Error(), "超时") {
		t.Fatalf("parent=%v child=%v", parent.Err(), context.Cause(ctx))
	}
	next, finish := memberContext(parent, 0)
	defer finish()
	if _, ok := next.Deadline(); ok {
		t.Fatal("unexpected deadline")
	}
	stop()
	if !errors.Is(context.Cause(next), context.Canceled) {
		t.Fatal(context.Cause(next))
	}
}

func TestMemberDeadlineCancelsProviderButNotLead(t *testing.T) {
	db := newCompactionDB(t)
	if err := db.AutoMigrate(&model.ProjectModel{}, &model.ProviderModel{}); err != nil {
		t.Fatal(err)
	}
	cancelled := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
			close(cancelled)
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	if err := db.Create(&model.ProviderModel{ID: "mock", Name: "mock", Type: "openai", BaseURL: srv.URL + "/v1", APIKey: "fixture", DefaultModel: "fixture", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	var parent model.SessionModel
	if err := db.First(&parent, "id = ?", "ses_test").Error; err != nil {
		t.Fatal(err)
	}
	lead, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	team := agentconfig.Team{Staff: agentconfig.Staff{Members: []agentconfig.Member{{Model: "mock/fixture", TimeoutSeconds: 1}}}}
	result, err := (Deps{}).subagentTool(db, &parent, team)(lead, subagent.Request{Description: "deadline", Prompt: "wait"})
	if err != nil || lead.Err() != nil || result.Status != "failed" || result.TranscriptID == "" || !strings.Contains(result.Blocked, "1s") {
		t.Fatalf("report=%+v, lead=%v, err=%v", result, lead.Err(), err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("provider request survived the member deadline")
	}
}
