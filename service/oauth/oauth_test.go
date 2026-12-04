package oauth

import (
	"context"
	"path/filepath"
	"testing"

	"auth/model"
	"auth/utils"
)

func initTestOAuthDB(t *testing.T) {
	t.Helper()
	cfg := &utils.AppConfig{
		DSN:         filepath.Join(t.TempDir(), "oauth.db"),
		DBLogLevel:  1,
		AutoMigrate: true,
	}
	if err := model.DBInit(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.DBClose)
}

func TestFindOrCreateUserSanitizesGoogleDotUsername(t *testing.T) {
	initTestOAuthDB(t)
	Init(&Config{RegisterOpen: true})

	user, token, err := FindOrCreateUser(context.Background(), "google", &UserInfo{
		ID:       "10001",
		Username: "alice.smith",
		Email:    "alice.smith@gmail.com",
		Name:     "Alice Smith",
		Avatar:   "https://lh3.googleusercontent.com/a/avatar",
	}, &TokenResponse{AccessToken: "third-party-secret"})
	if err != nil {
		t.Fatalf("FindOrCreateUser failed for dotted Google username: %v", err)
	}
	if user.Username != "alice_smith" || token == "" {
		t.Fatalf("unexpected user=%q token_empty=%v", user.Username, token == "")
	}

	// 不应明文落库未使用的第三方 access_token
	var binding model.OAuthBindingModel
	if err := model.GetDB().Where("provider = ? AND provider_uid = ?", "google", "10001").First(&binding).Error; err != nil {
		t.Fatalf("binding not created: %v", err)
	}
	if binding.AccessToken != "" {
		t.Fatalf("third-party access_token should not be persisted in plaintext")
	}
}

func TestProviderDisableOverridesConfigAndRecreateAfterDelete(t *testing.T) {
	initTestOAuthDB(t)
	Init(&Config{
		RegisterOpen: true,
		GitHub: &ProviderConfig{
			Enabled:      true,
			ClientID:     "cfg-id",
			ClientSecret: "cfg-secret",
			RedirectURL:  "https://auth.example/oauth-callback.html",
		},
	})

	if _, err := GetProvider("github"); err != nil {
		t.Fatalf("expected github enabled from config: %v", err)
	}

	// 数据库显式禁用应覆盖配置文件中的启用项
	created, err := CreateProvider(&ProviderDTO{
		Name:         "github",
		DisplayName:  "GitHub",
		Enabled:      false,
		ClientID:     "db-id",
		ClientSecret: "db-secret",
		RedirectURL:  "https://auth.example/oauth-callback.html",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := GetProvider("github"); err == nil {
		t.Fatal("disabled DB provider must override config.yaml enabled provider")
	}

	// 删除后重建同名 provider 不应报唯一索引冲突
	if err := DeleteProvider(created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateProvider(&ProviderDTO{
		Name:         "github",
		DisplayName:  "GitHub New",
		Enabled:      true,
		ClientID:     "db-id-2",
		ClientSecret: "db-secret-2",
		RedirectURL:  "https://auth.example/oauth-callback.html",
	}); err != nil {
		t.Fatalf("recreate provider after delete failed: %v", err)
	}
}
