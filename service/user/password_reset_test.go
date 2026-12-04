package user

import (
	"errors"
	"testing"
	"time"

	"auth/model"
)

func TestPasswordResetTokenHashedAndSingleUse(t *testing.T) {
	initUserTestDB(t)

	u, err := UserCreate("alice", "old-password-123", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UserBindEmail(u.ID, "alice@example.com"); err != nil {
		t.Fatal(err)
	}
	u, err = UserGet(u.ID)
	if err != nil {
		t.Fatal(err)
	}

	accessToken, err := AccessTokenGenerateWithTTL(u.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	resetToken, err := PasswordResetTokenCreate(u, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(resetToken) != 64 {
		t.Fatalf("reset token length = %d, want 64", len(resetToken))
	}

	var stored model.PasswordResetTokenModel
	if err := model.GetDB().Where("user_id = ?", u.ID).First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.ID == resetToken || stored.ID != hashAccessToken(resetToken) {
		t.Fatal("database must store only the SHA-256 hash of reset token")
	}

	if _, err := PasswordResetConfirm(resetToken, "new-password-456"); err != nil {
		t.Fatalf("first reset confirm failed: %v", err)
	}
	if _, err := PasswordResetConfirm(resetToken, "another-password-789"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("second reset confirm err = %v, want ErrInvalidToken", err)
	}
	if _, err := AccessTokenVerify(accessToken); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("old access token after reset err = %v, want ErrInvalidToken", err)
	}
	if _, err := UserAuthenticate("alice", "new-password-456"); err != nil {
		t.Fatalf("authenticate with new password failed: %v", err)
	}
}
