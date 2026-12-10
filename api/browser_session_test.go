package api

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/api/h"
	account "auth/api/user"
	"auth/model"
	"auth/service/captcha"
	users "auth/service/user"
	"auth/utils"
)

func TestBrowserSessionLifecycle(t *testing.T) {
	cfg := &utils.AppConfig{DSN: filepath.Join(t.TempDir(), "auth.db"), AutoMigrate: true}
	if err := model.DBInit(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.DBClose)
	if _, err := users.UserCreate("browser_user", "password123", "Browser User"); err != nil {
		t.Fatal(err)
	}
	captcha.Init(&captcha.Config{})
	router := gin.New()
	api, _ := h.NewAPI(router, cfg)
	account.Register(api, cfg)

	account.RegisterAdmin(api, cfg)
	t.Setenv("PINECODE_PERSONAL_FILE_ROOT", t.TempDir())
	h.ProtectWorkbench(api, false)
	contract.RegisterPersonalFiles(api, contractimpl.New(contractimpl.Deps{Directory: t.TempDir()}))
	request := func(method, path, origin, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		q := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		q.Header.Set("Origin", origin)
		q.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			q.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, q)
		return w
	}
	const session = "/api/v1/user/browser-session"
	const credentials = `{"username":"browser_user","password":"password123"}`
	if w := request("POST", session, "http://elsewhere", credentials, nil); w.Code != 403 {
		t.Fatalf("cross-origin login: %d %s", w.Code, w.Body)
	}
	w := request("POST", session, "http://localhost", credentials, nil)
	cookies := w.Result().Cookies()
	if w.Code != 200 || len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Value == "" || strings.Contains(w.Body.String(), cookies[0].Value) {
		t.Fatalf("invalid login response: status %d, cookies %d", w.Code, len(cookies))
	}
	c := cookies[0]
	// Second login on another device must NOT kick out the first session.
	w2 := request("POST", session, "http://localhost", credentials, nil)
	if w2.Code != 200 || len(w2.Result().Cookies()) != 1 {
		t.Fatalf("second device login: %d", w2.Code)
	}
	c2 := w2.Result().Cookies()[0]
	if w := request("GET", "/api/v1/user/info", "", "", c); w.Code != 200 {
		t.Fatalf("first device kicked after second login: %d %s", w.Code, w.Body)
	}
	if w := request("GET", "/api/v1/user/info", "", "", c2); w.Code != 200 {
		t.Fatalf("second device info: %d %s", w.Code, w.Body)
	}
	// The server accepts the token for 15 days, so the browser has to keep the cookie that long: a
	// cookie without a lifetime is dropped when the browser closes, and the user looks signed out
	// while the token still works.
	if want := int(users.AccessTokenTTL.Seconds()); c.MaxAge != want {
		t.Fatalf("login cookie MaxAge = %d, want %d", c.MaxAge, want)
	}
	if w := request("GET", "/api/v1/user/info", "", "", c); w.Code != 200 {
		t.Fatalf("read with cookie: %d %s", w.Code, w.Body)
	}

	// Logged-in users get personal files with zero secondary Basic password gate;
	// unauthenticated requests still get 401 (with UnauthorizedError tag), and cross-origin writes get 403.
	for _, tc := range []struct {
		method, path, origin string
		basicAuth            bool
		cookie               *http.Cookie
		want                 int
	}{
		{"GET", "/api/personal/files/list", "", false, c, 200},
		{"GET", "/api/personal/files/list", "", true, c, 200},
		{"GET", "/api/personal/files/list", "", false, nil, 401},
		{"POST", "/api/personal/files/mkdir?path=folder", "http://elsewhere", false, c, 403},
		{"POST", "/api/personal/files/mkdir?path=folder", "http://elsewhere", true, c, 403},
	} {
		q := httptest.NewRequest(tc.method, "http://localhost"+tc.path, nil)
		if tc.basicAuth {
			q.SetBasicAuth("opencode", "ignored")
		}
		q.Header.Set("Origin", tc.origin)
		if tc.cookie != nil {
			q.AddCookie(tc.cookie)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, q)
		if w.Code != tc.want {
			t.Errorf("personal files %s: got %d want %d: %s", tc.path, w.Code, tc.want, w.Body)
		}
		if tc.want == 401 && !strings.Contains(w.Body.String(), `"_tag":"UnauthorizedError"`) {
			t.Errorf("expected UnauthorizedError tag on 401, got: %s", w.Body)
		}
	}
	if w := request("DELETE", session, "http://elsewhere", "", c); w.Code != 403 {
		t.Fatalf("cross-origin logout: %d %s", w.Code, w.Body)
	}
	if w := request("DELETE", session, "http://localhost", "", c); w.Code != 200 || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].MaxAge != -1 {
		t.Fatalf("logout: %d %s", w.Code, w.Body)
	}
	if w := request("GET", "/api/v1/user/info", "", "", c); w.Code != 401 {
		t.Fatalf("revoked cookie: %d %s", w.Code, w.Body)
	}
	// Second device stays valid after first device signs out.
	if w := request("GET", "/api/v1/user/info", "", "", c2); w.Code != 200 {
		t.Fatalf("second device after first logout: %d %s", w.Code, w.Body)
	}

	admin, err := users.UserCreateAdmin("browser_admin", "password123")
	if err != nil {
		t.Fatal(err)
	}
	const create = "/api/v1/admin/user/create"
	// Any authenticated user can manage accounts without extra admin restrictions.
	if w = request("POST", create, "http://localhost", `{"username":"member_created","password":"password123"}`, c2); w.Code != 200 {
		t.Fatalf("authenticated member account creation: %d %s", w.Code, w.Body)
	}
	// Unauthenticated user cannot access admin endpoints.
	if w = request("POST", create, "http://localhost", `{"username":"unauth_user","password":"password123"}`, nil); w.Code != 401 {
		t.Fatalf("unauthenticated account creation: %d %s", w.Code, w.Body)
	}
	w = request("POST", session, "http://localhost", `{"username":"browser_admin","password":"password123"}`, nil)
	if w.Code != 200 {
		t.Fatalf("admin login: %d", w.Code)
	}
	adminCookie := w.Result().Cookies()[0]
	if w = request("POST", create, "http://localhost", `{"username":"new_member","password":"password123"}`, adminCookie); w.Code != 200 {
		t.Fatalf("admin account creation: %d %s", w.Code, w.Body)
	}
	for _, action := range []string{"disable", "revoke-admin", "delete"} {
		if w = request("POST", "/api/v1/admin/user/"+action+"/"+admin.ID, "http://localhost", "", adminCookie); w.Code != 409 {
			t.Errorf("last admin %s: %d %s", action, w.Code, w.Body)
		}
	}
}

func TestBootstrapAndOpenAPIProtection(t *testing.T) {
	cfg := &utils.AppConfig{
		DSN:            filepath.Join(t.TempDir(), "bootstrap.db"),
		AutoMigrate:    true,
		OpenAPIEnabled: true,
		DocsPath:       "/docs",
	}
	if err := model.DBInit(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.DBClose)
	captcha.Init(&captcha.Config{})

	router := gin.New()
	h.ProtectOpenAPIDocs(router, cfg.DocsPath, cfg.AdminTokens, false)
	api, _ := h.NewAPI(router, cfg)
	account.Register(api, cfg)

	// Unauthenticated access to OpenAPI spec and docs must be blocked when auth is enabled.
	for _, path := range []string{"/openapi.json", "/docs"} {
		q := httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, q)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s: got %d want 401: %s", path, w.Code, w.Body)
		}
		if !strings.Contains(w.Body.String(), `"_tag":"UnauthorizedError"`) {
			t.Fatalf("unauthenticated %s missing UnauthorizedError tag: %s", path, w.Body)
		}
	}

	// First user bootstrap succeeds when 0 users exist and issues a session cookie.
	req := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/user/bootstrap", strings.NewReader(`{"username":"owner","password":"password123"}`))
	req.Header.Set("Origin", "http://localhost")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK || len(w.Result().Cookies()) != 1 {
		t.Fatalf("bootstrap failed: %d %s", w.Code, w.Body)
	}
	cookie := w.Result().Cookies()[0]

	// Second bootstrap attempt must fail with 409 Conflict.
	req2 := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/user/bootstrap", strings.NewReader(`{"username":"second","password":"password123"}`))
	req2.Header.Set("Origin", "http://localhost")
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)
	if w2.Code != http.StatusConflict {
		t.Fatalf("second bootstrap: got %d want 409: %s", w2.Code, w2.Body)
	}

	// Authenticated user can access OpenAPI spec and docs.
	for _, path := range []string{"/openapi.json", "/docs"} {
		q := httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil)
		q.AddCookie(cookie)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, q)
		if w.Code != http.StatusOK {
			t.Fatalf("authenticated %s: got %d want 200: %s", path, w.Code, w.Body)
		}
	}
}

func TestWorkbenchEventStreamStopsAfterRevocation(t *testing.T) {
	cfg := &utils.AppConfig{DSN: filepath.Join(t.TempDir(), "auth.db"), AutoMigrate: true}
	if err := model.DBInit(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.DBClose)
	u, err := users.UserCreate("stream_member", "password123", "")
	if err != nil {
		t.Fatal(err)
	}
	token, err := users.AccessTokenGenerate(u.ID)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	api, _ := h.NewAPI(router, cfg)
	h.ProtectWorkbench(api, false)
	contract.RegisterEvent(api, nil)
	server := httptest.NewServer(router)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/event", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	stream := bufio.NewReader(response.Body)
	if line, err := stream.ReadString('\n'); response.StatusCode != http.StatusOK || err != nil || !strings.Contains(line, "server.connected") {
		t.Fatalf("stream handshake: %d %q %v", response.StatusCode, line, err)
	}
	if _, err := stream.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if err := users.AccessTokenDeleteAllByUserID(u.ID); err != nil {
		t.Fatal(err)
	}
	contract.PublishTypedEvent("test.after.revocation", map[string]any{})
	if line, err := stream.ReadString('\n'); err != io.EOF || line != "" {
		t.Fatalf("revoked stream got %q, %v", line, err)
	}
}
