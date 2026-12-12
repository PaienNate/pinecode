//go:build !windows

package platform

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestScrubExportScriptFiltersSecretsLoadersAndReadonlyVars(t *testing.T) {
	t.Parallel()

	raw := strings.Join([]string{
		`declare -x PATH="/usr/local/bin:/usr/bin"`,
		`declare -x GOPATH="/home/dev/go"`,
		`declare -x OPENAI_API_KEY="sk-secret123"`,
		`declare -x LD_PRELOAD="/tmp/evil.so"`,
		`declare -x PWD="/tmp"`,
		`declare -x SHLVL="2"`,
		`declare -rx BASHOPTS="cmdhist"`,
		`export CUSTOM_FLAG="ok"`,
	}, "\n")

	got := scrubExportScript(raw)
	if !strings.Contains(got, `export PATH="/usr/local/bin:/usr/bin"`) {
		t.Fatalf("expected PATH preserved, got:\n%s", got)
	}
	if !strings.Contains(got, `export GOPATH="/home/dev/go"`) || !strings.Contains(got, `export CUSTOM_FLAG="ok"`) {
		t.Fatalf("expected GOPATH and CUSTOM_FLAG preserved, got:\n%s", got)
	}
	for _, forbidden := range []string{"OPENAI_API_KEY", "LD_PRELOAD", "PWD=", "SHLVL=", "BASHOPTS"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("expected %q to be scrubbed, got:\n%s", forbidden, got)
		}
	}
}

func TestShellSnapshotManagerWarmAndCleanup(t *testing.T) {
	t.Parallel()

	mgr := NewShellSnapshotManager()
	defer mgr.Close()

	mgr.Warm(context.Background(), "ses_snap_test", "/bin/sh", t.TempDir())
	deadline := time.Now().Add(4 * time.Second)
	var snapPath string
	for time.Now().Before(deadline) {
		snapPath = mgr.Path("ses_snap_test")
		if snapPath != "" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if snapPath == "" {
		t.Fatalf("expected shell snapshot to warm within timeout")
	}
	if _, err := os.Stat(snapPath); err != nil {
		t.Fatalf("snapshot file missing: %v", err)
	}
	mgr.Cleanup("ses_snap_test")
	if _, err := os.Stat(snapPath); !os.IsNotExist(err) {
		t.Fatalf("expected snapshot file removed after Cleanup")
	}
}
