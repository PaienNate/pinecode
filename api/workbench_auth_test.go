package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"

	"auth/api/h"
	"auth/utils"
)

func TestWorkbenchAuthBoundary(t *testing.T) {
	for _, noAuth := range []bool{false, true} {
		router := gin.New()
		api := humagin.New(router, huma.DefaultConfig("test", "1"))
		h.ProtectWorkbench(api, noAuth)
		for _, path := range []string{"/api/session", "/api/event", "/api/canvas/frame/example/index.html", "/api/v1/user/signin"} {
			huma.Register(api, huma.Operation{OperationID: path, Method: http.MethodGet, Path: path}, func(_ context.Context, _ *struct{}) (*struct{}, error) { return &struct{}{}, nil })
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			want := http.StatusUnauthorized
			if noAuth || path == "/api/v1/user/signin" {
				want = http.StatusNoContent
			}
			if w.Code != want {
				t.Errorf("noAuth=%v %s: got %d want %d", noAuth, path, w.Code, want)
			}
		}
	}
}

func TestNoAuthListenAddress(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{":4007", "127.0.0.1:4007"},
		{"127.0.0.1:0", "127.0.0.1:0"},
		{"[::1]:0", "[::1]:0"},
		{"0.0.0.0:4007", "0.0.0.0:4007"},
		{"[::]:4007", "[::]:4007"},
		{"example.test:4007", "example.test:4007"},
		{":9999", ":9999"},
	} {
		if got := noAuthListenAddress(tc.input); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestDefaultSignupClosed(t *testing.T) {
	if utils.Current().RegisterOpen {
		t.Fatal("default signup must be closed")
	}
}
