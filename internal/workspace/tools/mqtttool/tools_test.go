package mqtttool

import (
	"context"
	"strings"
	"testing"

	"auth/internal/workspace/mqttbox"
	"auth/internal/workspace/tooling"
)

func TestListConnectionsEmptyAndMCPServer(t *testing.T) {
	t.Parallel()
	mgr, err := mqttbox.NewManager(mqttbox.WithDataDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	out, err := ListConnectionsTool().Execute(context.Background(), "{}", &tooling.Env{MQTT: mgr})
	if err != nil {
		t.Fatalf("ListConnectionsTool: %v", err)
	}
	if !strings.Contains(out, "No MQTT connections") {
		t.Fatalf("unexpected empty output: %q", out)
	}

	srv := NewMCPServer(mgr)
	if err := srv.Start(); err != nil {
		t.Fatalf("MCPServer.Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	if !srv.Active() {
		t.Fatalf("expected MCPServer active")
	}
	u, hdrs, ok := srv.Endpoint()
	if !ok || !strings.HasPrefix(u, "http://127.0.0.1:") || hdrs["Authorization"] == "" {
		t.Fatalf("unexpected endpoint: url=%q hdrs=%v ok=%v", u, hdrs, ok)
	}
}
