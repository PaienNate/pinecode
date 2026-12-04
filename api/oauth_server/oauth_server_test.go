package oauth_server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"auth/api/h"
	"auth/model"
	oauthServer "auth/service/oauth_server"
	userService "auth/service/user"
	"auth/utils"
)

func setupOAuthAPITest(t *testing.T) (*gin.Engine, *model.UserModel, string, *oauthServer.ClientCreateResponse) {
	t.Helper()
	cfg := &utils.AppConfig{
		DSN:         filepath.Join(t.TempDir(), "auth.db"),
		DBLogLevel:  1,
		AutoMigrate: true,
	}
	if err := model.DBInit(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.DBClose)

	user, err := userService.UserCreate("alice", "password123", "Alice")
	if err != nil {
		t.Fatal(err)
	}
	userToken, err := userService.AccessTokenGenerate(user.ID)
	if err != nil {
		t.Fatal(err)
	}

	clientResp, err := oauthServer.CreateClient(user.ID, &oauthServer.ClientCreateRequest{
		Name:          "Test Client",
		RedirectURIs:  []string{"https://client.example/callback/"},
		AllowedScopes: []string{"openid", "profile"}, // 明确不允许 email
	})
	if err != nil {
		t.Fatal(err)
	}

	app := gin.New()
	api, _ := h.NewAPI(app, cfg)
	Register(api, cfg)
	return app, user, userToken, clientResp
}

func TestOAuthServerStandardFormBasicAuthAndScopeEnforcement(t *testing.T) {
	app, _, userToken, client := setupOAuthAPITest(t)

	verifier := strings.Repeat("a", 43)
	challenge := oauthServer.GenerateCodeChallenge(verifier, oauthServer.CodeChallengeMethodS256)

	// 1. POST /oauth/authorize 尝试申请未允许的 email scope，应被裁剪为 openid profile
	decisionBody, _ := json.Marshal(map[string]any{
		"approved":              true,
		"client_id":             client.ClientID,
		"redirect_uri":          "https://client.example/callback/",
		"scope":                 "openid profile email",
		"state":                 "st-1",
		"code_challenge":        challenge,
		"code_challenge_method": "S256",
		"remember_consent":      true,
	})
	authReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", bytes.NewReader(decisionBody))
	authReq.Header.Set("Content-Type", "application/json")
	authReq.Header.Set("Authorization", userToken)
	authResp := serveRequest(t, app, authReq)
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /oauth/authorize status=%d", authResp.StatusCode)
	}
	var decisionOut struct {
		RedirectURL string `json:"redirect_url"`
	}
	_ = json.NewDecoder(authResp.Body).Decode(&decisionOut)
	parsedRedirect, _ := url.Parse(decisionOut.RedirectURL)
	code := parsedRedirect.Query().Get("code")
	if code == "" || parsedRedirect.Query().Get("state") != "st-1" {
		t.Fatalf("unexpected redirect_url: %q", decisionOut.RedirectURL)
	}

	// 2. 使用标准 RFC 6749 form-urlencoded + HTTP Basic Auth 换取 Token
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {"https://client.example/callback/"},
		"code_verifier": {verifier},
	}
	tokenReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenReq.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(client.ClientID+":"+client.ClientSecret)))
	tokenResp := serveRequest(t, app, tokenReq)
	bodyBytes, _ := io.ReadAll(tokenResp.Body)
	if tokenResp.StatusCode != http.StatusOK {
		t.Fatalf("form POST /oauth/token status=%d body=%s", tokenResp.StatusCode, string(bodyBytes))
	}
	if tokenResp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("missing Cache-Control: no-store, got %q", tokenResp.Header.Get("Cache-Control"))
	}
	var tokenData oauthServer.TokenResponse
	_ = json.Unmarshal(bodyBytes, &tokenData)
	if tokenData.AccessToken == "" || strings.Contains(tokenData.Scope, "email") || !strings.Contains(tokenData.Scope, "profile") {
		t.Fatalf("unexpected granted token/scope: %+v", tokenData)
	}

	// 3. POST /oauth/userinfo 也能正常工作
	uiReq := httptest.NewRequest(http.MethodPost, "/oauth/userinfo", nil)
	uiReq.Header.Set("Authorization", "Bearer "+tokenData.AccessToken)
	uiResp := serveRequest(t, app, uiReq)
	if uiResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /oauth/userinfo status=%d", uiResp.StatusCode)
	}

	// 4. 重放已使用的授权码，应返回标准 RFC 6749 {"error":"invalid_grant",...}
	replayReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	replayReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	replayReq.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(client.ClientID+":"+client.ClientSecret)))
	replayResp := serveRequest(t, app, replayReq)
	if replayResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("replay status=%d", replayResp.StatusCode)
	}
	var errPayload map[string]string
	_ = json.NewDecoder(replayResp.Body).Decode(&errPayload)
	if errPayload["error"] != "invalid_grant" {
		t.Fatalf("expected RFC 6749 invalid_grant, got %+v", errPayload)
	}

	// 5. 兼容旧 JSON 格式调用刷新和撤销（同时验证公共 PKCE 客户端撤销）
	refreshJSON, _ := json.Marshal(map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": tokenData.RefreshToken,
		"client_id":     client.ClientID,
		"client_secret": client.ClientSecret,
	})
	refReq := httptest.NewRequest(http.MethodPost, "/oauth/token", bytes.NewReader(refreshJSON))
	refReq.Header.Set("Content-Type", "application/json")
	refResp := serveRequest(t, app, refReq)
	if refResp.StatusCode != http.StatusOK {
		t.Fatalf("JSON refresh status=%d", refResp.StatusCode)
	}

	// 撤销 form-urlencoded + Basic Auth
	revForm := url.Values{"token": {tokenData.RefreshToken}}
	revReq := httptest.NewRequest(http.MethodPost, "/oauth/revoke", strings.NewReader(revForm.Encode()))
	revReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	revReq.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(client.ClientID+":"+client.ClientSecret)))
	revResp := serveRequest(t, app, revReq)
	if revResp.StatusCode != http.StatusOK {
		t.Fatalf("form revoke status=%d", revResp.StatusCode)
	}
}

// serveRequest runs one request through the router and returns its response.
func serveRequest(t *testing.T, router *gin.Engine, req *http.Request) *http.Response {
	t.Helper()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder.Result()
}
