package user

import (
	"strings"
	"testing"

	"auth/utils"
)

func TestBuildPasswordResetURL(t *testing.T) {
	appConfig = &utils.AppConfig{}
	if _, err := buildPasswordResetURL("token"); err == nil {
		t.Fatal("missing password reset URL must fail")
	}

	appConfig.Email.PasswordResetURL = "https://auth.example/reset-password.html?source=email"
	got, err := buildPasswordResetURL("secret token")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "source=email") || !strings.Contains(got, "token=secret+token") {
		t.Fatalf("unexpected reset URL: %s", got)
	}
}
