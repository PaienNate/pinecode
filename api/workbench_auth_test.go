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
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4007"+path, nil)
			req.RemoteAddr = "127.0.0.1:54321"
			router.ServeHTTP(w, req)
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

func TestNoAuthBlocksRemoteRebindingAndCrossOrigin(t *testing.T) {
	router := gin.New()
	api := humagin.New(router, huma.DefaultConfig("test", "1"))
	h.ProtectWorkbench(api, true)
	huma.Register(api, huma.Operation{OperationID: "session.list", Method: http.MethodGet, Path: "/api/session"}, func(_ context.Context, _ *struct{}) (*struct{}, error) {
		return &struct{}{}, nil
	})

	cases := []struct {
		name       string
		remoteAddr string
		host       string
		origin     string
		secFetch   string
		want       int
	}{
		{"loopback ok", "127.0.0.1:50000", "127.0.0.1:4007", "", "", http.StatusNoContent},
		{"localhost same-origin ok", "127.0.0.1:50000", "localhost:4007", "http://localhost:4007", "same-origin", http.StatusNoContent},
		{"non-loopback peer blocked", "192.168.1.50:50000", "127.0.0.1:4007", "", "", http.StatusForbidden},
		{"dns rebinding host blocked", "127.0.0.1:50000", "rebind.evil.test:4007", "", "", http.StatusForbidden},
		{"cross-origin header blocked", "127.0.0.1:50000", "127.0.0.1:4007", "http://evil.test", "", http.StatusForbidden},
		{"cross-site sec-fetch blocked", "127.0.0.1:50000", "127.0.0.1:4007", "", "cross-site", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/api/session", nil)
			req.RemoteAddr = tc.remoteAddr
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.secFetch != "" {
				req.Header.Set("Sec-Fetch-Site", tc.secFetch)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("got %d want %d (%s)", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

func TestNoAuthListenAddress(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{":4007", "127.0.0.1:4007"},
		{"127.0.0.1:0", "127.0.0.1:0"},
		{"[::1]:0", "[::1]:0"},
		{"0.0.0.0:4007", "127.0.0.1:4007"},
		{"[::]:4007", "[::1]:4007"},
		{"example.test:4007", "127.0.0.1:4007"},
		{":9999", "127.0.0.1:9999"},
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
