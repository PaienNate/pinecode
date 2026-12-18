package plugins

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PaienNate/pineagent/skills"

	"auth/internal/core/hooks"
	"auth/internal/host/agentconfig"
	"auth/internal/workspace/mcp"
)

const (
	stateFileName    = "plugins-state.json"
	managedDirName   = "plugins"
	maxInstallBytes  = 50 << 20 // 50 MiB cap per plugin install
	maxInstallFiles  = 2000
	gitCloneTimeout  = 60 * time.Second
	maxArchiveSingle = 20 << 20 // 20 MiB cap per file inside archive
)

var (
	// ErrPluginNotFound reports an unknown plugin ID.
	ErrPluginNotFound = errors.New("plugin not found")
	// ErrPluginAlreadyExists reports a managed plugin name collision without Overwrite.
	ErrPluginAlreadyExists = errors.New("plugin already installed")
	// ErrPluginNotRemovable reports an attempt to uninstall an external plugin.
	ErrPluginNotRemovable = errors.New("external plugins cannot be uninstalled by PineCode")
	// ErrMarketplaceSelectionRequired reports a multi-plugin marketplace install without PluginName.
	ErrMarketplaceSelectionRequired = errors.New("source is a marketplace catalog; specify pluginName to install")
)

// Option customizes a Manager.
type Option func(*Manager)

// WithExternalGlobalDirs overrides the default external global plugin search roots
// (~/.claude/plugins, ~/.codex/plugins, ~/.agents/plugins). Passing no dirs disables
// external global discovery (useful for isolated tests).
func WithExternalGlobalDirs(dirs ...string) Option {
	return func(m *Manager) {
		m.externalGlobalDirs = append([]string(nil), dirs...)
		m.customExternalDirs = true
	}
}

type pluginStateFile struct {
	Version int                         `json:"version"`
	Plugins map[string]pluginStateEntry `json:"plugins"`
}

type pluginStateEntry struct {
	Enabled bool `json:"enabled"`
}

// Manager discovers, installs, toggles, and aggregates Agent Capability Plugins.
type Manager struct {
	mu                 sync.RWMutex
	home               string
	externalGlobalDirs []string
	customExternalDirs bool
}

// NewManager creates a Manager rooted at home (defaults to agentconfig.Home()).
func NewManager(home string, opts ...Option) *Manager {
	if strings.TrimSpace(home) == "" {
		home = agentconfig.Home()
	}
	m := &Manager{home: home}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	if !m.customExternalDirs {
		m.externalGlobalDirs = defaultExternalGlobalDirs()
	}
	return m
}

func defaultExternalGlobalDirs() []string {
	userHome, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(userHome) == "" {
		return nil
	}
	return []string{
		filepath.Join(userHome, ".claude", "plugins"),
		filepath.Join(userHome, ".codex", "plugins"),
		filepath.Join(userHome, ".agents", "plugins"),
	}
}

// ManagedDir returns <home>/plugins where PineCode installs managed plugins.
func (m *Manager) ManagedDir() string {
	return filepath.Join(m.home, managedDirName)
}

func (m *Manager) statePath() string {
	return filepath.Join(m.home, stateFileName)
}

func (m *Manager) readStateLocked() map[string]pluginStateEntry {
	data, err := os.ReadFile(m.statePath())
	if err != nil {
		return map[string]pluginStateEntry{}
	}
	var sf pluginStateFile
	if err := json.Unmarshal(data, &sf); err != nil || sf.Plugins == nil {
		return map[string]pluginStateEntry{}
	}
	return sf.Plugins
}

func (m *Manager) writeStateLocked(states map[string]pluginStateEntry) error {
	if err := os.MkdirAll(m.home, 0o750); err != nil {
		return fmt.Errorf("create plugin home dir: %w", err)
	}
	payload, err := json.MarshalIndent(pluginStateFile{
		Version: 1,
		Plugins: states,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode plugin state: %w", err)
	}
	payload = append(payload, '\n')

	target := m.statePath()
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return fmt.Errorf("write plugin state temp file: %w", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit plugin state file: %w", err)
	}
	return nil
}

// List returns all discovered global and project plugins with effective enablement.
func (m *Manager) List(cwd string) []Plugin {
	m.mu.RLock()
	states := m.readStateLocked()
	externalDirs := append([]string(nil), m.externalGlobalDirs...)
	managedDir := m.ManagedDir()
	m.mu.RUnlock()

	type key struct {
		scope Scope
		name  string
	}
	byKey := make(map[key]Plugin)

	add := func(p *Plugin, overwrite bool) {
		if p == nil {
			return
		}
		k := key{scope: p.Scope, name: p.Name}
		if _, exists := byKey[k]; exists && !overwrite {
			return
		}
		byKey[k] = *p
	}

	// 1. External global plugins (lower priority than managed global).
	for _, dir := range externalDirs {
		for _, p := range scanPluginContainer(dir, ScopeGlobal, OriginExternal) {
			add(p, false)
		}
	}

	// 2. Managed global plugins (<home>/plugins/*) win over external global of same name.
	for _, p := range scanPluginContainer(managedDir, ScopeGlobal, OriginManaged) {
		add(p, true)
	}

	// 3. Project plugins (workspace-local).
	if trimmedCWD := strings.TrimSpace(cwd); trimmedCWD != "" {
		if absCWD, err := filepath.Abs(trimmedCWD); err == nil {
			// Single-plugin repository check (.claude-plugin or .codex-plugin at repo root).
			if _, format, ok := DetectManifest(absCWD); ok && (format == FormatClaude || format == FormatCodex) {
				if p, err := ParseManifest(absCWD, ScopeProject, OriginExternal); err == nil {
					add(p, false)
				}
			}
			projectContainers := []string{
				filepath.Join(absCWD, ".claude", "plugins"),
				filepath.Join(absCWD, ".codex", "plugins"),
				filepath.Join(absCWD, ".pinecode", "plugins"),
			}
			for _, dir := range projectContainers {
				for _, p := range scanPluginContainer(dir, ScopeProject, OriginExternal) {
					add(p, true)
				}
			}
		}
	}

	out := make([]Plugin, 0, len(byKey))
	for _, p := range byKey {
		if st, ok := states[p.ID]; ok {
			p.Enabled = st.Enabled
		} else if p.Scope == ScopeProject && len(p.Hooks) > 0 {
			// Security boundary: project plugins declaring executable hooks stay off
			// until explicitly enabled by the user.
			p.Enabled = false
			p.RequiresExplicitEnable = true
		} else {
			p.Enabled = true
		}
		out = append(out, p)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Scope != out[j].Scope {
			return out[i].Scope == ScopeGlobal
		}
		return out[i].Name < out[j].Name
	})

	return out
}

func scanPluginContainer(container string, scope Scope, origin Origin) []*Plugin {
	entries, err := os.ReadDir(container)
	if err != nil {
		return nil
	}
	var out []*Plugin
	for _, entry := range entries {
		if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		child := filepath.Join(container, entry.Name())
		info, statErr := os.Stat(child)
		if statErr != nil || !info.IsDir() {
			continue
		}
		if _, _, ok := DetectManifest(child); ok {
			if p, parseErr := ParseManifest(child, scope, origin); parseErr == nil {
				out = append(out, p)
			}
			continue
		}
		// If the child is a marketplace directory (e.g., cloned marketplace inside plugins/),
		// discover its local relative plugin entries safely.
		if _, ok := DetectMarketplace(child); ok {
			if market, mErr := ParseMarketplace(child); mErr == nil {
				for _, mp := range market.Plugins {
					if mp.Source == "" || isRemoteSource(mp.Source) {
						continue
					}
					targetDir, pathErr := safeJoinUnderRoot(child, mp.Source)
					if pathErr != nil {
						continue
					}
					if p, parseErr := ParseManifest(targetDir, scope, OriginExternal); parseErr == nil {
						out = append(out, p)
					}
				}
			}
		}
	}
	return out
}

// SkillRoots returns skill directories contributed by all enabled plugins.
func (m *Manager) SkillRoots(cwd string) []skills.Root {
	list := m.List(cwd)
	var out []skills.Root
	for _, p := range list {
		if !p.Enabled || len(p.SkillRoots) == 0 {
			continue
		}
		scope := skills.ScopeGlobal
		if p.Scope == ScopeProject {
			scope = skills.ScopeProject
		}
		for _, dir := range p.SkillRoots {
			out = append(out, skills.Root{Dir: dir, Scope: scope})
		}
	}
	return out
}

// CommandRoots returns slash command directories contributed by all enabled plugins.
func (m *Manager) CommandRoots(cwd string) []skills.Root {
	list := m.List(cwd)
	var out []skills.Root
	for _, p := range list {
		if !p.Enabled || len(p.CommandRoots) == 0 {
			continue
		}
		scope := skills.ScopeGlobal
		if p.Scope == ScopeProject {
			scope = skills.ScopeProject
		}
		for _, dir := range p.CommandRoots {
			out = append(out, skills.Root{Dir: dir, Scope: scope})
		}
	}
	return out
}

// MCPDeclarations returns MCP server declarations contributed by all enabled plugins.
func (m *Manager) MCPDeclarations(cwd string) []mcp.Declaration {
	list := m.List(cwd)
	var out []mcp.Declaration
	for _, p := range list {
		if !p.Enabled || len(p.MCPServers) == 0 {
			continue
		}
		out = append(out, p.MCPServers...)
	}
	return out
}

// Hooks returns lifecycle hooks contributed by all enabled plugins.
func (m *Manager) Hooks(cwd string) []hooks.Config {
	list := m.List(cwd)
	var out []hooks.Config
	for _, p := range list {
		if !p.Enabled || len(p.Hooks) == 0 {
			continue
		}
		out = append(out, p.Hooks...)
	}
	return out
}

// SetEnabled persists an enabled/disabled state override for pluginID.
func (m *Manager) SetEnabled(cwd, pluginID string, enabled bool) (*Plugin, error) {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return nil, ErrPluginNotFound
	}

	// Verify the plugin exists before writing state.
	found := false
	for _, p := range m.List(cwd) {
		if p.ID == pluginID {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("%w: %s", ErrPluginNotFound, pluginID)
	}

	m.mu.Lock()
	states := m.readStateLocked()
	states[pluginID] = pluginStateEntry{Enabled: enabled}
	err := m.writeStateLocked(states)
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}

	for _, p := range m.List(cwd) {
		if p.ID == pluginID {
			cp := p
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrPluginNotFound, pluginID)
}

// Remove deletes a managed plugin from <home>/plugins and cleans up its state.
func (m *Manager) Remove(cwd, pluginID string) error {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return ErrPluginNotFound
	}

	var target *Plugin
	for _, p := range m.List(cwd) {
		if p.ID == pluginID {
			cp := p
			target = &cp
			break
		}
	}
	if target == nil {
		return fmt.Errorf("%w: %s", ErrPluginNotFound, pluginID)
	}
	if target.Origin != OriginManaged {
		return fmt.Errorf("%w: %s", ErrPluginNotRemovable, target.Name)
	}

	// Safety guard: ensure target.RootDir is strictly a child of ManagedDir().
	managedAbs, err := filepath.Abs(m.ManagedDir())
	if err != nil {
		return err
	}
	targetAbs, err := filepath.Abs(target.RootDir)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(managedAbs, targetAbs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: refuse to delete path outside managed plugins dir", ErrPathTraversal)
	}

	if err := os.RemoveAll(targetAbs); err != nil {
		return fmt.Errorf("remove plugin directory: %w", err)
	}

	m.mu.Lock()
	states := m.readStateLocked()
	delete(states, pluginID)
	err = m.writeStateLocked(states)
	m.mu.Unlock()
	return err
}

// Inspect inspects a local directory, archive, or Git URL without installing it.
func (m *Manager) Inspect(ctx context.Context, source string) (*InspectResult, error) {
	resolvedDir, cleanup, err := materializeSource(ctx, source)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	if _, _, ok := DetectManifest(resolvedDir); ok {
		parsed, parseErr := ParseManifest(resolvedDir, ScopeGlobal, OriginManaged)
		if parseErr != nil {
			return nil, parseErr
		}
		return &InspectResult{
			Source: source,
			Kind:   "plugin",
			Plugin: parsed,
		}, nil
	}

	if _, ok := DetectMarketplace(resolvedDir); ok {
		market, mErr := ParseMarketplace(resolvedDir)
		if mErr != nil {
			return nil, mErr
		}
		market.Source = source
		return market, nil
	}

	return nil, ErrNotAPlugin
}

// Install installs a plugin from a local directory, archive, Git URL, or
// marketplace catalog into <home>/plugins/<name>.
func (m *Manager) Install(ctx context.Context, req InstallRequest) (*Plugin, error) {
	resolvedDir, cleanup, err := materializeSource(ctx, req.Source)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	pluginSrcDir := resolvedDir
	var nestedCleanup func()
	defer func() {
		if nestedCleanup != nil {
			nestedCleanup()
		}
	}()

	if _, _, ok := DetectManifest(resolvedDir); !ok {
		if _, isMarket := DetectMarketplace(resolvedDir); isMarket {
			selectedDir, subCleanup, selErr := resolveMarketplaceInstallTarget(ctx, resolvedDir, req.PluginName)
			if selErr != nil {
				return nil, selErr
			}
			pluginSrcDir = selectedDir
			nestedCleanup = subCleanup
		} else {
			return nil, ErrNotAPlugin
		}
	}

	parsed, err := ParseManifest(pluginSrcDir, ScopeGlobal, OriginManaged)
	if err != nil {
		return nil, err
	}

	managedRoot := m.ManagedDir()
	if err := os.MkdirAll(managedRoot, 0o750); err != nil {
		return nil, fmt.Errorf("create managed plugins directory: %w", err)
	}

	destName := sanitizeIDSegment(parsed.Name)
	destDir, err := safeJoinUnderRoot(managedRoot, destName)
	if err != nil {
		return nil, err
	}

	if _, statErr := os.Stat(destDir); statErr == nil {
		if !req.Overwrite {
			return nil, fmt.Errorf("%w: %s", ErrPluginAlreadyExists, parsed.Name)
		}
	}

	// Copy into a temporary staging folder inside managedRoot, then swap cleanly.
	stageDir, err := os.MkdirTemp(managedRoot, ".install-*")
	if err != nil {
		return nil, fmt.Errorf("create install staging dir: %w", err)
	}
	stageRemoved := false
	defer func() {
		if !stageRemoved {
			_ = os.RemoveAll(stageDir)
		}
	}()

	if err := copyPluginTree(pluginSrcDir, stageDir); err != nil {
		return nil, fmt.Errorf("copy plugin files: %w", err)
	}

	// Re-validate after copy before committing.
	if _, err := ParseManifest(stageDir, ScopeGlobal, OriginManaged); err != nil {
		return nil, fmt.Errorf("validate staged plugin: %w", err)
	}

	if req.Overwrite {
		if err := os.RemoveAll(destDir); err != nil {
			return nil, fmt.Errorf("remove previous plugin version: %w", err)
		}
	}
	if err := os.Rename(stageDir, destDir); err != nil {
		return nil, fmt.Errorf("finalize plugin install: %w", err)
	}
	stageRemoved = true

	installed, err := ParseManifest(destDir, ScopeGlobal, OriginManaged)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	states := m.readStateLocked()
	states[installed.ID] = pluginStateEntry{Enabled: true}
	err = m.writeStateLocked(states)
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}

	installed.Enabled = true
	return installed, nil
}

func resolveMarketplaceInstallTarget(ctx context.Context, marketRoot, wantedName string) (string, func(), error) {
	market, err := ParseMarketplace(marketRoot)
	if err != nil {
		return "", nil, err
	}
	if len(market.Plugins) == 0 {
		return "", nil, fmt.Errorf("%w: marketplace catalog contains no plugins", ErrInvalidManifest)
	}

	wantedName = strings.TrimSpace(wantedName)
	var chosen *MarketplacePlugin
	if wantedName == "" {
		if len(market.Plugins) == 1 {
			chosen = &market.Plugins[0]
		} else {
			names := make([]string, 0, len(market.Plugins))
			for _, item := range market.Plugins {
				names = append(names, item.Name)
			}
			return "", nil, fmt.Errorf("%w (available: %s)", ErrMarketplaceSelectionRequired, strings.Join(names, ", "))
		}
	} else {
		for i := range market.Plugins {
			if market.Plugins[i].Name == wantedName {
				chosen = &market.Plugins[i]
				break
			}
		}
		if chosen == nil {
			return "", nil, fmt.Errorf("%w: %q not found in marketplace %q", ErrPluginNotFound, wantedName, market.MarketplaceName)
		}
	}

	if strings.TrimSpace(chosen.Source) == "" {
		return "", nil, fmt.Errorf("%w: marketplace entry %q has empty source", ErrInvalidManifest, chosen.Name)
	}

	if isRemoteSource(chosen.Source) {
		return materializeSource(ctx, chosen.Source)
	}

	targetDir, err := safeJoinUnderRoot(marketRoot, chosen.Source)
	if err != nil {
		return "", nil, err
	}
	return targetDir, func() {}, nil
}

func isRemoteSource(source string) bool {
	s := strings.TrimSpace(source)
	lower := strings.ToLower(s)
	return strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "ssh://") ||
		strings.HasPrefix(lower, "git://") ||
		strings.HasPrefix(lower, "git@") ||
		strings.HasPrefix(lower, "github:")
}

func normalizeGitURL(source string) string {
	s := strings.TrimSpace(source)
	if strings.HasPrefix(strings.ToLower(s), "github:") {
		repo := strings.TrimPrefix(s[len("github:"):], "/")
		repo = strings.TrimSuffix(repo, ".git")
		return "https://github.com/" + repo + ".git"
	}
	return s
}

func materializeSource(ctx context.Context, source string) (string, func(), error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return "", nil, errors.New("plugin source is required")
	}

	if isRemoteSource(source) {
		return cloneGitSource(ctx, normalizeGitURL(source))
	}

	expanded := expandUserHome(source)
	absPath, err := filepath.Abs(expanded)
	if err != nil {
		return "", nil, fmt.Errorf("resolve source path: %w", err)
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return "", nil, fmt.Errorf("stat plugin source: %w", err)
	}
	if info.IsDir() {
		return absPath, func() {}, nil
	}

	lower := strings.ToLower(absPath)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return extractZipSource(absPath)
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return extractTarGzSource(absPath)
	default:
		return "", nil, fmt.Errorf("unsupported plugin source %q (expected directory, .zip, .tar.gz/.tgz, or Git URL)", source)
	}
}

func expandUserHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func cloneGitSource(ctx context.Context, repoURL string) (string, func(), error) {
	tmpDir, err := os.MkdirTemp("", "pinecode-plugin-git-*")
	if err != nil {
		return "", nil, fmt.Errorf("create temp git staging dir: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }

	cloneCtx, cancel := context.WithTimeout(ctx, gitCloneTimeout)
	defer cancel()

	cmd := exec.CommandContext(cloneCtx, "git", "clone", "--depth", "1", "--single-branch", "--", repoURL, tmpDir) //nolint:gosec // user-initiated plugin git clone with -- separator
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	output, err := cmd.CombinedOutput()
	if err != nil {
		cleanup()
		msg := strings.TrimSpace(string(output))
		if msg != "" {
			return "", nil, fmt.Errorf("git clone failed: %s: %w", msg, err)
		}
		return "", nil, fmt.Errorf("git clone failed: %w", err)
	}

	return tmpDir, cleanup, nil
}

func extractZipSource(archivePath string) (string, func(), error) {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", nil, fmt.Errorf("open zip archive: %w", err)
	}
	defer func() { _ = reader.Close() }()

	tmpDir, err := os.MkdirTemp("", "pinecode-plugin-zip-*")
	if err != nil {
		return "", nil, fmt.Errorf("create temp extract dir: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }

	var totalBytes int64
	var fileCount int
	for _, f := range reader.File {
		fileCount++
		if fileCount > maxInstallFiles {
			cleanup()
			return "", nil, fmt.Errorf("archive exceeds max file count (%d)", maxInstallFiles)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		destPath, err := safeJoinUnderRoot(tmpDir, f.Name)
		if err != nil {
			cleanup()
			return "", nil, err
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(destPath, 0o750); err != nil {
				cleanup()
				return "", nil, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(destPath), 0o750); err != nil {
			cleanup()
			return "", nil, err
		}
		written, err := extractZipFile(f, destPath)
		if err != nil {
			cleanup()
			return "", nil, err
		}
		totalBytes += written
		if totalBytes > maxInstallBytes {
			cleanup()
			return "", nil, fmt.Errorf("archive exceeds max size (%d MiB)", maxInstallBytes>>20)
		}
	}

	return unwrapSingleTopDir(tmpDir), cleanup, nil
}

func extractZipFile(f *zip.File, destPath string) (int64, error) {
	src, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer func() { _ = src.Close() }()

	mode := f.Mode().Perm()
	if mode == 0 {
		mode = 0o644
	}
	dst, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode) //nolint:gosec // destPath validated via safeJoinUnderRoot
	if err != nil {
		return 0, err
	}
	defer func() { _ = dst.Close() }()

	n, err := io.Copy(dst, io.LimitReader(src, maxArchiveSingle+1))
	if err != nil {
		return 0, err
	}
	if n > maxArchiveSingle {
		return 0, fmt.Errorf("file %q exceeds single-file archive limit", f.Name)
	}
	return n, nil
}

func extractTarGzSource(archivePath string) (string, func(), error) {
	file, err := os.Open(archivePath) //nolint:gosec // user-specified archive path
	if err != nil {
		return "", nil, fmt.Errorf("open tar.gz archive: %w", err)
	}
	defer func() { _ = file.Close() }()

	gz, err := gzip.NewReader(file)
	if err != nil {
		return "", nil, fmt.Errorf("open gzip stream: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tmpDir, err := os.MkdirTemp("", "pinecode-plugin-tgz-*")
	if err != nil {
		return "", nil, fmt.Errorf("create temp extract dir: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }

	tr := tar.NewReader(gz)
	var totalBytes int64
	var fileCount int
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			cleanup()
			return "", nil, fmt.Errorf("read tar entry: %w", err)
		}
		fileCount++
		if fileCount > maxInstallFiles {
			cleanup()
			return "", nil, fmt.Errorf("archive exceeds max file count (%d)", maxInstallFiles)
		}
		cleanName := strings.TrimPrefix(filepath.ToSlash(hdr.Name), "./")
		if cleanName == "" || cleanName == "." {
			continue
		}
		destPath, err := safeJoinUnderRoot(tmpDir, cleanName)
		if err != nil {
			cleanup()
			return "", nil, err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(destPath, 0o750); err != nil {
				cleanup()
				return "", nil, err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(destPath), 0o750); err != nil {
				cleanup()
				return "", nil, err
			}
			written, err := extractTarFile(tr, hdr, destPath)
			if err != nil {
				cleanup()
				return "", nil, err
			}
			totalBytes += written
			if totalBytes > maxInstallBytes {
				cleanup()
				return "", nil, fmt.Errorf("archive exceeds max size (%d MiB)", maxInstallBytes>>20)
			}
		}
	}

	return unwrapSingleTopDir(tmpDir), cleanup, nil
}

func extractTarFile(tr *tar.Reader, hdr *tar.Header, destPath string) (int64, error) {
	mode := os.FileMode(hdr.Mode & 0o777) //nolint:gosec // masked to standard Unix permission bits
	if mode == 0 {
		mode = 0o644
	}
	dst, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode) //nolint:gosec // destPath validated via safeJoinUnderRoot
	if err != nil {
		return 0, err
	}
	defer func() { _ = dst.Close() }()

	n, err := io.Copy(dst, io.LimitReader(tr, maxArchiveSingle+1))
	if err != nil {
		return 0, err
	}
	if n > maxArchiveSingle {
		return 0, fmt.Errorf("file %q exceeds single-file archive limit", hdr.Name)
	}
	return n, nil
}

// unwrapSingleTopDir handles GitHub-style archives that wrap everything in a
// single top-level folder (e.g. my-plugin-main/.claude-plugin/plugin.json).
func unwrapSingleTopDir(dir string) string {
	if _, _, ok := DetectManifest(dir); ok {
		return dir
	}
	if _, ok := DetectMarketplace(dir); ok {
		return dir
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return dir
	}
	var subdirs []string
	for _, e := range entries {
		if e.Name() == "__MACOSX" {
			continue
		}
		if e.IsDir() {
			subdirs = append(subdirs, filepath.Join(dir, e.Name()))
		} else {
			return dir
		}
	}
	if len(subdirs) == 1 {
		return subdirs[0]
	}
	return dir
}

func copyPluginTree(srcRoot, dstRoot string) error {
	absSrc, err := filepath.Abs(srcRoot)
	if err != nil {
		return err
	}
	realSrc, err := filepath.EvalSymlinks(absSrc)
	if err != nil {
		realSrc = absSrc
	}

	var totalBytes int64
	var fileCount int

	return filepath.WalkDir(absSrc, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(absSrc, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		// Reject symlinks escaping source root.
		if d.Type()&os.ModeSymlink != 0 {
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil {
				return fmt.Errorf("%w: broken symlink %q", ErrPathTraversal, rel)
			}
			checkRel, err := filepath.Rel(realSrc, resolved)
			if err != nil || checkRel == ".." || strings.HasPrefix(checkRel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("%w: symlink %q escapes plugin root", ErrPathTraversal, rel)
			}
			return nil
		}

		fileCount++
		if fileCount > maxInstallFiles {
			return fmt.Errorf("plugin exceeds max file count (%d)", maxInstallFiles)
		}

		dstPath, err := safeJoinUnderRoot(dstRoot, rel)
		if err != nil {
			return err
		}

		if d.IsDir() {
			return os.MkdirAll(dstPath, 0o750) //nolint:gosec // dstPath is confined inside staging dstRoot via safeJoinUnderRoot
		}

		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		totalBytes += info.Size()
		if totalBytes > maxInstallBytes {
			return fmt.Errorf("plugin exceeds max size (%d MiB)", maxInstallBytes>>20)
		}

		return copySingleFile(path, dstPath, info.Mode().Perm())
	})
}

func copySingleFile(srcPath, dstPath string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return err
	}
	src, err := os.Open(srcPath) //nolint:gosec // srcPath comes from WalkDir under validated plugin source
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	if mode == 0 {
		mode = 0o644
	}
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode) //nolint:gosec // dstPath validated via safeJoinUnderRoot
	if err != nil {
		return err
	}
	defer func() { _ = dst.Close() }()

	_, err = io.Copy(dst, src)
	return err
}
