package shell

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"auth/internal/jobs"
	"auth/internal/tooling"
)

func TestShellAndJobToolsBackgroundFlow(t *testing.T) {
	t.Parallel()

	mgr := jobs.NewManager(jobs.ManagerConfig{})
	defer mgr.Shutdown()

	env := &tooling.Env{
		SessionID: "ses_tool_test",
		CWD:       t.TempDir(),
		Jobs:      mgr,
	}

	cmd := "echo booting; sleep 0.2; echo listening on :8080; sleep 10"
	if runtime.GOOS == "windows" {
		cmd = "echo booting && ping -n 2 127.0.0.1 >nul && echo listening on :8080 && ping -n 10 127.0.0.1 >nul"
	}
	rawArgs, _ := json.Marshal(map[string]any{
		"command":    cmd,
		"background": true,
	})
	out, err := ShellTool().Execute(context.Background(), string(rawArgs), env)
	if err != nil {
		t.Fatalf("ShellTool background start failed: %v", err)
	}
	jobID, _ := env.Details["jobID"].(string)
	if jobID == "" {
		t.Fatalf("expected jobID in details, got %+v (out=%q)", env.Details, out)
	}
	if !strings.Contains(out, jobID) {
		t.Fatalf("expected jobID in background notice, got %q", out)
	}

	// List jobs via job tool.
	listEnv := &tooling.Env{SessionID: "ses_tool_test", CWD: env.CWD, Jobs: mgr}
	listOut, err := JobTool().Execute(context.Background(), `{"action":"list"}`, listEnv)
	if err != nil {
		t.Fatalf("JobTool list failed: %v", err)
	}
	if !strings.Contains(listOut, jobID) {
		t.Fatalf("expected %s in list output, got %q", jobID, listOut)
	}

	// Wait for pattern via job tool.
	readArgs, _ := json.Marshal(map[string]any{
		"action":           "output",
		"job_id":           jobID,
		"wait_ms":          5000,
		"wait_for_pattern": "listening on :8080",
	})
	readEnv := &tooling.Env{SessionID: "ses_tool_test", CWD: env.CWD, Jobs: mgr}
	readOut, err := JobTool().Execute(context.Background(), string(readArgs), readEnv)
	if err != nil {
		t.Fatalf("JobTool output failed: %v", err)
	}
	if !strings.Contains(readOut, "pattern_matched=true") || !strings.Contains(readOut, "listening on :8080") {
		t.Fatalf("unexpected read output: %q", readOut)
	}

	// Stop job via job tool.
	stopArgs, _ := json.Marshal(map[string]any{
		"action": "stop",
		"job_id": jobID,
	})
	stopEnv := &tooling.Env{SessionID: "ses_tool_test", CWD: env.CWD, Jobs: mgr}
	stopOut, err := JobTool().Execute(context.Background(), string(stopArgs), stopEnv)
	if err != nil {
		t.Fatalf("JobTool stop failed: %v", err)
	}
	if !strings.Contains(stopOut, "status=cancelled") {
		t.Fatalf("unexpected stop output: %q", stopOut)
	}
}

func TestShellToolAutoBackgroundOnSteer(t *testing.T) {
	t.Parallel()

	mgr := jobs.NewManager(jobs.ManagerConfig{})
	defer mgr.Shutdown()

	steerCh := make(chan struct{})
	go func() {
		time.Sleep(60 * time.Millisecond)
		close(steerCh)
	}()

	env := &tooling.Env{
		SessionID:   "ses_steer_tool",
		CWD:         t.TempDir(),
		Jobs:        mgr,
		SteerNotify: func() <-chan struct{} { return steerCh },
	}
	cmd := "echo working; sleep 0.4; echo done"
	if runtime.GOOS == "windows" {
		cmd = "echo working && ping -n 2 127.0.0.1 >nul && echo done"
	}
	rawArgs, _ := json.Marshal(map[string]any{
		"command": cmd,
		"wait_ms": 10000,
	})
	out, err := ShellTool().Execute(context.Background(), string(rawArgs), env)
	if err != nil {
		t.Fatalf("ShellTool failed: %v", err)
	}
	if env.Details["background"] != true || env.Details["backgroundReason"] != "steer" {
		t.Fatalf("expected steer background details, got %+v (out=%q)", env.Details, out)
	}
}
