package tooling

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDefaultOutputLineLimitsCapsGiantShellOutput(t *testing.T) {
	env := &Env{OutputLineLimits: DefaultOutputLineLimits()}

	// Reproduce the production failure: a 4 MiB single-line JSON dump from shell.
	hugeSingleLine := strings.Repeat(`{"model":"claude-opus","desc":"中文测试"},`, 100_000)
	got := ApplyOutputLimit(hugeSingleLine, "shell", env)
	if len(got) >= len(hugeSingleLine) {
		t.Fatalf("expected shell output to be truncated, len=%d", len(got))
	}
	if len(got) > hardMaxLimitedOutputBytes+512 {
		t.Fatalf("truncated output still too large: %d bytes", len(got))
	}
	if !utf8.ValidString(got) {
		t.Fatalf("truncated output broke UTF-8 boundary")
	}
	if !strings.Contains(got, "[output truncated: showing first") || !strings.Contains(got, "head/tail/grep") {
		t.Fatalf("missing shell truncation hint in tail: %q", got[max(0, len(got)-200):])
	}
}

func TestDefaultOutputLineLimitsCapsLinesAndMCPFallback(t *testing.T) {
	env := &Env{OutputLineLimits: DefaultOutputLineLimits()}

	lines := make([]string, 1500)
	for i := range lines {
		lines[i] = "line"
	}
	big := strings.Join(lines, "\n")

	shellOut := ApplyOutputLimit(big, "shell", env)
	if !strings.Contains(shellOut, "showing first 500 of 1500 lines") {
		t.Fatalf("unexpected shell line cap: %q", shellOut[max(0, len(shellOut)-160):])
	}

	mcpOut := ApplyOutputLimit(big, "mcp__custom__query", env)
	if !strings.Contains(mcpOut, "showing first 1000 of 1500 lines") {
		t.Fatalf("unexpected mcp default line cap: %q", mcpOut[max(0, len(mcpOut)-160):])
	}
}

func TestSafeUTF8PrefixPreservesRunes(t *testing.T) {
	text := strings.Repeat("中", 40) // 120 bytes, 3 bytes per rune
	for _, limit := range []int{1, 2, 3, 4, 5, 10, 11, 100} {
		cut := SafeUTF8Prefix(text, limit)
		if cut > limit {
			t.Fatalf("limit=%d: cut=%d > limit", limit, cut)
		}
		if !utf8.ValidString(text[:cut]) {
			t.Fatalf("limit=%d: cut=%d split a UTF-8 rune", limit, cut)
		}
	}
}
