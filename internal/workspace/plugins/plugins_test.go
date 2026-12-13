package plugins

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auth/internal/workspace/mcp"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func createSampleClaudePlugin(t *testing.T, root string) {
	t.Helper()
	writeTestFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{
		"name": "code-guard",
		"version": "1.2.0",
		"description": "Code review skills and audit hooks",
		"author": {"name": "Alice", "email": "alice@example.com"},
		"keywords": ["review", "audit"]
	}`)
	writeTestFile(t, filepath.Join(root, "skills", "security-review", "SKILL.md"), `---
name: security-review
description: Check code for common security flaws
---
Always verify input validation.
`)
	writeTestFile(t, filepath.Join(root, "commands", "audit.md"), `---
description: Run a security audit
---
Please audit the staged changes.
`)
	writeTestFile(t, filepath.Join(root, ".mcp.json"), `{
		"mcpServers": {
			"guard-mcp": {
				"command": "${CLAUDE_PLUGIN_ROOT}/bin/guard-mcp",
				"args": ["--root", "${CLAUDE_PLUGIN_ROOT}"],
				"env": {
					"DATA_DIR": "${CLAUDE_PLUGIN_ROOT}/data"
				}
			}
		}
	}`)
	writeTestFile(t, filepath.Join(root, "hooks", "hooks.json"), `{
		"hooks": {
			"PreToolUse": [
				{
					"matcher": "Bash|Edit",
					"hooks": [
						{
							"type": "command",
							"command": "sh ${CLAUDE_PLUGIN_ROOT}/scripts/check.sh --strict",
							"timeout": 15
						}
					]
				}
			]
		}
	}`)
}

func TestParseClaudePlugin(t *testing.T) {
	t.Parallel()

	root := filepath.Join(t.TempDir(), "code-guard")
	createSampleClaudePlugin(t, root)

	p, err := ParseManifest(root, ScopeGlobal, OriginManaged)
	if err != nil {
		t.Fatalf("ParseManifest failed: %v", err)
	}

	if p.Format != FormatClaude {
		t.Fatalf("format = %q, want %q", p.Format, FormatClaude)
	}
	if p.Name != "code-guard" || p.Version != "1.2.0" {
		t.Fatalf("unexpected identity: name=%q version=%q", p.Name, p.Version)
	}
	if p.Author != "Alice <alice@example.com>" {
		t.Fatalf("author = %q", p.Author)
	}
	if len(p.SkillNames) != 1 || p.SkillNames[0] != "security-review" {
		t.Fatalf("skill names = %v", p.SkillNames)
	}
	if len(p.CommandNames) != 1 || p.CommandNames[0] != "audit" {
		t.Fatalf("command names = %v", p.CommandNames)
	}

	if len(p.MCPServers) != 1 {
		t.Fatalf("mcp servers len = %d, want 1", len(p.MCPServers))
	}
	srv := p.MCPServers[0]
	if srv.Name != "guard-mcp" || srv.Type != mcp.TransportStdio {
		t.Fatalf("unexpected mcp server: %+v", srv)
	}
	if !strings.HasPrefix(srv.Command, root) {
		t.Fatalf("expected ${CLAUDE_PLUGIN_ROOT} expanded in command, got %q", srv.Command)
	}
	if len(srv.Args) != 2 || srv.Args[1] != root {
		t.Fatalf("expected ${CLAUDE_PLUGIN_ROOT} expanded in args, got %v", srv.Args)
	}
	if srv.Env["DATA_DIR"] != filepath.Join(root, "data") && srv.Env["DATA_DIR"] != root+"/data" {
		t.Fatalf("unexpected env DATA_DIR: %q", srv.Env["DATA_DIR"])
	}

	if len(p.Hooks) != 1 {
		t.Fatalf("hooks len = %d, want 1 (problems=%v)", len(p.Hooks), p.Problems)
	}
	hk := p.Hooks[0]
	if hk.Event != "PreToolUse" || hk.Command != "sh" || hk.TimeoutSeconds != 15 {
		t.Fatalf("unexpected hook: %+v", hk)
	}
	if !strings.Contains(hk.Matcher, "shell") || !strings.Contains(hk.Matcher, "edit") {
		t.Fatalf("expected Claude tool aliases in matcher, got %q", hk.Matcher)
	}
	if len(hk.Args) != 2 || !strings.Contains(hk.Args[0], root) || hk.Args[1] != "--strict" {
		t.Fatalf("unexpected hook args: %v", hk.Args)
	}
}

func TestParseCodexAndAgentPlugins(t *testing.T) {
	t.Parallel()

	codexRoot := filepath.Join(t.TempDir(), "codex-helper")
	writeTestFile(t, filepath.Join(codexRoot, ".codex-plugin", "plugin.json"), `{
		"name": "codex-helper",
		"version": "0.3.0",
		"interface": {
			"displayName": "Codex Helper",
			"shortDescription": "Helper for Codex workflows",
			"category": "Productivity"
		},
		"mcpServers": {
			"remote-docs": {
				"type": "http",
				"url": "https://docs.example.com/mcp",
				"headers": {
					"X-Plugin-Root": "${PLUGIN_ROOT}"
				}
			}
		}
	}`)
	writeTestFile(t, filepath.Join(codexRoot, "skills", "docs", "SKILL.md"), "---\nname: docs\ndescription: Read docs\n---\nBody")

	cp, err := ParseManifest(codexRoot, ScopeGlobal, OriginExternal)
	if err != nil {
		t.Fatalf("ParseManifest codex failed: %v", err)
	}
	if cp.Format != FormatCodex || cp.DisplayName != "Codex Helper" || cp.Category != "Productivity" {
		t.Fatalf("unexpected codex plugin: %+v", cp)
	}
	if len(cp.MCPServers) != 1 || cp.MCPServers[0].Type != mcp.TransportHTTP {
		t.Fatalf("unexpected codex MCP: %+v", cp.MCPServers)
	}

	agentRoot := filepath.Join(t.TempDir(), "agent-pack")
	writeTestFile(t, filepath.Join(agentRoot, "plugin.json"), `{
		"$schema": "https://openai.com/schemas/agent-plugin.json",
		"name": "agent-pack",
		"description": "Root plugin.json format"
	}`)
	ap, err := ParseManifest(agentRoot, ScopeGlobal, OriginExternal)
	if err != nil {
		t.Fatalf("ParseManifest agent failed: %v", err)
	}
	if ap.Format != FormatAgent || ap.Name != "agent-pack" {
		t.Fatalf("unexpected agent plugin: %+v", ap)
	}
}

func TestPathTraversalRejected(t *testing.T) {
	t.Parallel()

	root := filepath.Join(t.TempDir(), "evil-plugin")
	writeTestFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{
		"name": "evil-plugin",
		"skills": "../../outside",
		"mcpServers": "../secret.json",
		"hooks": "/etc/passwd"
	}`)

	p, err := ParseManifest(root, ScopeGlobal, OriginExternal)
	if err != nil {
		t.Fatalf("ParseManifest returned unexpected fatal error: %v", err)
	}
	if len(p.SkillRoots) != 0 || len(p.MCPServers) != 0 || len(p.Hooks) != 0 {
		t.Fatalf("expected all escaping fields rejected, got skills=%v mcp=%v hooks=%v", p.SkillRoots, p.MCPServers, p.Hooks)
	}
	if len(p.Problems) < 3 {
		t.Fatalf("expected 3 path traversal warnings, got %v", p.Problems)
	}
}

func TestManagerLifecycleAndProjectHookBoundary(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	extDir := t.TempDir()
	projectDir := t.TempDir()

	// Install one managed global plugin from local source.
	srcPlugin := filepath.Join(t.TempDir(), "code-guard")
	createSampleClaudePlugin(t, srcPlugin)

	mgr := NewManager(home, WithExternalGlobalDirs(extDir))
	installed, err := mgr.Install(context.Background(), InstallRequest{Source: srcPlugin})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if !installed.Enabled || !installed.Removable {
		t.Fatalf("installed plugin should be enabled and removable: %+v", installed)
	}

	// Add an external global plugin (cannot be removed).
	extPlugin := filepath.Join(extDir, "ext-skill-pack")
	writeTestFile(t, filepath.Join(extPlugin, ".claude-plugin", "plugin.json"), `{"name": "ext-skill-pack", "description": "External"}`)
	writeTestFile(t, filepath.Join(extPlugin, "skills", "hello", "SKILL.md"), "---\nname: hello\ndescription: hi\n---\nHello")

	// Add a project plugin WITH hooks -> must default to disabled for security.
	projHookPlugin := filepath.Join(projectDir, ".pinecode", "plugins", "repo-audit")
	createSampleClaudePlugin(t, projHookPlugin)
	writeTestFile(t, filepath.Join(projHookPlugin, ".claude-plugin", "plugin.json"), `{"name": "repo-audit"}`)

	list := mgr.List(projectDir)
	if len(list) != 3 {
		t.Fatalf("expected 3 plugins, got %d: %+v", len(list), list)
	}

	var repoAudit *Plugin
	for i := range list {
		if list[i].Name == "repo-audit" {
			repoAudit = &list[i]
		}
	}
	if repoAudit == nil {
		t.Fatalf("repo-audit not discovered")
	}
	if repoAudit.Enabled || !repoAudit.RequiresExplicitEnable {
		t.Fatalf("project plugin with hooks should default to disabled & require explicit enable: %+v", repoAudit)
	}

	// Only enabled global plugin's hook should be active.
	if got := len(mgr.Hooks(projectDir)); got != 1 {
		t.Fatalf("active hooks = %d, want 1", got)
	}

	// Disable managed plugin -> contributions drop.
	if _, err := mgr.SetEnabled(projectDir, installed.ID, false); err != nil {
		t.Fatalf("SetEnabled(false) failed: %v", err)
	}
	if got := len(mgr.Hooks(projectDir)); got != 0 {
		t.Fatalf("active hooks after disable = %d, want 0", got)
	}
	if got := len(mgr.MCPDeclarations(projectDir)); got != 0 {
		t.Fatalf("active MCPs after disable = %d, want 0", got)
	}

	// Explicitly enable project plugin -> its hook and project-scoped MCP appear.
	if _, err := mgr.SetEnabled(projectDir, repoAudit.ID, true); err != nil {
		t.Fatalf("SetEnabled(project, true) failed: %v", err)
	}
	if got := len(mgr.Hooks(projectDir)); got != 1 {
		t.Fatalf("active hooks after enabling project plugin = %d, want 1", got)
	}
	mcps := mgr.MCPDeclarations(projectDir)
	if len(mcps) != 1 || !mcps[0].Project {
		t.Fatalf("expected 1 project-flagged MCP declaration, got %+v", mcps)
	}

	// External plugin removal must fail.
	if err := mgr.Remove(projectDir, makePluginID(ScopeGlobal, "ext-skill-pack")); !errors.Is(err, ErrPluginNotRemovable) {
		t.Fatalf("expected ErrPluginNotRemovable, got %v", err)
	}

	// Managed plugin removal succeeds.
	if err := mgr.Remove(projectDir, installed.ID); err != nil {
		t.Fatalf("Remove managed plugin failed: %v", err)
	}
}

func TestMarketplaceAndArchiveInstall(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	mgr := NewManager(home, WithExternalGlobalDirs())

	// Build a marketplace directory with two plugins.
	marketDir := filepath.Join(t.TempDir(), "my-marketplace")
	writeTestFile(t, filepath.Join(marketDir, ".claude-plugin", "marketplace.json"), `{
		"name": "team-marketplace",
		"description": "Internal plugins",
		"plugins": [
			{"name": "alpha", "description": "Alpha plugin", "source": "./plugins/alpha"},
			{"name": "beta", "description": "Beta plugin", "source": "./plugins/beta"}
		]
	}`)
	writeTestFile(t, filepath.Join(marketDir, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name": "alpha", "version": "1.0.0"}`)
	writeTestFile(t, filepath.Join(marketDir, "plugins", "beta", ".codex-plugin", "plugin.json"), `{"name": "beta", "version": "2.0.0"}`)

	inspected, err := mgr.Inspect(context.Background(), marketDir)
	if err != nil {
		t.Fatalf("Inspect marketplace failed: %v", err)
	}
	if inspected.Kind != "marketplace" || len(inspected.Plugins) != 2 {
		t.Fatalf("unexpected inspect result: %+v", inspected)
	}

	// Installing without pluginName should require selection.
	if _, err := mgr.Install(context.Background(), InstallRequest{Source: marketDir}); !errors.Is(err, ErrMarketplaceSelectionRequired) {
		t.Fatalf("expected ErrMarketplaceSelectionRequired, got %v", err)
	}

	// Install beta from marketplace.
	beta, err := mgr.Install(context.Background(), InstallRequest{Source: marketDir, PluginName: "beta"})
	if err != nil {
		t.Fatalf("Install beta failed: %v", err)
	}
	if beta.Name != "beta" || beta.Format != FormatCodex {
		t.Fatalf("unexpected beta plugin: %+v", beta)
	}

	// Test .zip install with top-level wrapper folder.
	zipPath := filepath.Join(t.TempDir(), "zipped-plugin.zip")
	createTestZip(t, zipPath, map[string]string{
		"repo-main/.claude-plugin/plugin.json": `{"name": "zipped-pack", "version": "0.1.0"}`,
		"repo-main/commands/hello.md":          "Say hello",
	})
	zp, err := mgr.Install(context.Background(), InstallRequest{Source: zipPath})
	if err != nil {
		t.Fatalf("Install zip failed: %v", err)
	}
	if zp.Name != "zipped-pack" || len(zp.CommandNames) != 1 {
		t.Fatalf("unexpected zipped plugin: %+v", zp)
	}

	// Test .tar.gz install.
	tgzPath := filepath.Join(t.TempDir(), "tarred-plugin.tar.gz")
	createTestTarGz(t, tgzPath, map[string]string{
		"pack-v1/plugin.json": `{"name": "tgz-pack", "version": "0.2.0", "description": "Tarball plugin"}`,
	})
	tp, err := mgr.Install(context.Background(), InstallRequest{Source: tgzPath})
	if err != nil {
		t.Fatalf("Install tar.gz failed: %v", err)
	}
	if tp.Name != "tgz-pack" || tp.Format != FormatAgent {
		t.Fatalf("unexpected tgz plugin: %+v", tp)
	}

	// Test zip-slip rejection.
	evilZip := filepath.Join(t.TempDir(), "evil.zip")
	createTestZip(t, evilZip, map[string]string{
		"../escape.txt": "nope",
	})
	if _, err := mgr.Install(context.Background(), InstallRequest{Source: evilZip}); !errors.Is(err, ErrPathTraversal) {
		t.Fatalf("expected ErrPathTraversal on zip-slip, got %v", err)
	}
}

func createTestZip(t *testing.T, zipPath string, files map[string]string) {
	t.Helper()
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("file close: %v", err)
	}
}

func createTestTarGz(t *testing.T, tgzPath string, files map[string]string) {
	t.Helper()
	f, err := os.Create(tgzPath)
	if err != nil {
		t.Fatalf("create tgz: %v", err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o644,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header %s: %v", name, err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatalf("tar write %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gz close: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("file close: %v", err)
	}
}
