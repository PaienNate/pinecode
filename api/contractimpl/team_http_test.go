package contractimpl_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auth/api/contract"
	"auth/internal/host/agentconfig"
	"auth/model"
	"auth/utils"
)

// 没配梯队的部署，team.list 必须给一个空列表而不是报错：设置页开箱就要能打开。
func TestTeamListIsEmptyWithoutTeams(t *testing.T) {
	app, _ := newApp(t)

	status, body := get(t, app, "/api/team")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body: %s", status, body)
	}

	var payload struct {
		Data []any `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if payload.Data == nil {
		t.Fatal("data is null; the settings page cannot tell null from empty")
	}
	if len(payload.Data) != 0 {
		t.Fatalf("data = %v", payload.Data)
	}
}

// 换班子是一次人做的交接：没有梯队时把手交回单一模型，会话必须还能用。
func TestSessionTeamCanBeCleared(t *testing.T) {
	app, dir, db := newAppWithDB(t)
	if err := db.Create(&model.SessionModel{ID: "ses_team", Directory: dir}).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}

	status, body := post(t, app, "/api/session/ses_team/team", map[string]any{"team": ""})
	// An empty response body is huma's 204, the same shape every other
	// no-content operation in this contract answers with.
	if status != http.StatusNoContent {
		t.Fatalf("status = %d, body: %s", status, body)
	}

	var row model.SessionModel
	if err := db.Where("id = ?", "ses_team").First(&row).Error; err != nil {
		t.Fatalf("read session: %v", err)
	}
	if row.Team != "" {
		t.Fatalf("team = %q", row.Team)
	}
}

// 交接到一个不存在的梯队必须报错，而不是把会话停在一个永远解析不出来的名字上。
func TestSessionTeamRefusesAnUnknownTeam(t *testing.T) {
	app, dir, db := newAppWithDB(t)
	if err := db.Create(&model.SessionModel{ID: "ses_team2", Directory: dir}).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}

	status, body := post(t, app, "/api/session/ses_team2/team", map[string]any{"team": "ghost"})
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, body: %s", status, body)
	}

	var row model.SessionModel
	if err := db.Where("id = ?", "ses_team2").First(&row).Error; err != nil {
		t.Fatalf("read session: %v", err)
	}
	if row.Team != "" {
		t.Fatalf("a refused hand-over still stored team %q", row.Team)
	}
}

func TestSessionTeamRefusesAnUnknownSession(t *testing.T) {
	app, _ := newApp(t)

	status, body := post(t, app, "/api/session/ses_missing/team", map[string]any{"team": ""})
	if status == http.StatusOK {
		t.Fatalf("an unknown session was accepted: %s", body)
	}
}

// 保存体只带配置的那一半。派生字段（窗口、单价、净值）由服务端算，所以一个
// 不带它们的请求必须走到校验，而不是被 schema 挡成 422 —— 那会让设置页永远
// 存不进去，而表单上根本没有这些输入。
func TestTeamSaveDecodesWithoutDerivedFields(t *testing.T) {
	app, _ := newApp(t)

	status, body := post(t, app, "/api/team", map[string]any{
		"team": map[string]any{
			"name": "smoke",
			"leadership": map[string]any{
				"members": []any{map[string]any{"model": "ghost/model"}},
				"scope":   map[string]any{"skills": []string{}, "mcp": []string{}},
			},
			"staff": map[string]any{
				"members": []any{},
				"scope":   map[string]any{"skills": []string{}, "mcp": []string{}},
			},
		},
	})

	// 422 是 schema 拒绝：那说明派生字段又被要求了。
	if status == http.StatusUnprocessableEntity {
		t.Fatalf("the save body was rejected by the schema: %s", body)
	}
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, body: %s", status, body)
	}
	if !strings.Contains(string(body), "ghost/model") {
		t.Fatalf("the error does not name the model that failed: %s", body)
	}
}

func TestTeamSavePickerRoundTrip(t *testing.T) {
	app, dir, db := newAppWithDB(t)
	t.Chdir(dir)
	_, err := utils.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { utils.Current().Agent.Teams = nil })
	folder := filepath.Join(dir, ".agents", "skills", "crew-local")
	if err := os.MkdirAll(folder, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte("---\nname: crew-local\ndescription: local fixture\n---\nDo work."), 0600); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ProviderModel{ID: "prv_fixture", Name: "legacy", Type: "openai", Models: `[{"id":"custom/worker"}]`}).Error; err != nil {
		t.Fatal(err)
	}
	scope := map[string]any{"skills": []string{"crew-local"}, "mcp": []string{}}
	worker := map[string]any{"model": "prv_fixture/custom/worker"}
	group := map[string]any{"members": []any{worker}, "scope": scope}
	payload := map[string]any{"team": map[string]any{"name": "crew", "leadership": map[string]any{"members": []any{map[string]any{"model": "legacy/custom/worker"}}, "scope": scope}, "staff": group}}
	for _, window := range []int{0, 32768, 0} {
		if window > 0 {
			worker["context_window_override"] = window
			worker["timeout_seconds"] = 12
		} else {
			delete(worker, "context_window_override")
			delete(worker, "timeout_seconds")
		}
		status, body := post(t, app, "/api/team", payload)
		if status != 200 {
			t.Fatalf("save: %d %s", status, body)
		}
		if _, err := utils.ReadConfig(); err != nil {
			t.Fatal(err)
		}
		status, body = get(t, app, "/api/team")
		var list contract.TeamListResponseBody
		if status != 200 || json.Unmarshal(body, &list) != nil || len(list.Data) != 1 || len(list.Data[0].Staff.Members) != 1 {
			t.Fatalf("list: %d %s", status, body)
		}
		if (window > 0) != strings.Contains(string(body), `"timeout_seconds":12`) {
			t.Fatalf("member timeout not round-tripped: %s", body)
		}
		seat := list.Data[0].Staff.Members[0]
		effective := window
		if effective == 0 {
			effective = 256000
		}
		if seat.WindowEstimated != (window == 0) || seat.ContextWindowOverride != window || seat.ContextWindow != int64(effective) || seat.NetTokens <= 0 || seat.NetTokens >= int64(effective) {
			t.Fatalf("window %d: %+v", window, seat)
		}
	}
	worker["context_window_override"] = -1
	if status, _ := post(t, app, "/api/team", payload); status != 422 {
		t.Fatalf("negative override: %d", status)
	}
}

func TestCreateSessionWithTeam(t *testing.T) {
	app, dir, db := newAppWithDB(t)
	t.Chdir(dir)
	cfg, err := utils.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	prior := cfg.Agent.Teams
	t.Cleanup(func() { cfg.Agent.Teams = prior })
	cfg.Agent.Teams = []agentconfig.Team{{Name: "crew", Leadership: agentconfig.Leadership{Lead: agentconfig.Member{Model: "prv_lead/lead"}}}}
	if err := db.Create(&model.ProviderModel{ID: "prv_lead", Name: "fixture", Type: "openai", Models: `[{"id":"lead"}]`}).Error; err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{"id": "ses_team_create", "team": "crew", "model": map[string]string{"providerID": "old", "id": "other"}}
	status, body := post(t, app, "/api/session", payload)
	if status < 200 || status >= 300 {
		t.Fatalf("create: %d %s", status, body)
	}
	status, body = get(t, app, "/api/session/ses_team_create")
	var out contract.SessionCreateResponseBody
	if err := json.Unmarshal(body, &out); err != nil || status != 200 || out.Data.Team == nil || *out.Data.Team != "crew" || out.Data.Model == nil || out.Data.Model.ID != "prv_lead/lead" || out.Data.Model.ProviderID != "prv_lead" {
		t.Fatalf("read: %d %s", status, body)
	}
	// Removing a selected team must not turn its next prompt into an unrestricted ordinary turn.
	cfg.Agent.Teams = nil
	if status, body := post(t, app, "/api/session/ses_team_create/prompt", map[string]string{"text": "do not send"}); status != 404 || !strings.Contains(string(body), "crew") {
		t.Fatalf("deleted team: %d %s", status, body)
	}
	status, body = post(t, app, "/api/session/ses_team_create/model", map[string]any{"model": map[string]string{"providerID": "old", "id": "other"}})
	if status != 204 {
		t.Fatalf("switch: %d %s", status, body)
	}
	var stored model.SessionModel
	if err := db.First(&stored, "id = ?", "ses_team_create").Error; err != nil || stored.Team != "" || !strings.Contains(stored.Model, "other") {
		t.Fatalf("leaving team: %v %+v", err, stored)
	}
	payload["team"] = "missing"
	payload["id"] = "ses_refused"
	if status, body := post(t, app, "/api/session", payload); status != 404 {
		t.Fatalf("missing: %d %s", status, body)
	}
	var count int64
	if err := db.Model(&model.SessionModel{}).Where("id = ?", "ses_refused").Count(&count).Error; err != nil || count != 0 {
		t.Fatal("failed create left a session", err, count)
	}
}
