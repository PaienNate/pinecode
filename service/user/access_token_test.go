package user

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"auth/model"
	"auth/utils"
)

func TestAccessTokenLifecycle(t *testing.T) {
	initUserTestDB(t)

	user := &model.UserModel{Username: "alice", Password: "unused"}
	user.ID = "user-1"
	if err := model.GetDB().Create(user).Error; err != nil {
		t.Fatal(err)
	}

	token, err := AccessTokenGenerateWithTTL(user.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(token) != 64 {
		t.Fatalf("token length = %d, want 64", len(token))
	}

	var stored model.AccessTokenModel
	if err := model.GetDB().Where("user_id = ?", user.ID).First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.ID == "" || stored.ID == token || stored.ID != hashAccessToken(token) {
		t.Fatal("database must contain only the token hash")
	}

	verified, err := AccessTokenVerify(token)
	if err != nil || verified.ID != user.ID {
		t.Fatalf("verify token: user=%v err=%v", verified, err)
	}

	refreshed, err := AccessTokenRefresh(stored.ID)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed == token {
		t.Fatal("refresh must rotate the token")
	}
	if _, err := AccessTokenVerify(token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("old token error = %v, want ErrInvalidToken", err)
	}
	if _, err := AccessTokenVerify(refreshed); err != nil {
		t.Fatalf("verify refreshed token: %v", err)
	}
	if _, err := AccessTokenVerify(stored.ID + ":4102444800"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("legacy token error = %v, want ErrInvalidToken", err)
	}
}

func initUserTestDB(t *testing.T) {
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

func TestCreateLocalAdmin(t *testing.T) {
	initUserTestDB(t)
	if _, err := UserCreate("existing", "password123", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := UserCreateAdmin("existing", "password123"); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("existing user: %v", err)
	}
	if _, err := UserCreateAdmin("operator", "password123"); err != nil {
		t.Fatal(err)
	}
	u, err := UserAuthenticate("operator", "password123")
	if err != nil || !u.IsAdmin {
		t.Fatalf("admin login failed: %v", err)
	}
}
