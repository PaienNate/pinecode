package clientpreset

import (
	"strings"
	"testing"
)

func TestCatalogueLoads(t *testing.T) {
	if err := Error(); err != nil {
		t.Fatalf("catalogue did not parse: %v", err)
	}
	all := All()
	if len(all) < 8 {
		t.Fatalf("only %d presets: the catalogue looks truncated", len(all))
	}
	for _, client := range all {
		if strings.TrimSpace(client.ID) == "" {
			t.Errorf("preset %q has no id", client.Label)
		}
		if strings.TrimSpace(client.Label) == "" {
			t.Errorf("preset %q has no label", client.ID)
		}
		if strings.TrimSpace(client.Note) == "" {
			t.Errorf("preset %q has no note", client.ID)
		}
		if len(client.Headers) == 0 {
			t.Errorf("preset %q carries no headers", client.ID)
		}
		if !Has(client.ID) {
			t.Errorf("preset %q is in the list but not indexed", client.ID)
		}
	}
}

func TestIDsAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, id := range IDs() {
		if seen[id] {
			t.Errorf("duplicate preset id %q", id)
		}
		seen[id] = true
	}
}

func TestEveryPresetNamesItsSource(t *testing.T) {
	// Provenance is the point of the catalogue: a header whose origin is not
	// written down cannot be checked against the client it claims to be.
	for _, client := range All() {
		if !strings.Contains(client.Source, "internal/") {
			t.Errorf("preset %q does not name its source file: %q", client.ID, client.Source)
		}
	}
}

func TestVersionPlaceholderIsResolved(t *testing.T) {
	for _, client := range All() {
		for _, header := range client.Headers {
			if strings.Contains(header.Value, versionPlaceholder) {
				t.Errorf("%s %s still holds the placeholder: %q", client.ID, header.Name, header.Value)
			}
		}
	}
	// The mechanism itself, independent of whether any shipped preset uses it.
	resolved := resolveHeaders([]Header{{Name: "User-Agent", Value: "PineCode/" + versionPlaceholder}})
	if got := resolved[0].Value; strings.Contains(got, "{{") || !strings.HasPrefix(got, "PineCode/") {
		t.Errorf("resolveHeaders left %q, want a substituted version", got)
	}
}

func TestKnownFingerprints(t *testing.T) {
	cases := map[string]map[string]string{
		"codex-cli": {
			"User-Agent": "codex_cli_rs/0.159.0",
			"originator": "codex_cli_rs",
			"version":    "0.159.0",
		},
		"codebuddy": {
			"User-Agent":          "CLI/2.175.0 CodeBuddy/2.175.0",
			"x-codebuddy-request": "1",
		},
		"workbuddy": {
			"User-Agent": "WorkBuddy/5.5.6",
			"X-Domain":   "www.workbuddy.ai",
		},
		"zcode": {
			"anthropic-version": "2023-06-01",
		},
	}
	for id, want := range cases {
		got := Headers(id)
		for name, value := range want {
			if got[name] != value {
				t.Errorf("Headers(%q)[%q] = %q, want %q", id, name, got[name], value)
			}
		}
	}
}

func TestMergeLetsRowHeadersWin(t *testing.T) {
	merged := Merge("codex-cli", map[string]string{
		"version": "9.9.9",
		"x-row":   "kept",
	})
	if merged["version"] != "9.9.9" {
		t.Errorf("row header did not win: %q", merged["version"])
	}
	if merged["originator"] != "codex_cli_rs" {
		t.Errorf("preset header was dropped: %q", merged["originator"])
	}
	if merged["x-row"] != "kept" {
		t.Errorf("row-only header was dropped: %q", merged["x-row"])
	}
	// The preset's own map must not be mutated by a merge.
	if Headers("codex-cli")["version"] != "0.159.0" {
		t.Error("Merge mutated the catalogue entry")
	}
}

func TestUnknownPreset(t *testing.T) {
	if Has("nope") {
		t.Error("Has(\"nope\") = true")
	}
	if Headers("nope") != nil {
		t.Error("Headers(\"nope\") is not nil")
	}
	if Merge("nope", nil) != nil {
		t.Error("Merge(\"nope\", nil) is not nil")
	}
	if Merge("", map[string]string{"a": "b"})["a"] != "b" {
		t.Error("Merge with no preset dropped the extra headers")
	}
}
