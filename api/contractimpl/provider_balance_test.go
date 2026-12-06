package contractimpl_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"auth/model"
)

func TestProviderBalanceRoutes(t *testing.T) {
	app, _, db := newAppWithDB(t)
	row := model.ProviderModel{ID: "glm", Name: "GLM", Type: "openai", Enabled: true, BalanceToken: "secret-console", BalanceConfig: `{"adapter":"glm-coding"}`}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	status, body := get(t, app, "/api/provider/balances")
	if status != http.StatusOK || !strings.Contains(string(body), "unqueried") || strings.Contains(string(body), "secret-console") {
		t.Fatalf("%d %s", status, body)
	}
	status, body = get(t, app, "/api/provider")
	if status != http.StatusOK || !strings.Contains(string(body), "hasBalanceToken") || strings.Contains(string(body), "secret-console") {
		t.Fatalf("%d %s", status, body)
	}
	status, body = post(t, app, "/api/provider/missing/balance/refresh", map[string]any{})
	if status != 404 {
		t.Fatalf("%d %s", status, body)
	}
}
func TestProviderBalanceCreateSecret(t *testing.T) {
	app, _ := newApp(t)
	status, body := post(t, app, "/api/provider", map[string]any{"name": "relay", "type": "openai", "baseURL": "http://127.0.0.1:1/v1", "balance": map[string]any{"adapter": "glm-coding"}, "balanceToken": "keep-secret"})
	if status != 200 || strings.Contains(string(body), "keep-secret") {
		t.Fatalf("%d %s", status, body)
	}
	var out struct {
		Data struct {
			ID              string `json:"id"`
			HasBalanceToken bool   `json:"hasBalanceToken"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil || !out.Data.HasBalanceToken {
		t.Fatalf("not stored: %s %v", body, err)
	}
}
