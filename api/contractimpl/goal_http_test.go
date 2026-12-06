package contractimpl_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"auth/api/contract"
	"auth/model"
)

func TestGoalHTTP(t *testing.T) {
	app, dir, db := newAppWithDB(t)
	if err := db.Create(&model.SessionModel{ID: "ses_goal", Directory: dir}).Error; err != nil {
		t.Fatal(err)
	}
	path := "/api/session/ses_goal"
	events, closeEvents := contract.SubscribeEvents()
	defer closeEvents()
	request := func(method, suffix, body string, want int) map[string]json.RawMessage {
		t.Helper()
		r := httptest.NewRequest(method, path+suffix, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, suffix, w.Code, w.Body.String())
		}
		var out map[string]json.RawMessage
		if w.Body.Len() > 0 {
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	status := func(want string) {
		t.Helper()
		data := request("GET", "/goal", "", 200)["data"]
		if want == "" {
			if string(data) != "null" {
				t.Fatalf("absent: %s", data)
			}
			return
		}
		var v struct {
			Status, Objective, Boot string
			MaxRounds               int
		}
		if err := json.Unmarshal(data, &v); err != nil || v.Status != want || v.Objective != "验收" || v.Boot == "" || v.MaxRounds != 8 {
			t.Fatalf("goal: %s %v", data, err)
		}
	}
	changed := func() {
		t.Helper()
		timeout := time.After(time.Second)
		for {
			select {
			case e := <-events:
				if e["type"] == "session.goal.changed" {
					data := e["data"].(map[string]any)
					if _, ok := data["goal"]; !ok || data["sessionID"] != "ses_goal" {
						t.Fatal(e)
					}
					return
				}
			case <-timeout:
				t.Fatal("missing changed event")
			}
		}
	}
	status("")
	request("POST", "/prompt", `{"text":"/goal 验收"}`, 200)
	changed()
	status("active")
	request("PATCH", "/goal", `{"action":"pause"}`, 200)
	changed()
	status("paused")
	request("POST", "/command", `{"name":"goal","text":"resume"}`, 204)
	changed()
	status("active")
	request("DELETE", "/goal", "", 200)
	changed()
	status("")
}
