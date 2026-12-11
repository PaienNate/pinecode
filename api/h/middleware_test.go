package h

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"

	"auth/utils"
)

func TestMatchAdminToken(t *testing.T) {
	if matchAdminToken([]string{"", "secret-token"}, "") {
		t.Fatal("empty token must never match")
	}
	if matchAdminToken([]string{""}, "anything") {
		t.Fatal("empty configured token must be ignored")
	}
	if !matchAdminToken([]string{"", "secret-token"}, "secret-token") {
		t.Fatal("valid admin token must match")
	}
	if matchAdminToken([]string{"secret-token"}, "wrong-token") {
		t.Fatal("wrong token must not match")
	}
}

func TestAdminTokenMiddlewareBase64UTF8Token(t *testing.T) {
	const utf8Token = "admin！secret-123"
	const asciiToken = "plain-ascii-token"

	app := gin.New()
	api := humagin.New(app, huma.DefaultConfig("test", "1.0.0"))
	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        "/admin-check",
		Middlewares: huma.Middlewares{AdminOrUserTokenMiddleware([]string{utf8Token, asciiToken})},
	}, func(ctx context.Context, _ *struct{}) (*struct{}, error) {
		return &struct{}{}, nil
	})

	// 1. 包含中文感叹号的 Token 通过 Base64 Header 编码后校验通过
	req := httptest.NewRequest(http.MethodGet, "/admin-check", nil)
	req.Header.Set("Authorization", base64.StdEncoding.EncodeToString([]byte(utf8Token)))
	req.Header.Set("X-Auth-Token-Encoding", "base64")
	resp := serveRequest(t, app, req)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("utf8 base64 token status = %d, want 204", resp.StatusCode)
	}

	// 2. 错误的含中文感叹号 Token 正常返回 401
	reqWrong := httptest.NewRequest(http.MethodGet, "/admin-check", nil)
	reqWrong.Header.Set("Authorization", base64.StdEncoding.EncodeToString([]byte("wrong！token")))
	reqWrong.Header.Set("X-Auth-Token-Encoding", "base64")
	respWrong := serveRequest(t, app, reqWrong)
	if respWrong.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong utf8 base64 token status = %d, want 401", respWrong.StatusCode)
	}

	// 3. 非法 Base64 拒绝通过
	reqBadB64 := httptest.NewRequest(http.MethodGet, "/admin-check", nil)
	reqBadB64.Header.Set("Authorization", "%%%not-base64%%%")
	reqBadB64.Header.Set("X-Auth-Token-Encoding", "base64")
	respBadB64 := serveRequest(t, app, reqBadB64)
	if respBadB64.StatusCode != http.StatusUnauthorized {
		t.Fatalf("invalid base64 status = %d, want 401", respBadB64.StatusCode)
	}

	// 4. 传统纯 ASCII Token 保持兼容
	reqASCII := httptest.NewRequest(http.MethodGet, "/admin-check", nil)
	reqASCII.Header.Set("Authorization", asciiToken)
	respASCII := serveRequest(t, app, reqASCII)
	if respASCII.StatusCode != http.StatusNoContent {
		t.Fatalf("ascii token status = %d, want 204", respASCII.StatusCode)
	}
}

func TestClientMetaMiddlewareTrustedProxies(t *testing.T) {
	run := func(trustedProxies []string) (string, string) {
		app := gin.New()
		api := humagin.New(app, huma.DefaultConfig("test", "1.0.0"))
		api.UseMiddleware(ClientMetaMiddleware(trustedProxies))

		var gotIP, gotUA string
		huma.Register(api, huma.Operation{
			Method: http.MethodGet,
			Path:   "/ping",
		}, func(ctx context.Context, _ *struct{}) (*struct{}, error) {
			gotIP = GetClientIP(ctx)
			gotUA = GetUserAgent(ctx)
			return &struct{}{}, nil
		})

		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		req.Header.Set("Cf-Connecting-Ip", "198.51.100.7")
		req.Header.Set("User-Agent", "unit-test-ua")
		serveRequest(t, app, req)
		return gotIP, gotUA
	}

	// Untrusted peer (0.0.0.0 in an in-memory request) must ignore spoofed proxy headers
	ip, ua := run(nil)
	if ip == "198.51.100.7" {
		t.Fatalf("untrusted peer spoofed IP: %q", ip)
	}
	if ua != "unit-test-ua" {
		t.Fatalf("user agent = %q, want unit-test-ua", ua)
	}

	// Trusted proxy CIDR accepts forwarded header
	ipTrusted, _ := run([]string{"0.0.0.0/0"})
	if ipTrusted != "198.51.100.7" {
		t.Fatalf("trusted proxy IP = %q, want 198.51.100.7", ipTrusted)
	}
}

func TestNewAPIOpenAPIDocsToggle(t *testing.T) {
	newApp := func(enabled bool) *gin.Engine {
		app := gin.New()
		api := NewAPI(app, &utils.AppConfig{
			OpenAPIEnabled: enabled,
			DocsPath:       "/docs",
		})
		huma.Register(api, huma.Operation{
			Method: http.MethodGet,
			Path:   "/probe",
		}, func(ctx context.Context, _ *struct{}) (*struct {
			Body struct {
				OK bool `json:"ok"`
			}
		}, error) {
			resp := &struct {
				Body struct {
					OK bool `json:"ok"`
				}
			}{}
			resp.Body.OK = true
			return resp, nil
		})
		return app
	}

	disabledApp := newApp(false)
	for _, path := range []string{"/docs", "/openapi.json", "/openapi.yaml", "/openapi-3.0.json", "/openapi-3.0.yaml", "/schemas/ErrorModel.json"} {
		resp := serveRequest(t, disabledApp, httptest.NewRequest(http.MethodGet, path, nil))
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("disabled %s status = %d, want 404", path, resp.StatusCode)
		}
	}
	probeResp := serveRequest(t, disabledApp, httptest.NewRequest(http.MethodGet, "/probe", nil))
	probeBody, _ := io.ReadAll(probeResp.Body)
	if probeResp.Header.Get("Link") != "" || strings.Contains(string(probeBody), "$schema") {
		t.Fatalf("disabled OpenAPI leaked schema metadata: Link=%q body=%s", probeResp.Header.Get("Link"), string(probeBody))
	}

	enabledApp := newApp(true)
	for _, path := range []string{"/docs", "/openapi.json", "/openapi.yaml"} {
		resp := serveRequest(t, enabledApp, httptest.NewRequest(http.MethodGet, path, nil))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("enabled %s status = %d, want 200", path, resp.StatusCode)
		}
	}
}

// serveRequest runs one request through the router and returns its response.
func serveRequest(t *testing.T, router *gin.Engine, req *http.Request) *http.Response {
	t.Helper()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder.Result()
}
