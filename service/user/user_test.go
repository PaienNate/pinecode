package user

import "testing"

func TestUserAuthenticateByEmail(t *testing.T) {
	initUserTestDB(t)

	created, err := UserCreate("alice", "correct-password", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UserBindEmail(created.ID, "Alice@Example.com"); err != nil {
		t.Fatal(err)
	}

	authenticated, err := UserAuthenticate(" ALICE@example.COM ", "correct-password")
	if err != nil {
		t.Fatalf("authenticate by email: %v", err)
	}
	if authenticated.ID != created.ID {
		t.Fatalf("authenticated user ID = %q, want %q", authenticated.ID, created.ID)
	}
}
