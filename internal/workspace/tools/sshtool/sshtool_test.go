package sshtool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"auth/internal/workspace/sshbox"
)

func TestIsReadOnlyCommandAndEnforceExecPolicy(t *testing.T) {
	t.Parallel()

	readOnlyCases := []string{
		"ls -la /var/log",
		"df -h && free -m",
		"journalctl -u nginx -n 50 | grep error | tail -n 10",
		"systemctl status nginx",
		"docker ps -a",
		"kubectl get pods -A",
		"git status && git log -n 5",
	}
	for _, cmd := range readOnlyCases {
		if !IsReadOnlyCommand(cmd) {
			t.Errorf("expected read-only for %q", cmd)
		}
	}

	mutatingCases := []string{
		"rm -rf /tmp/foo",
		"echo hello > /etc/hosts",
		"systemctl restart nginx",
		"docker rm -f web",
		"find /tmp -delete",
		"cat $(whoami)",
		"chmod 777 /var/www",
		"apt-get install -y curl",
	}
	for _, cmd := range mutatingCases {
		if IsReadOnlyCommand(cmd) {
			t.Errorf("expected non-read-only for %q", cmd)
		}
	}

	roHost := sshbox.Host{Name: "prod-db", AIPolicy: sshbox.AIPolicyReadOnly}
	if err := EnforceExecPolicy(roHost, "df -h"); err != nil {
		t.Fatalf("readonly host rejected df -h: %v", err)
	}
	if err := EnforceExecPolicy(roHost, "systemctl restart postgres"); err == nil {
		t.Fatalf("readonly host should reject systemctl restart")
	}

	denyHost := sshbox.Host{Name: "vault", AIPolicy: sshbox.AIPolicyDeny}
	if err := EnforceExecPolicy(denyHost, "ls"); err == nil {
		t.Fatalf("deny host should reject all commands")
	}
}

func TestMCPServerLoopbackLifecycleAndToolsList(t *testing.T) {
	t.Parallel()

	mgr := sshbox.NewManager(sshbox.Options{})
	srv := NewMCPServer(mgr)
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ctx)
	}()
	defer func() {
		cancel()
		if serveErr := <-errCh; serveErr != nil && !errors.Is(serveErr, context.Canceled) {
			t.Errorf("Serve exited with error: %v", serveErr)
		}
	}()

	endpoint, headers, ok := srv.Endpoint()
	if !ok || !strings.HasPrefix(endpoint, "http://127.0.0.1:") {
		t.Fatalf("unexpected endpoint: ok=%v url=%q", ok, endpoint)
	}

	// Unauthorized request must get 401
	unauthReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatalf("unauth post: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bearer token, got %d", unauthResp.StatusCode)
	}

	// Authorized tools/list returns all 5 SSH tools
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewBufferString(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("auth post: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var rpcResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(rpcResp.Result.Tools) != 5 {
		t.Fatalf("expected 5 ssh MCP tools, got %d: %+v", len(rpcResp.Result.Tools), rpcResp.Result.Tools)
	}
}
