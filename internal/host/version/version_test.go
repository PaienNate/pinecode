package version_test

import (
	"strings"
	"testing"

	"auth/internal/host/version"
)

func TestTokenCarriesNoWhitespace(t *testing.T) {
	short := version.Short()
	if short == "" {
		t.Fatal("Short() is empty")
	}

	want := strings.ReplaceAll(short, " ", "-")
	if got := version.Token(); got != want {
		t.Fatalf("Token() = %q, want %q", got, want)
	}
	if got := version.Token(); strings.ContainsAny(got, " \t") {
		t.Fatalf("Token() = %q carries whitespace", got)
	}
}
