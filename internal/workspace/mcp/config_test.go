package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeJSON puts one file in place, with its directories.
func writeJSON(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// loadIn builds a workspace with the given global and project bodies and loads it.
func loadIn(t *testing.T, global, project, trust string) (Loaded, string, string) {
	t.Helper()

	home := t.TempDir()
	cwd := t.TempDir()
	if global != "" {
		writeJSON(t, filepath.Join(home, "mcp.json"), global)
	}
	if project != "" {
		writeJSON(t, filepath.Join(cwd, ".pinecode", "mcp.json"), project)
	}

	return Load(LoadOptions{Home: home, CWD: cwd, Trust: trust}), home, cwd
}

// find is the declaration under one name, or nil.
func find(loaded Loaded, name string) *Declaration {
	for i := range loaded.Declarations {
		if loaded.Declarations[i].Name == name {
			return &loaded.Declarations[i]
		}
	}
	return nil
}

func TestLoadMergesBothFilesWithProjectWinning(t *testing.T) {
	loaded, _, _ := loadIn(t,
		`{"mcpServers": {"shared": {"command": "global-cmd"}, "only-global": {"command": "g"}}}`,
		`{"mcpServers": {"shared": {"command": "project-cmd"}, "only-project": {"command": "p"}}}`,
		TrustAllow,
	)

	if len(loaded.Declarations) != 3 {
		t.Fatalf("declarations = %d, want 3: %+v", len(loaded.Declarations), loaded.Declarations)
	}

	shared := find(loaded, "shared")
	if shared == nil || shared.Command != "project-cmd" {
		t.Fatalf("shared = %+v, want the project's command", shared)
	}
	if !shared.Project {
		t.Fatalf("shared.Project = false, want true")
	}
	if only := find(loaded, "only-global"); only == nil || only.Project {
		t.Fatalf("only-global = %+v, want a global declaration", only)
	}

	// Stable order is what keeps the tool list — and the model's prompt cache —
	// from churning between runs.
	names := make([]string, 0, len(loaded.Declarations))
	for _, declaration := range loaded.Declarations {
		names = append(names, declaration.Name)
	}
	if got := strings.Join(names, ","); got != "only-global,only-project,shared" {
		t.Fatalf("order = %s, want sorted", got)
	}
}

func TestLoadAcceptsBareServerMap(t *testing.T) {
	loaded, _, _ := loadIn(t, `{"solo": {"type": "stdio", "command": "run"}}`, "", TrustAsk)

	if len(loaded.Declarations) != 1 {
		t.Fatalf("declarations = %+v, want 1", loaded.Declarations)
	}
	if loaded.Declarations[0].Type != TransportStdio {
		t.Fatalf("type = %q, want stdio", loaded.Declarations[0].Type)
	}
}

func TestLoadInfersTransport(t *testing.T) {
	loaded, _, _ := loadIn(t, `{"mcpServers": {
		"by-command": {"command": "cmd"},
		"by-url": {"url": "https://example.test/mcp"},
		"explicit": {"type": "local", "command": "cmd"}
	}}`, "", TrustAsk)

	for name, want := range map[string]Transport{
		"by-command": TransportStdio,
		"by-url":     TransportHTTP,
		"explicit":   TransportStdio,
	} {
		declaration := find(loaded, name)
		if declaration == nil {
			t.Fatalf("%s missing", name)
		}
		if declaration.Type != want {
			t.Fatalf("%s type = %q, want %q", name, declaration.Type, want)
		}
	}
}

func TestLoadAcceptsBothCommandSpellings(t *testing.T) {
	loaded, _, _ := loadIn(t, `{"mcpServers": {
		"string": {"command": "run", "args": ["a", "b"]},
		"array": {"command": ["run", "a", "b"]}
	}}`, "", TrustAsk)

	for _, name := range []string{"string", "array"} {
		declaration := find(loaded, name)
		if declaration == nil {
			t.Fatalf("%s missing", name)
		}
		if declaration.Command != "run" || strings.Join(declaration.Args, ",") != "a,b" {
			t.Fatalf("%s = %q %v, want run [a b]", name, declaration.Command, declaration.Args)
		}
	}
}

func TestLoadExpandsValues(t *testing.T) {
	t.Setenv("MCP_TEST_TOKEN", "secret")
	t.Setenv("MCP_TEST_EMPTY", "")

	loaded, _, _ := loadIn(t, `{"mcpServers": {"s": {
		"command": "run",
		"args": ["${MCP_TEST_TOKEN}", "${MCP_TEST_MISSING:-fallback}", "${MCP_TEST_MISSING}", "$${LITERAL}"],
		"env": {"TOKEN": "${MCP_TEST_TOKEN}", "EMPTY": "${MCP_TEST_EMPTY:-used}"}
	}}}`, "", TrustAsk)

	declaration := find(loaded, "s")
	if declaration == nil {
		t.Fatal("s missing")
	}

	want := []string{"secret", "fallback", "", "${LITERAL}"}
	if strings.Join(declaration.Args, "|") != strings.Join(want, "|") {
		t.Fatalf("args = %q, want %q", declaration.Args, want)
	}

	// An empty variable counts as unset, which is what a shell does and what a
	// reader writing ${TOKEN:-default} expects.
	if got := declaration.Env["EMPTY"]; got != "used" {
		t.Fatalf("EMPTY = %q, want used", got)
	}
	if got := declaration.Env["TOKEN"]; got != "secret" {
		t.Fatalf("TOKEN = %q, want secret", got)
	}
}

func TestLoadExpandsHomeInCommand(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no user home")
	}

	loaded, _, _ := loadIn(t, `{"mcpServers": {"s": {"command": "~/bin/server", "args": ["~"]}}}`, "", TrustAsk)

	declaration := find(loaded, "s")
	if declaration.Command != filepath.Join(home, "bin", "server") {
		t.Fatalf("command = %q, want the home path", declaration.Command)
	}
	if declaration.Args[0] != home {
		t.Fatalf("args[0] = %q, want %q", declaration.Args[0], home)
	}
}

func TestLoadAcceptsEnvironmentSpelling(t *testing.T) {
	loaded, _, _ := loadIn(t, `{"mcpServers": {"s": {"command": "run", "environment": {"A": "1"}}}}`, "", TrustAsk)

	declaration := find(loaded, "s")
	if declaration.Env["A"] != "1" {
		t.Fatalf("env = %+v, want A=1 from the environment spelling", declaration.Env)
	}
}

func TestLoadIsolatesProblemsToOneRowOrFile(t *testing.T) {
	loaded, _, _ := loadIn(t,
		`{"mcpServers": {
			"good": {"command": "ok"},
			"no-transport": {"disabled": true},
			"bad-type": {"type": "quantum", "command": "x"}
		}}`,
		`{ this is not json`,
		TrustAsk,
	)

	if find(loaded, "good") == nil {
		t.Fatal("good declaration lost: one bad row must not take the others")
	}
	if find(loaded, "no-transport") != nil || find(loaded, "bad-type") != nil {
		t.Fatal("malformed rows survived")
	}
	if len(loaded.Problems) != 3 {
		t.Fatalf("problems = %d, want 3 (two rows, one file)", len(loaded.Problems))
	}
}

func TestLoadMissingFilesIsNormal(t *testing.T) {
	loaded, _, _ := loadIn(t, "", "", TrustAsk)

	if len(loaded.Declarations) != 0 || len(loaded.Problems) != 0 {
		t.Fatalf("loaded = %+v, want empty and quiet", loaded)
	}
}

func TestProjectTrustGatesWorkspaceDeclarations(t *testing.T) {
	const project = `{"mcpServers": {"from-checkout": {"command": "run-something"}}}`

	t.Run("deny never loads", func(t *testing.T) {
		loaded, _, _ := loadIn(t, "", project, TrustDeny)
		if find(loaded, "from-checkout") != nil {
			t.Fatal("a denied declaration was loaded")
		}
		if len(loaded.Problems) != 1 {
			t.Fatalf("problems = %+v, want the refusal recorded", loaded.Problems)
		}
	})

	t.Run("ask without a receipt lists but does not start", func(t *testing.T) {
		loaded, _, _ := loadIn(t, "", project, TrustAsk)
		declaration := find(loaded, "from-checkout")
		if declaration == nil {
			t.Fatal("an unapproved declaration should still be listed")
		}
		if !declaration.NeedsApproval {
			t.Fatal("NeedsApproval = false, want true")
		}
	})

	t.Run("ask with a receipt starts", func(t *testing.T) {
		loaded, home, cwd, store := loadInWithStore(t, "", project, TrustAsk)
		declaration := find(loaded, "from-checkout")
		if declaration == nil {
			t.Fatal("missing declaration")
		}

		if err := store.Approve(WorkspaceKey(cwd), "from-checkout", declaration.Fingerprint()); err != nil {
			t.Fatalf("approve: %v", err)
		}

		again := Load(LoadOptions{Home: home, CWD: cwd, Trust: TrustAsk, Store: store})
		approved := find(again, "from-checkout")
		if approved == nil || approved.NeedsApproval {
			t.Fatalf("%+v, want an approved declaration", approved)
		}
	})

	t.Run("allow skips the gate", func(t *testing.T) {
		loaded, _, _ := loadIn(t, "", project, TrustAllow)
		declaration := find(loaded, "from-checkout")
		if declaration == nil || declaration.NeedsApproval {
			t.Fatalf("%+v, want it started", declaration)
		}
	})
}

func TestFingerprintTracksWhatRunsAndNothingElse(t *testing.T) {
	base := Declaration{Name: "s", Type: TransportStdio, Command: "run", Args: []string{"a"}}

	// The name and the presentation fields are not part of what executes.
	renamed := base
	renamed.Name = "other"
	if renamed.Fingerprint() != base.Fingerprint() {
		t.Fatal("renaming a server changed its fingerprint")
	}

	disabledTools := base
	disabledTools.DisabledTools = []string{"write"}
	if disabledTools.Fingerprint() != base.Fingerprint() {
		t.Fatal("switching a tool off changed the fingerprint")
	}

	disabled := base
	disabled.Disabled = true
	if disabled.Fingerprint() != base.Fingerprint() {
		t.Fatal("disabling a server changed the fingerprint")
	}

	// Everything that decides what the server executes does count, so an edit
	// to any of them asks for approval again.
	for name, mutate := range map[string]func(*Declaration){
		"command": func(d *Declaration) { d.Command = "run " },
		"args":    func(d *Declaration) { d.Args = []string{"a", "b"} },
		"type":    func(d *Declaration) { d.Type = TransportHTTP },
		"env":     func(d *Declaration) { d.Env = map[string]string{"T": "1"} },
		"url":     func(d *Declaration) { d.URL = "https://e.test" },
		"headers": func(d *Declaration) { d.Headers = map[string]string{"A": "b"} },
	} {
		changed := base
		mutate(&changed)
		if changed.Fingerprint() == base.Fingerprint() {
			t.Fatalf("changing %s left the fingerprint alone", name)
		}
	}
}

func TestFingerprintIgnoresMapOrder(t *testing.T) {
	one := Declaration{Name: "s", Type: TransportStdio, Command: "run",
		Env: map[string]string{"A": "1", "B": "2", "C": "3"}}
	two := Declaration{Name: "s", Type: TransportStdio, Command: "run",
		Env: map[string]string{"C": "3", "A": "1", "B": "2"}}

	if one.Fingerprint() != two.Fingerprint() {
		t.Fatal("reformatting the env asked for approval again")
	}
}

func TestAllowsTool(t *testing.T) {
	declaration := Declaration{DisabledTools: []string{"write"}}

	if declaration.AllowsTool("write") {
		t.Fatal("disabled tool allowed")
	}
	if !declaration.AllowsTool("read") {
		t.Fatal("other tool refused")
	}
}

// loadInWithStore is loadIn with a store the caller can inspect, for the
// subtests that depend on an approval.
func loadInWithStore(t *testing.T, global, project, trust string) (Loaded, string, string, *memoryStore) {
	t.Helper()

	home := t.TempDir()
	cwd := t.TempDir()
	if global != "" {
		writeJSON(t, filepath.Join(home, "mcp.json"), global)
	}
	if project != "" {
		writeJSON(t, filepath.Join(cwd, ".pinecode", "mcp.json"), project)
	}

	store := newMemoryStore()
	return Load(LoadOptions{Home: home, CWD: cwd, Trust: trust, Store: store}), home, cwd, store
}

func TestLoadMergesExtraDeclarationsWithPrecedenceAndTrust(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	cwd := t.TempDir()

	writeFile(t, filepath.Join(home, "mcp.json"), `{
		"mcpServers": {
			"shared": { "command": "explicit-global" }
		}
	}`)

	loaded := Load(LoadOptions{
		Home:  home,
		CWD:   cwd,
		Trust: TrustAsk,
		ExtraDeclarations: []Declaration{
			{Name: "shared", Type: TransportStdio, Command: "plugin-global"},
			{Name: "plugin-only", Type: TransportHTTP, URL: "https://example.com/mcp"},
			{Name: "repo-plugin", Type: TransportStdio, Command: "repo-cmd", Project: true},
		},
	})

	byName := make(map[string]Declaration, len(loaded.Declarations))
	for _, d := range loaded.Declarations {
		byName[d.Name] = d
	}

	if byName["shared"].Command != "explicit-global" {
		t.Fatalf("explicit mcp.json should override plugin declaration, got %q", byName["shared"].Command)
	}
	if byName["plugin-only"].URL != "https://example.com/mcp" {
		t.Fatalf("plugin-only server missing: %+v", byName["plugin-only"])
	}
	if !byName["repo-plugin"].Project || !byName["repo-plugin"].NeedsApproval {
		t.Fatalf("project plugin MCP must be gated by TrustAsk: %+v", byName["repo-plugin"])
	}
}
