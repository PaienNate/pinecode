package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"auth/api/h"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
)

// A local test instance has no login, so nobody can obtain the administrator token the search
// settings page asks for; its settings must follow the workbench gate instead of always answering
// 401. A server that does require a login keeps the administrator boundary.
func TestWebSearchSettingsFollowTheWorkbenchGate(t *testing.T) {
	const token = "operator-token"
	for _, tc := range []struct {
		name   string
		noAuth bool
		token  string
		want   int
	}{
		{name: "login required, no token", token: "", want: http.StatusUnauthorized},
		{name: "login required, administrator token", token: token, want: http.StatusNoContent},
		{name: "local test mode", noAuth: true, token: "", want: http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			api := humagin.New(router, huma.DefaultConfig("test", "1"))
			h.ProtectWebSearch(api, []string{token}, tc.noAuth)
			huma.Register(api, huma.Operation{OperationID: "websearch.settings.get", Method: http.MethodGet, Path: "/api/websearch/settings"}, func(_ context.Context, _ *struct{}) (*struct{}, error) { return &struct{}{}, nil })

			request := httptest.NewRequest(http.MethodGet, "/api/websearch/settings", nil)
			if tc.token != "" {
				request.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, request)
			if w.Code != tc.want {
				t.Fatalf("got %d want %d: %s", w.Code, tc.want, w.Body)
			}
		})
	}
}
