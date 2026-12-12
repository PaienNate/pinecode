package redact

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
)

func TestRedactorLongestFirstAndEncodedVariants(t *testing.T) {
	t.Parallel()

	r := New()
	secret := "my-super+secret/value=123456"
	r.SetSource("providers", []SecretEntry{
		{Name: "short", Value: "super+secret"},
		{Name: "openai_key", Value: secret},
	})

	rawText := "raw=" + secret + " url=" + url.QueryEscape(secret) + " b64=" + base64.StdEncoding.EncodeToString([]byte(secret))
	got := r.RedactString(rawText)
	if strings.Contains(got, secret) || strings.Contains(got, url.QueryEscape(secret)) || strings.Contains(got, base64.StdEncoding.EncodeToString([]byte(secret))) {
		t.Fatalf("secret leaked in redacted output: %q", got)
	}
	if strings.Count(got, "[REDACTED:OPENAI_KEY]") != 3 {
		t.Fatalf("expected longest-first [REDACTED:OPENAI_KEY] x3, got: %q", got)
	}
}

func TestRedactorStaticPatternsAndBrokerPlaceholderSafety(t *testing.T) {
	t.Parallel()

	r := New()
	input := "Authorization: Bearer sk-proj-abcdefghijklmnopqrstuvwxyz123456\n" +
		"aws=AKIAIOSFODNN7EXAMPLE\n" +
		"gh=ghp_1234567890abcdefghijklmnop\n" +
		"broker=Bearer PINE_BROKER_GITHUB_TOKEN_abcdef1234567890\n" +
		"api_key=\"verysecretvalue1234567890\"\n" +
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEpAIBAAKCAQEAtest\n-----END RSA PRIVATE KEY-----"

	got := r.RedactString(input)
	for _, forbidden := range []string{
		"sk-proj-abcdefghijklmnopqrstuvwxyz123456",
		"AKIAIOSFODNN7EXAMPLE",
		"ghp_1234567890abcdefghijklmnop",
		"verysecretvalue1234567890",
		"MIIEpAIBAAKCAQEAtest",
	} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("expected %q to be redacted, got:\n%s", forbidden, got)
		}
	}
	if !strings.Contains(got, "PINE_BROKER_GITHUB_TOKEN_abcdef1234567890") {
		t.Fatalf("broker placeholder should be preserved, got:\n%s", got)
	}
}

func TestRedactorNestedValues(t *testing.T) {
	t.Parallel()

	r := New()
	r.SetSource("gateway", []SecretEntry{{Name: "feishu_secret", Value: "fsec_0123456789abcdef"}})

	val := r.RedactValue(map[string]any{
		"output": "token is fsec_0123456789abcdef",
		"nested": []any{"ok", map[string]any{"err": "failed with fsec_0123456789abcdef"}},
	}).(map[string]any)

	if strings.Contains(val["output"].(string), "fsec_0123456789abcdef") {
		t.Fatalf("nested map string not redacted: %+v", val)
	}
	nested := val["nested"].([]any)[1].(map[string]any)
	if !strings.Contains(nested["err"].(string), "[REDACTED:FEISHU_SECRET]") {
		t.Fatalf("deeply nested string not redacted: %+v", nested)
	}
}
