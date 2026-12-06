package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"auth/api/h"
	"auth/utils"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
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
	for _, tc := range []struct{ input, want string }{{":4007", "127.0.0.1:4007"}, {"127.0.0.1:0", "127.0.0.1:0"}, {"[::1]:0", "[::1]:0"}, {"0.0.0.0:4007", ""}, {"[::]:4007", ""}, {"example.test:4007", ""}, {":9999", ""}} {
		got, err := noAuthListenAddress(tc.input)
		if (err != nil) != (tc.want == "") || got != tc.want {
			t.Errorf("%q: got %q, %v; want %q", tc.input, got, err, tc.want)
		}
	}
}

func TestDefaultSignupClosed(t *testing.T) {
	if utils.Current().RegisterOpen {
		t.Fatal("default signup must be closed")
	}
}

func TestLocalTestRequestBoundary(t *testing.T) {
	router := gin.New()
	router.Use(localTestRequestsOnly)
	router.Any("/api/session", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	for _, tc := range []struct {
		method, host, origin, site string
		status                     int
	}{
		{"GET", "127.0.0.1:4007", "", "", 204},
		{"GET", "localhost:3000", "", "same-origin", 204},
		{"GET", "example.test:4007", "", "", 403},
		{"POST", "127.0.0.1:4007", "http://elsewhere", "cross-site", 403},
		{"POST", "127.0.0.1:4007", "http://127.0.0.1:4007", "same-origin", 204},
		{"POST", "127.0.0.1:4007", "", "", 204},
	} {
		r := httptest.NewRequest(tc.method, "http://"+tc.host+"/api/session", nil)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Sec-Fetch-Site", tc.site)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%+v: got %d", tc, w.Code)
		}
	}
}
