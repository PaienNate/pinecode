package contractimpl_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"

	"github.com/PaienNate/pineagent/redact"

	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/internal/workspace/snapshot"
	"auth/utils"
)

func TestConfigEgressGetUpdateMasksAndPreservesSecrets(t *testing.T) {
	// Run in an isolated temp working directory so utils.WriteConfig touches
	// only the temporary ./data/config.yaml.
	tmpDir := t.TempDir()
	t.Chdir(tmpDir)
	if err := os.MkdirAll(filepath.Join(tmpDir, "data"), 0o750); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	prevCfg := utils.Current()
	t.Cleanup(func() {
		_ = utils.WriteConfig(prevCfg)
	})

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
		Directory: tmpDir,
		Version:   "9.9.9-test",
		StartedAt: time.UnixMilli(1_700_000_000_000),
		DB:        database,
		Snapshots: snapStore,
	})
	t.Cleanup(func() { deps.Jobs.Shutdown() })

	app := gin.New()
	api := humagin.New(app, huma.DefaultConfig("egress api test", "0.0.1"))
	contract.RegisterAll(api, contractimpl.New(deps))

	// 1. Default config is disabled.
	code, body := get(t, app, "/api/config/egress")
	if code != http.StatusOK {
		t.Fatalf("GET /api/config/egress status=%d body=%s", code, body)
	}
	var initial contract.ConfigEgressState
	if err := json.Unmarshal(body, &initial); err != nil {
		t.Fatalf("unmarshal initial: %v", err)
	}
	if initial.Enabled {
		t.Fatalf("expected egress disabled by default")
	}

	// 2. Enable egress with a brokered credential; response must never expose plaintext secret.
	secretVal := "ghp_broker_secret_value_1234567890"
	code, body = patchJSON(t, app, "/api/config/egress", map[string]any{
		"enabled":       true,
		"defaultPolicy": "ask",
		"domainRules": []map[string]any{
			{"pattern": "*.github.com", "effect": "allow"},
		},
		"credentials": []map[string]any{
			{
				"name":         "GitHub",
				"envName":      "GITHUB_TOKEN",
				"secret":       secretVal,
				"allowedHosts": []string{"api.github.com"},
			},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("PATCH /api/config/egress status=%d body=%s", code, body)
	}
	if strings.Contains(string(body), secretVal) {
		t.Fatalf("response leaked raw credential secret: %s", body)
	}
	var updated contract.ConfigEgressState
	if err := json.Unmarshal(body, &updated); err != nil {
		t.Fatalf("unmarshal updated: %v", err)
	}
	if !updated.Enabled || updated.DefaultPolicy != "ask" || len(updated.Credentials) != 1 || !updated.Credentials[0].HasSecret {
		t.Fatalf("unexpected updated state: %+v", updated)
	}

	// Broker secret must automatically be registered in the global secret redactor.
	if red := redact.Default().RedactString("leaked=" + secretVal); strings.Contains(red, secretVal) {
		t.Fatalf("expected egress secret to be registered in redactor, got %q", red)
	}

	// 3. Updating AllowedHosts with empty secret must preserve the existing secret.
	code, body = patchJSON(t, app, "/api/config/egress", map[string]any{
		"credentials": []map[string]any{
			{
				"name":         "GitHub",
				"envName":      "GITHUB_TOKEN",
				"secret":       "",
				"allowedHosts": []string{"api.github.com", "uploads.github.com"},
			},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("second PATCH status=%d body=%s", code, body)
	}
	var preserved contract.ConfigEgressState
	if err := json.Unmarshal(body, &preserved); err != nil {
		t.Fatalf("unmarshal preserved: %v", err)
	}
	if len(preserved.Credentials) != 1 || !preserved.Credentials[0].HasSecret || len(preserved.Credentials[0].AllowedHosts) != 2 {
		t.Fatalf("expected existing secret preserved across host update, got %+v", preserved.Credentials)
	}
}

func patchJSON(t *testing.T, handler http.Handler, path string, body any) (int, []byte) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPatch, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}
