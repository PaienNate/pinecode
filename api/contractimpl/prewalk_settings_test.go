package contractimpl_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"auth/api/contract"
	"auth/model"
)

func TestPrewalkSettingsTargetsIncludeDisplayNames(t *testing.T) {
	app, _, db := newAppWithDB(t)

	row := model.ProviderModel{
		ID:             "prv_1234567890abcdef",
		Name:           "dafeiyu",
		DisplayName:    "大肥鱼V2",
		Type:           "deepseek",
		BaseURL:        "http://127.0.0.1:1/v1",
		Enabled:        true,
		SelectedModels: `[{"id":"deepseek-flash","name":"DeepSeek Flash"}]`,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}

	code, body := get(t, app, "/api/prewalk/settings")
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, body)
	}
	var got contract.PrewalkSettings
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var found *contract.PrewalkTarget
	for i := range got.Targets {
		if got.Targets[i].Model == row.ID+"/deepseek-flash" {
			found = &got.Targets[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("target for %s not found in %+v", row.ID, got.Targets)
	}
	if found.ProviderName != "大肥鱼V2" || found.ModelName != "DeepSeek Flash" {
		t.Fatalf("unexpected display names: %+v", found)
	}
}
