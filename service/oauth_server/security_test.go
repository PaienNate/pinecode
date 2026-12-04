package oauth_server

import (
	"errors"
	"path/filepath"
	"testing"

	"auth/model"
	"auth/utils"
)

func TestAuthorizationCodeRequiresClientSecretOrPKCE(t *testing.T) {
	initOAuthTestDB(t)

	code, err := GenerateAuthorizationCode("client-1", "user-1", "https://client.example/callback", "profile", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateAuthorizationCode(code, "client-1", "https://client.example/callback", "", false); !errors.Is(err, ErrPKCERequired) {
		t.Fatalf("validation error = %v, want ErrPKCERequired", err)
	}
	if _, err := ValidateAuthorizationCode(code, "client-1", "https://client.example/callback", "", true); err != nil {
		t.Fatalf("first authenticated validation failed: %v", err)
	}
	if _, err := ValidateAuthorizationCode(code, "client-1", "https://client.example/callback", "", true); !errors.Is(err, ErrCodeUsed) {
		t.Fatalf("replayed code error = %v, want ErrCodeUsed", err)
	}
}

func TestClientURLValidation(t *testing.T) {
	initOAuthTestDB(t)

	_, err := CreateClient("user-1", &ClientCreateRequest{
		Name:         "Bad App",
		HomepageURL:  "javascript:alert(1)",
		RedirectURIs: []string{"https://client.example/callback"},
	})
	if !errors.Is(err, ErrInvalidHomepageURL) {
		t.Fatalf("javascript homepage error = %v, want ErrInvalidHomepageURL", err)
	}

	_, err = CreateClient("user-1", &ClientCreateRequest{
		Name:         "Bad Logo App",
		LogoURL:      "data:image/svg+xml,<svg/>",
		RedirectURIs: []string{"https://client.example/callback"},
	})
	if !errors.Is(err, ErrInvalidLogoURL) {
		t.Fatalf("data logo error = %v, want ErrInvalidLogoURL", err)
	}
}

func TestRefreshTokenKeepsClientAuthenticationRequirement(t *testing.T) {
	initOAuthTestDB(t)

	user := &model.UserModel{Username: "alice", Password: "unused"}
	user.ID = "user-1"
	if err := model.GetDB().Create(user).Error; err != nil {
		t.Fatal(err)
	}

	client := &model.OAuthClientModel{
		ClientID:        "client-1",
		ClientSecret:    hashSecret("secret"),
		Name:            "test client",
		RedirectURIs:    "[]",
		OwnerID:         user.ID,
		Enabled:         true,
		AccessTokenTTL:  3600,
		RefreshTokenTTL: 3600,
	}
	client.ID = "client-model-1"
	if err := model.GetDB().Create(client).Error; err != nil {
		t.Fatal(err)
	}

	pair, err := GenerateTokenPair(client, user.ID, "profile", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RefreshAccessToken(client.ClientID, "", pair.RefreshToken); !errors.Is(err, ErrClientAuthRequired) {
		t.Fatalf("refresh error = %v, want ErrClientAuthRequired", err)
	}
	if _, err := RefreshAccessToken(client.ClientID, "secret", pair.RefreshToken); err != nil {
		t.Fatalf("authenticated refresh: %v", err)
	}
}

func TestConsentReSaveAfterDeleteAndPKCEPublicRevoke(t *testing.T) {
	initOAuthTestDB(t)

	// 软删除后重新 SaveConsent 不应触发唯一索引冲突
	if err := SaveConsent("u1", "c1", "openid"); err != nil {
		t.Fatal(err)
	}
	if err := DeleteConsent("u1", "c1"); err != nil {
		t.Fatal(err)
	}
	if err := SaveConsent("u1", "c1", "openid profile"); err != nil {
		t.Fatalf("re-save consent after delete failed: %v", err)
	}
	if !HasConsent("u1", "c1", "openid profile") {
		t.Fatal("expected re-saved consent to be active")
	}

	// PKCE verifier 长度校验（< 43 必须拒绝）
	shortChallenge := GenerateCodeChallenge("short", CodeChallengeMethodS256)
	if VerifyPKCE("short", shortChallenge, CodeChallengeMethodS256) {
		t.Fatal("short PKCE verifier (<43) must be rejected")
	}

	// CreateClient 拒绝非法 redirect_uri / #fragment，且保留末尾斜杠原样
	if _, err := CreateClient("u1", &ClientCreateRequest{
		Name:         "Bad Redirect",
		RedirectURIs: []string{"javascript:alert(1)"},
	}); !errors.Is(err, ErrInvalidRedirectURI) {
		t.Fatalf("expected ErrInvalidRedirectURI, got %v", err)
	}
	if _, err := CreateClient("u1", &ClientCreateRequest{
		Name:         "Fragment Redirect",
		RedirectURIs: []string{"https://app.example/cb#frag"},
	}); !errors.Is(err, ErrInvalidRedirectURI) {
		t.Fatalf("expected ErrInvalidRedirectURI for fragment, got %v", err)
	}

	// 公共 PKCE 客户端无需 client_secret 也可撤销自己的 token；机密客户端仍需 client_secret
	user := &model.UserModel{Username: "bob", Password: "unused"}
	user.ID = "u-bob"
	if err := model.GetDB().Create(user).Error; err != nil {
		t.Fatal(err)
	}
	created, err := CreateClient(user.ID, &ClientCreateRequest{
		Name:         "PKCE App",
		RedirectURIs: []string{"https://app.example/cb/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	client, _ := GetClientByClientID(created.ClientID)
	if !ValidateRedirectURI(client, "https://app.example/cb/") {
		t.Fatal("redirect_uri with trailing slash must match exact registered URI")
	}

	pubPair, err := GenerateTokenPair(client, user.ID, "openid", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RefreshAccessToken(client.ClientID, "", pubPair.RefreshToken); err != nil {
		t.Fatalf("public PKCE client refresh failed: %v", err)
	}
	if err := RevokeToken(pubPair.RefreshToken, client.ClientID, ""); err != nil {
		t.Fatalf("public PKCE client revoke failed: %v", err)
	}
	confPair, err := GenerateTokenPair(client, user.ID, "openid", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := RevokeToken(confPair.RefreshToken, client.ClientID, ""); !errors.Is(err, ErrClientAuthRequired) {
		t.Fatalf("confidential token revoke without secret = %v, want ErrClientAuthRequired", err)
	}
}

func initOAuthTestDB(t *testing.T) {
	t.Helper()
	config := &utils.AppConfig{
		DSN:         filepath.Join(t.TempDir(), "auth.db"),
		DBLogLevel:  1,
		AutoMigrate: true,
	}
	if err := model.DBInit(config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.DBClose)
}
