package contractimpl_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"auth/api/contract"
	"auth/model"
)

func TestProviderProbe(t *testing.T) {
	app, _, db := newAppWithDB(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/different/models" {
			if r.Header.Get("Authorization") != "" {
				t.Error("changed endpoint received a saved API key")
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("sensitive upstream details"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"candidate","context_window":90000}]}`))
	}))
	defer upstream.Close()
	payload := map[string]any{"name": "draft", "type": "openai", "baseURL": upstream.URL + "/v1", "apiKey": "test-secret"}
	probe := func(want int) {
		t.Helper()
		code, body := post(t, app, "/api/provider/probe", payload)
		if code != want {
			t.Fatalf("status %d, want %d: %s", code, want, body)
		}
		if bytes.Contains(body, []byte("test-secret")) || bytes.Contains(body, []byte("sensitive upstream details")) {
			t.Fatalf("probe exposed sensitive information: %s", body)
		}
		if want == http.StatusOK {
			var models []contract.ProviderModel
			if err := json.Unmarshal(body, &models); err != nil || len(models) != 1 || models[0].ID != "candidate" || models[0].ContextWindow == nil || *models[0].ContextWindow != 90000 {
				t.Fatalf("wrong candidates: %s (%v)", body, err)
			}
		}
	}
	probe(http.StatusOK)
	payload["apiKey"] = "wrong"
	probe(http.StatusBadRequest)
	var count int64
	if err := db.Model(&model.ProviderModel{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("draft persisted: count=%d err=%v", count, err)
	}
	row := model.ProviderModel{ID: "prv_probe", Name: "stored", Type: "openai", APIKey: "test-secret", BaseURL: upstream.URL + "/v1", Models: `[{"id":"old"}]`, SelectedModels: `[{"id":"kept"}]`}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	delete(payload, "apiKey")
	payload["providerID"] = "prv_missing"
	probe(http.StatusNotFound)
	payload["providerID"] = row.ID
	probe(http.StatusOK)
	payload["baseURL"] = upstream.URL + "/different"
	probe(http.StatusBadRequest)
	var after model.ProviderModel
	if err := db.First(&after, "id = ?", row.ID).Error; err != nil {
		t.Fatal(err)
	}
	if after != row {
		t.Fatal("probe changed the stored provider")
	}
}
