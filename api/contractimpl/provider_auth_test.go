package contractimpl_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"auth/api/contract"
)

func TestProviderRoundTripAllTypesAndAuthStatus(t *testing.T) {
	t.Setenv("PINECODE_HOME", t.TempDir())
	app, _, _ := newAppWithDB(t)

	// 1. ACP provider: command + args + env + permissions + process + modes, no apiKey/baseURL
	code, body := post(t, app, "/api/provider", map[string]any{
		"name":        "claude-acp",
		"displayName": "Claude ACP",
		"type":        "acp",
		"proxy":       "none",
		"acp": map[string]any{
			"command":       "claude-agent-acp",
			"args":          []string{"--stdio"},
			"env":           map[string]string{"FOO": "bar"},
			"permissions":   "allow",
			"process":       "per_session",
			"idleTimeoutMS": 120000,
			"modes": map[string]any{
				"agent": "code",
				"plan":  "plan",
				"ask":   "ask",
			},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("create acp: status %d: %s", code, body)
	}
	var acpResp contract.ProviderCreateResponseBody
	if err := json.Unmarshal(body, &acpResp); err != nil {
		t.Fatalf("unmarshal acp: %v", err)
	}
	if acpResp.Data.ACP == nil || acpResp.Data.ACP.Command != "claude-agent-acp" || acpResp.Data.ACP.Permissions != "allow" || acpResp.Data.ACP.Process != "per_session" {
		t.Fatalf("unexpected acp config: %+v", acpResp.Data.ACP)
	}
	if acpResp.Data.Proxy == nil || *acpResp.Data.Proxy != "none" {
		t.Fatalf("unexpected proxy: %v", acpResp.Data.Proxy)
	}

	// ACP without command must be rejected.
	code, _ = post(t, app, "/api/provider", map[string]any{
		"name": "bad-acp",
		"type": "acp",
		"acp":  map[string]any{"command": ""},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty acp.command, got %d", code)
	}

	// 2. Kimi subscription provider with mode, region, kimiIdentity
	identity := "0123456789abcdef0123456789abcdef"
	code, body = post(t, app, "/api/provider", map[string]any{
		"name":         "kimi",
		"type":         "kimi",
		"mode":         "subscription",
		"region":       "china",
		"kimiIdentity": identity,
	})
	if code != http.StatusOK {
		t.Fatalf("create kimi: status %d: %s", code, body)
	}
	var kimiResp contract.ProviderCreateResponseBody
	if err := json.Unmarshal(body, &kimiResp); err != nil {
		t.Fatalf("unmarshal kimi: %v", err)
	}
	if kimiResp.Data.Mode == nil || *kimiResp.Data.Mode != "subscription" ||
		kimiResp.Data.Region == nil || *kimiResp.Data.Region != "china" ||
		kimiResp.Data.KimiIdentity == nil || *kimiResp.Data.KimiIdentity != identity {
		t.Fatalf("unexpected kimi fields: %+v", kimiResp.Data)
	}

	// 3. OpenAI with userAgent, apiKeyCommand, proxy, timeoutMS
	code, body = post(t, app, "/api/provider", map[string]any{
		"name":          "openai-adv",
		"type":          "openai",
		"baseURL":       "http://127.0.0.1:1/v1",
		"apiKeyCommand": "echo sk-helper",
		"userAgent":     "coddy",
		"proxy":         "http://127.0.0.1:8080",
		"timeoutMS":     45000,
	})
	if code != http.StatusOK {
		t.Fatalf("create openai-adv: status %d: %s", code, body)
	}
	var oaiResp contract.ProviderCreateResponseBody
	if err := json.Unmarshal(body, &oaiResp); err != nil {
		t.Fatalf("unmarshal openai-adv: %v", err)
	}
	if oaiResp.Data.UserAgent == nil || *oaiResp.Data.UserAgent != "coddy" ||
		oaiResp.Data.APIKeyCommand == nil || *oaiResp.Data.APIKeyCommand != "echo sk-helper" ||
		oaiResp.Data.TimeoutMS == nil || *oaiResp.Data.TimeoutMS != 45000 {
		t.Fatalf("unexpected openai-adv fields: %+v", oaiResp.Data)
	}

	// 4. Auth status endpoints for all 5 OAuth provider types
	for _, tc := range []struct {
		typ   string
		query string
	}{
		{"codex", ""},
		{"neuraldeep", "?apiBase=https://api.neuraldeep.tech/v1"},
		{"opencode", ""},
		{"devin", ""},
		{"kimi", "?mode=subscription&region=global&kimiIdentity=" + identity},
	} {
		code, body = get(t, app, "/api/provider/auth/"+tc.typ+"/testrow"+tc.query)
		if code != http.StatusOK {
			t.Fatalf("auth status %s: status %d: %s", tc.typ, code, body)
		}
		var st contract.ProviderAuthStatus
		if err := json.Unmarshal(body, &st); err != nil {
			t.Fatalf("unmarshal auth status %s: %v", tc.typ, err)
		}
		if tc.typ == "neuraldeep" && st.EndpointHub == "" {
			t.Fatalf("neuraldeep status missing endpointHub: %+v", st)
		}
	}
}
