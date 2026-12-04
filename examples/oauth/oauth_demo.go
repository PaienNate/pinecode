// 简单的 OAuth 认证示例 (Go 版本)
// 演示如何使用 https://auth-api.sealdice.com/ 的 OAuth 服务完成认证
//
// 使用方法:
// 1. 先在 https://auth-api.sealdice.com/ 注册应用，获取 Client ID 和 Client Secret
// 2. 填写下面的配置信息
// 3. 运行脚本: go run oauth_demo.go
// 4. 在浏览器中完成登录和授权
// 5. 脚本会自动获取 access_token 和用户信息

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ==================== 配置信息 ====================
// 请根据你注册的应用填写以下信息

const (
	CLIENT_ID     = "your_client_id"                                 // 你的 Client ID
	CLIENT_SECRET = "your_client_secret"                             // 你的 Client Secret（可选，支持公开客户端）
	REDIRECT_URI  = "http://localhost:8080/callback"                 // 回调地址，必须与注册时填写的一致

	// OAuth 服务端点
	AUTH_BASE_URL = "https://auth-api.sealdice.com"
)

var (
	authorizeURL = AUTH_BASE_URL + "/oauth/authorize"
	tokenURL     = AUTH_BASE_URL + "/oauth/token"
	userinfoURL  = AUTH_BASE_URL + "/oauth/userinfo"

	// 请求的权限范围
	scopes = "openid profile email"
)

// ==================== PKCE 工具函数 ====================

func generateCodeVerifier() string {
	// 生成随机 code_verifier
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func generateCodeChallenge(verifier string) string {
	// 计算 code_challenge (SHA256 哈希)
	hash := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(hash[:])
}

func generateState() string {
	// 生成随机 state
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// ==================== OAuth 流程 ====================

type OAuthState struct {
	CodeVerifier string
	State        string
	Done         chan bool
	AccessToken  string
	Error        string
}

var oauthState = &OAuthState{
	Done: make(chan bool),
}

// TokenRequest Token 请求体
type TokenRequest struct {
	GrantType    string `json:"grant_type"`
	Code         string `json:"code,omitempty"`
	RedirectURI  string `json:"redirect_uri,omitempty"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"`
	CodeVerifier string `json:"code_verifier,omitempty"`
}

// TokenResponse 表示 Token 端点的响应
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// UserInfo 表示用户信息
type UserInfo struct {
	Sub           string `json:"sub"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Picture       string `json:"picture"`
}

func callbackHandler(w http.ResponseWriter, r *http.Request) {
	fmt.Println("\n[回调] 收到请求: " + r.URL.String())

	// 解析查询参数
	query := r.URL.Query()

	// 检查错误
	if errMsg := query.Get("error"); errMsg != "" {
		errDesc := query.Get("error_description")
		fmt.Printf("[回调] [错误] 授权失败: %s - %s\n", errMsg, errDesc)
		http.Error(w, fmt.Sprintf("授权失败: %s - %s", errMsg, errDesc), http.StatusBadRequest)
		oauthState.Error = fmt.Sprintf("%s: %s", errMsg, errDesc)
		oauthState.Done <- true
		return
	}

	code := query.Get("code")
	state := query.Get("state")

	fmt.Printf("[回调] 授权码 (code): %s...\n", code[:30])
	fmt.Printf("[回调] 状态码 (state): %s\n", state)
	fmt.Printf("[回调] 期望的 state: %s\n", oauthState.State)

	if code == "" {
		fmt.Println("[回调] [错误] 未收到授权码")
		http.Error(w, "未收到授权码", http.StatusBadRequest)
		oauthState.Error = "未收到授权码"
		oauthState.Done <- true
		return
	}

	// 验证 state
	if state != oauthState.State {
		fmt.Printf("[回调] [错误] State 验证失败! 期望: %s, 实际: %s\n", oauthState.State, state)
		http.Error(w, "State 验证失败", http.StatusBadRequest)
		oauthState.Error = "State 验证失败"
		oauthState.Done <- true
		return
	}

	fmt.Println("[回调] State 验证通过")
	fmt.Println("\n===== 步骤 3: 用授权码换取 Token =====")

	// 换取 Token
	tokenResp, err := exchangeCodeForToken(code)
	if err != nil {
		fmt.Printf("[Token] [错误] 换取 Token 失败: %v\n", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		oauthState.Error = err.Error()
		oauthState.Done <- true
		return
	}

	fmt.Printf("[Token] [成功] 获取到 Access Token: %s...\n", tokenResp.AccessToken[:30])
	fmt.Printf("[Token] Token 类型: %s\n", tokenResp.TokenType)
	fmt.Printf("[Token] 有效期: %d 秒\n", tokenResp.ExpiresIn)
	fmt.Printf("[Token] 授权范围: %s\n", tokenResp.Scope)
	if tokenResp.RefreshToken != "" {
		fmt.Printf("[Token] Refresh Token: %s...\n", tokenResp.RefreshToken[:30])
	}

	oauthState.AccessToken = tokenResp.AccessToken

	// 获取用户信息
	fmt.Println("\n===== 步骤 4: 获取用户信息 =====")
	userInfo, err := getUserInfo(tokenResp.AccessToken)
	if err != nil {
		fmt.Printf("[UserInfo] [错误] 获取用户信息失败: %v\n", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		oauthState.Error = err.Error()
		oauthState.Done <- true
		return
	}

	fmt.Println("\n===== 用户信息 =====")
	userJSON, _ := json.MarshalIndent(userInfo, "", "  ")
	fmt.Println(string(userJSON))
	fmt.Println("\n===== 认证成功! =====")

	// 返回成功页面
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `
<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <style>
        body { font-family: Arial, sans-serif; text-align: center; padding: 50px; background: #f5f5f5; }
        .container { background: white; padding: 40px; border-radius: 10px; max-width: 600px; margin: 0 auto; box-shadow: 0 2px 10px rgba(0,0,0,0.1); }
        h2 { color: #4CAF50; }
        .success { color: #4CAF50; font-size: 60px; margin: 20px 0; }
        .info { text-align: left; background: #f9f9f9; padding: 15px; border-radius: 5px; margin: 20px 0; }
        pre { margin: 0; white-space: pre-wrap; word-wrap: break-word; }
    </style>
</head>
<body>
    <div class="container">
        <div class="success">✅</div>
        <h2>认证成功！</h2>
        <p>授权流程已完成，请回到终端查看详细信息。</p>
        <div class="info">
            <strong>用户信息:</strong>
            <pre>%s</pre>
        </div>
        <p style="color: #666; font-size: 14px;">可以关闭此页面了</p>
    </div>
</body>
</html>
`, string(userJSON))

	oauthState.Done <- true
}

func exchangeCodeForToken(code string) (*TokenResponse, error) {
	reqBody := TokenRequest{
		GrantType:    "authorization_code",
		Code:         code,
		RedirectURI:  REDIRECT_URI,
		ClientID:     CLIENT_ID,
		ClientSecret: CLIENT_SECRET,
		CodeVerifier: oauthState.CodeVerifier,
	}

	// 检查是否使用 Client Secret
	if CLIENT_SECRET != "" && CLIENT_SECRET != "your_client_secret" {
		fmt.Println("[Token] 使用 Client Secret 进行认证")
	} else {
		fmt.Println("[Token] 使用 PKCE 公开客户端模式（无 Client Secret）")
		reqBody.ClientSecret = ""
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("序列化请求失败: %w", err)
	}

	fmt.Printf("[Token] 请求地址: %s\n", tokenURL)
	fmt.Printf("[Token] 请求体: %s\n", string(jsonData))

	req, err := http.NewRequest("POST", tokenURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	client := &http.Client{
		Timeout: 10 * time.Second,
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}

	var tokenResp TokenResponse
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return nil, fmt.Errorf("解析响应失败: %w", err)
	}

	return &tokenResp, nil
}

func getUserInfo(accessToken string) (*UserInfo, error) {
	fmt.Printf("[UserInfo] 请求地址: %s\n", userinfoURL)
	fmt.Printf("[UserInfo] Authorization: Bearer %s...\n", accessToken[:30])

	req, err := http.NewRequest("GET", userinfoURL, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	client := &http.Client{
		Timeout: 10 * time.Second,
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}

	var userInfo UserInfo
	if err := json.Unmarshal(body, &userInfo); err != nil {
		return nil, fmt.Errorf("解析响应失败: %w", err)
	}

	return &userInfo, nil
}

func main() {
	fmt.Println(strings.Repeat("=", 60))
	fmt.Println(" OAuth 认证示例 (Go)")
	fmt.Println(" 服务端: https://auth-api.sealdice.com/")
	fmt.Println(strings.Repeat("=", 60))

	// 检查配置
	if CLIENT_ID == "your_client_id" {
		fmt.Println("\n[!] 请先修改脚本中的配置信息!")
		fmt.Println("    CLIENT_ID, CLIENT_SECRET, REDIRECT_URI")
		return
	}

	fmt.Println("\n[配置]")
	fmt.Printf("  Client ID: %s\n", CLIENT_ID)
	if CLIENT_SECRET != "" && CLIENT_SECRET != "your_client_secret" {
		fmt.Println("  Client Secret: 已设置")
	} else {
		fmt.Println("  Client Secret: 未设置")
	}
	fmt.Printf("  Redirect URI: %s\n", REDIRECT_URI)
	fmt.Printf("  请求权限: %s\n", scopes)

	// 生成 PKCE 参数
	fmt.Println("\n===== 步骤 1: 生成 PKCE 参数 =====")
	oauthState.CodeVerifier = generateCodeVerifier()
	oauthState.State = generateState()
	codeChallenge := generateCodeChallenge(oauthState.CodeVerifier)

	fmt.Printf("[PKCE] code_verifier: %s...\n", oauthState.CodeVerifier[:40])
	fmt.Printf("[PKCE] code_challenge: %s...\n", codeChallenge[:40])
	fmt.Printf("[PKCE] state: %s\n", oauthState.State)

	// 构建授权 URL
	authURL, _ := url.Parse(authorizeURL)
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", CLIENT_ID)
	q.Set("redirect_uri", REDIRECT_URI)
	q.Set("scope", scopes)
	q.Set("state", oauthState.State)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	authURL.RawQuery = q.Encode()

	fmt.Println("\n===== 步骤 2: 浏览器授权 =====")
	fmt.Print("请在浏览器中访问以下 URL 完成授权:\n\n")
	fmt.Println(strings.Repeat("-", 60))
	fmt.Println(authURL.String())
	fmt.Println(strings.Repeat("-", 60))
	fmt.Printf("\n等待回调到 %s ...\n", REDIRECT_URI)

	// 启动 HTTP 服务器
	http.HandleFunc("/callback", callbackHandler)
	go http.ListenAndServe(":8080", nil)
	fmt.Println("[HTTP] 服务器已启动，监听 localhost:8080")

	// 等待完成
	<-oauthState.Done

	if oauthState.Error != "" {
		fmt.Printf("\n[错误] 认证失败: %s\n", oauthState.Error)
	} else if oauthState.AccessToken != "" {
		fmt.Printf("\n[成功] Access Token 获取成功!\n")
		fmt.Printf("       Token: %s...\n", oauthState.AccessToken[:50])
	}

	fmt.Println("\n" + strings.Repeat("=", 60))
	fmt.Println(" 认证流程结束")
	fmt.Println(strings.Repeat("=", 60))
}
