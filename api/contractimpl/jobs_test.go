package contractimpl_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"

	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/internal/workspace/jobs"
	"auth/internal/workspace/snapshot"
	"auth/model"
	"auth/service/session"
)

func TestExperimentalJobListCancelAndShellMirror(t *testing.T) {
	dir := t.TempDir()
	database := newDB(t)
	if err := database.AutoMigrate(&model.SessionInboxModel{}, &model.TurnSnapshot{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	snapStore, err := snapshot.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("snapshot store: %v", err)
	}
	t.Cleanup(snapStore.Close)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	deps := contractimpl.PrepareDeps(contractimpl.Deps{
		Lifetime:  ctx,
		Directory: dir,
		Version:   "9.9.9-test",
		StartedAt: time.UnixMilli(1_700_000_000_000),
		DB:        database,
		Snapshots: snapStore,
	})
	t.Cleanup(func() { deps.Jobs.Shutdown() })

	app := gin.New()
	api := humagin.New(app, huma.DefaultConfig("jobs test", "0.0.1"))
	contract.RegisterAll(api, contractimpl.New(deps))

	parent, err := session.Create(database, session.CreateInput{Directory: dir, Title: "Parent"})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	child, err := session.Create(database, session.CreateInput{ParentID: parent.ID, Directory: dir, Title: "Child"})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}

	events, unsub := contract.SubscribeEvents()
	defer unsub()

	cmd := "echo hello-bg; sleep 10"
	if runtime.GOOS == "windows" {
		cmd = "echo hello-bg && ping -n 10 127.0.0.1 >nul"
	}
	res, err := deps.Jobs.RunOrBackground(ctx, jobs.RunOptions{
		SessionID:  child.ID,
		Command:    cmd,
		CWD:        dir,
		Background: true,
	})
	if err != nil {
		t.Fatalf("RunOrBackground: %v", err)
	}
	if !res.Backgrounded {
		t.Fatal("expected backgrounded job")
	}

	// Verify experimental.job.updated SSE was published.
	seenJobUpdated := false
	deadline := time.After(2 * time.Second)
	for !seenJobUpdated {
		select {
		case ev := <-events:
			raw, _ := json.Marshal(ev)
			if strings.Contains(string(raw), `"experimental.job.updated"`) && strings.Contains(string(raw), res.Job.ID) {
				seenJobUpdated = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for experimental.job.updated SSE event")
		}
	}

	// Parent query with descendants=true sees child's running job.
	code, body := get(t, app, "/api/experimental/job?sessionID="+parent.ID+"&descendants=true&status=running")
	if code != http.StatusOK {
		t.Fatalf("GET /api/experimental/job status=%d body=%s", code, body)
	}
	var listResp struct {
		Data []contract.JobShell `json:"data"`
	}
	if err := json.Unmarshal(body, &listResp); err != nil {
		t.Fatalf("unmarshal job list: %v", err)
	}
	if len(listResp.Data) != 1 || listResp.Data[0].ID != res.Job.ID || listResp.Data[0].ShellID != res.Job.ID {
		t.Fatalf("unexpected job list: %+v", listResp.Data)
	}

	// Mirrored in /api/shell and /api/shell/{id}/output so the UI dock works automatically.
	code, body = get(t, app, "/api/shell")
	if code != http.StatusOK || !strings.Contains(string(body), res.Job.ID) {
		t.Fatalf("GET /api/shell missing background job: status=%d body=%s", code, body)
	}
	if _, err := deps.Jobs.ReadOutput(ctx, child.ID, res.Job.ID, 0, 4096, 3*time.Second, "hello-bg"); err != nil {
		t.Fatalf("wait hello-bg: %v", err)
	}
	code, body = get(t, app, "/api/shell/"+res.Job.ID+"/output")
	if code != http.StatusOK || !strings.Contains(string(body), "hello-bg") {
		t.Fatalf("GET /api/shell/{id}/output status=%d body=%s", code, body)
	}

	// Cancel via HTTP endpoint.
	code, body = post(t, app, "/api/experimental/job/"+res.Job.ID+"/cancel", map[string]any{})
	if code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("POST /api/experimental/job/{id}/cancel status=%d body=%s", code, body)
	}
	snap, ok := deps.Jobs.Get(res.Job.ID)
	if !ok || snap.Status != jobs.StatusCancelled {
		t.Fatalf("expected cancelled job after cancel endpoint, got ok=%v snap=%+v", ok, snap)
	}
}

func TestBackgroundJobCompletionAdmitsSyntheticInbox(t *testing.T) {
	dir := t.TempDir()
	database := newDB(t)
	if err := database.AutoMigrate(&model.SessionInboxModel{}, &model.TurnSnapshot{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	snapStore, err := snapshot.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("snapshot store: %v", err)
	}
	t.Cleanup(snapStore.Close)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	deps := contractimpl.PrepareDeps(contractimpl.Deps{
		Lifetime:  ctx,
		Directory: dir,
		Version:   "9.9.9-test",
		StartedAt: time.UnixMilli(1_700_000_000_000),
		DB:        database,
		Snapshots: snapStore,
	})
	t.Cleanup(func() { deps.Jobs.Shutdown() })

	app := gin.New()
	api := humagin.New(app, huma.DefaultConfig("jobs inbox test", "0.0.1"))
	contract.RegisterAll(api, contractimpl.New(deps))

	row, err := session.Create(database, session.CreateInput{Directory: dir, Title: "Notify"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// Keep the session paused/no provider so the admitted synthetic row stays observable
	// (even if wakePrompts attempts execution without a provider, the inbox row is created first).
	res, err := deps.Jobs.RunOrBackground(ctx, jobs.RunOptions{
		SessionID:  row.ID,
		Command:    "echo build-complete-ok",
		CWD:        dir,
		Background: true,
	})
	if err != nil {
		t.Fatalf("RunOrBackground: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	var rows []model.SessionInboxModel
	for time.Now().Before(deadline) {
		_ = database.Where("session_id = ? AND type = ?", row.ID, "synthetic").Find(&rows).Error
		if len(rows) > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(rows) == 0 {
		t.Fatalf("expected synthetic inbox item for completed job %s", res.Job.ID)
	}
	if !strings.Contains(rows[0].Payload, res.Job.ID) || !strings.Contains(rows[0].Payload, "build-complete-ok") {
		t.Fatalf("unexpected synthetic payload: %s", rows[0].Payload)
	}

	// Also verify DELETE /api/session/{id} cancels running background jobs.
	longCmd := "sleep 15"
	if runtime.GOOS == "windows" {
		longCmd = "ping -n 15 127.0.0.1 >nul"
	}
	row2, err := session.Create(database, session.CreateInput{Directory: dir, Title: "ToDelete"})
	if err != nil {
		t.Fatalf("create session 2: %v", err)
	}
	res2, err := deps.Jobs.RunOrBackground(ctx, jobs.RunOptions{
		SessionID:  row2.ID,
		Command:    longCmd,
		CWD:        dir,
		Background: true,
	})
	if err != nil {
		t.Fatalf("start job 2: %v", err)
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/session/"+row2.ID, nil))
	if rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/session status=%d body=%s", rec.Code, rec.Body.String())
	}
	waitStop := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitStop) {
		snap, ok := deps.Jobs.Get(res2.Job.ID)
		if !ok || snap.Status == jobs.StatusCancelled {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	snap, _ := deps.Jobs.Get(res2.Job.ID)
	t.Fatalf("expected job %s to be cancelled after session removal, got %+v", res2.Job.ID, snap)
}

func TestBackgroundJobReadCancelsPendingSyntheticNotice(t *testing.T) {
	dir := t.TempDir()
	database := newDB(t)
	if err := database.AutoMigrate(&model.SessionInboxModel{}, &model.TurnSnapshot{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	snapStore, err := snapshot.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("snapshot store: %v", err)
	}
	t.Cleanup(snapStore.Close)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	deps := contractimpl.PrepareDeps(contractimpl.Deps{
		Lifetime:  ctx,
		Directory: dir,
		Version:   "9.9.9-test",
		StartedAt: time.UnixMilli(1_700_000_000_000),
		DB:        database,
		Snapshots: snapStore,
	})
	t.Cleanup(func() { deps.Jobs.Shutdown() })

	app := gin.New()
	api := humagin.New(app, huma.DefaultConfig("jobs cancel notice test", "0.0.1"))
	contract.RegisterAll(api, contractimpl.New(deps))

	row, err := session.Create(database, session.CreateInput{Directory: dir, Title: "ActiveTurn"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	// No provider is configured in this test DB, so wakePrompts exits before
	// claiming inbox rows—keeping the synthetic notice pending just as during an
	// active in-flight turn.

	res, err := deps.Jobs.RunOrBackground(ctx, jobs.RunOptions{
		SessionID:  row.ID,
		Command:    "echo GOT:pinecode-ok",
		CWD:        dir,
		Background: true,
	})
	if err != nil {
		t.Fatalf("RunOrBackground: %v", err)
	}

	// Wait until the synthetic notice is admitted as pending.
	deadline := time.Now().Add(4 * time.Second)
	var rows []model.SessionInboxModel
	for time.Now().Before(deadline) {
		_ = database.Where("session_id = ? AND type = ?", row.ID, "synthetic").Find(&rows).Error
		if len(rows) > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(rows) != 1 || rows[0].Status != model.SessionInboxPending {
		t.Fatalf("expected 1 pending synthetic notice before read, got %+v", rows)
	}

	// Reading the finished job output to EOF during the active turn must cancel
	// the pending synthetic notice so no extra wakeup turn or sound fires.
	out, err := deps.Jobs.ReadOutput(ctx, row.ID, res.Job.ID, 0, 4096, time.Second, "")
	if err != nil {
		t.Fatalf("ReadOutput: %v", err)
	}
	if !strings.Contains(out.Output, "GOT:pinecode-ok") || !out.Job.Consumed {
		t.Fatalf("unexpected ReadOutput result: %+v", out)
	}

	var refreshed model.SessionInboxModel
	if err := database.Where("id = ?", rows[0].ID).First(&refreshed).Error; err != nil {
		t.Fatalf("reload inbox row: %v", err)
	}
	if refreshed.Status != model.SessionInboxCancelled {
		t.Fatalf("synthetic notice status = %q, want %q after job output consumed", refreshed.Status, model.SessionInboxCancelled)
	}
}
