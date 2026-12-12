package contractimpl_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"

	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/internal/workspace/snapshot"
)

func TestConfigShellTestBasicAndPTY(t *testing.T) {
	dir := t.TempDir()
	database := newDB(t)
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
	api := humagin.New(app, huma.DefaultConfig("shell test", "0.0.1"))
	contract.RegisterAll(api, contractimpl.New(deps))

	code, body := post(t, app, "/api/config/shell/test", map[string]any{
		"mode": "all",
	})
	if code != http.StatusOK {
		t.Fatalf("POST /api/config/shell/test status=%d body=%s", code, body)
	}
	var resp contract.ConfigShellTestResult
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal response: %v body=%s", err, body)
	}
	if resp.ShellPath == "" || resp.HostOS == "" {
		t.Fatalf("expected shellPath and hostOS, got %+v", resp)
	}
	if resp.Basic == nil || !resp.Basic.OK || !resp.Basic.UTF8OK || resp.Basic.ExitCode != 0 {
		t.Fatalf("expected basic shell check to pass, got %+v", resp.Basic)
	}
	if resp.PTY == nil || !resp.PTY.OK || !resp.PTY.UTF8OK || resp.PTY.ExitCode != 0 {
		t.Fatalf("expected PTY shell check to pass, got %+v", resp.PTY)
	}
	if resp.PTY.IsTTY == nil || !*resp.PTY.IsTTY {
		t.Fatalf("expected PTY IsTTY=true, got %+v", resp.PTY)
	}
	if resp.PTY.InteractiveOK == nil || !*resp.PTY.InteractiveOK {
		t.Fatalf("expected PTY InteractiveOK=true, got %+v", resp.PTY)
	}
}
