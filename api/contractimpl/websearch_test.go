package contractimpl

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/api/h"
	"auth/internal/workspace/tools"
	"auth/internal/workspace/tools/web"
	"auth/utils"
)

func TestWebSearchSettingsProbeAndSessionTool(t *testing.T) {
	var calls atomic.Int32
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"results":[{"title":"Go context","url":"https://pkg.go.dev/context"}]}`)
	}))
	defer engine.Close()
	path := filepath.Join(t.TempDir(), "websearch.json")
	store := web.NewSearchStore(path)
	router := gin.New()
	cfg := &utils.AppConfig{AdminTokens: []string{"operator-token"}}
	api := h.NewAPI(router, cfg)
	d := Deps{WebSearch: store}
	contract.RegisterWebsearch(api, New(d))
	request := func(method, path, body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	if w := request("GET", "/api/websearch/settings", "", "operator-token"); w.Code != 200 || !strings.Contains(w.Body.String(), `"webfetchValidateIP":false`) {
		t.Fatalf("default settings: %d %s", w.Code, w.Body)
	}
	patch := fmt.Sprintf(`{"enabled":true,"engines":["searxng"],"searxngURL":%q,"keys":{"brave":"configured-secret"},"webfetchValidateIP":true}`, engine.URL)
	if w := request("PATCH", "/api/websearch/settings", patch, "operator-token"); w.Code != 200 || strings.Contains(w.Body.String(), "configured-secret") || !strings.Contains(w.Body.String(), `"brave":true`) {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if w := request("GET", "/api/websearch/settings", "", "operator-token"); w.Code != 200 || strings.Contains(w.Body.String(), "configured-secret") || !strings.Contains(w.Body.String(), `"webfetchValidateIP":true`) {
		t.Fatalf("settings: %d %s", w.Code, w.Body)
	}
	if w := request("POST", "/api/websearch/test", `{"engine":"searxng"}`, "operator-token"); w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"ok"`) || calls.Load() != 1 {
		t.Fatalf("probe: %d %s, calls=%d", w.Code, w.Body, calls.Load())
	}
	var search piagent.AgentTool
	for _, tool := range tools.Loadout(nil, d.searchFace(tools.Face{})) {
		if tool.Name() == "websearch" {
			search = tool
			break
		}
	}
	if search == nil {
		t.Fatal("session search unavailable")
	}
	out, err := search.Execute(context.Background(), piagent.ToolCall{}, []byte(`{"query":"go context"}`), nil)
	if err != nil || out.IsError || len(out.Content) != 1 {
		t.Fatalf("tool result: %+v %v", out, err)
	}
	text, ok := out.Content[0].(piagent.TextContent)
	if !ok || !strings.Contains(text.Text, "https://pkg.go.dev/context") || calls.Load() != 2 {
		t.Fatalf("session search: %+v, calls=%d", out, calls.Load())
	}
	if w := request("PATCH", "/api/websearch/settings", `{"keys":{"brave":""}}`, "operator-token"); w.Code != 200 || strings.Contains(w.Body.String(), `"brave":true`) {
		t.Fatalf("clear: %d %s", w.Code, w.Body)
	}
	saved, err := web.NewSearchStore(path).Read()
	if err != nil || !saved.Enabled || saved.Settings.BraveAPIKey != "" || saved.Settings.SearXNGURL != engine.URL || !saved.Settings.WebFetchValidateIP {
		t.Fatalf("persisted settings did not round trip: %v", err)
	}
	if !d.webFetchValidateIP() {
		t.Fatal("web fetch IP guard toggle did not reach the tool environment")
	}
}
