package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestMountPprofAuthGuards(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("auth enabled requires admin token or admin user", func(t *testing.T) {
		r := gin.New()
		mountPprof(r, []string{"secret-admin-token"}, false)

		req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
		}

		req2 := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
		req2.Header.Set("Authorization", "Bearer secret-admin-token")
		rec2 := httptest.NewRecorder()
		r.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), "pprof") {
			t.Fatalf("admin token status = %d, body len = %d", rec2.Code, rec2.Body.Len())
		}
	})

	t.Run("no-auth mode allows loopback and blocks non-loopback", func(t *testing.T) {
		r := gin.New()
		mountPprof(r, nil, true)

		remoteReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4007/debug/pprof/", nil)
		remoteReq.RemoteAddr = "192.168.1.50:54321"
		remoteRec := httptest.NewRecorder()
		r.ServeHTTP(remoteRec, remoteReq)
		if remoteRec.Code != http.StatusForbidden {
			t.Fatalf("non-loopback status = %d, want 403", remoteRec.Code)
		}

		localReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4007/debug/pprof/cmdline", nil)
		localReq.RemoteAddr = "127.0.0.1:54321"
		localRec := httptest.NewRecorder()
		r.ServeHTTP(localRec, localReq)
		if localRec.Code != http.StatusOK {
			t.Fatalf("loopback status = %d, want 200", localRec.Code)
		}
	})
}

func TestStartPprofListenerRequiresLoopback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := startPprofListener(ctx, "0.0.0.0:6060"); err == nil {
		t.Fatalf("expected non-loopback pprof address to be rejected")
	}
	if err := startPprofListener(ctx, ":6060"); err == nil {
		t.Fatalf("expected wildcard :6060 pprof address to be rejected")
	}
	if err := startPprofListener(ctx, "127.0.0.1:0"); err != nil {
		t.Fatalf("expected loopback 127.0.0.1:0 to succeed, got %v", err)
	}
}
