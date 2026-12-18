package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/PaienNate/pineagent/skills"

	"auth/internal/core/hooks"
	"auth/internal/workspace/mcp"
)

const (
	claudeManifestRel = ".claude-plugin/plugin.json"
	codexManifestRel  = ".codex-plugin/plugin.json"
	agentManifestRel  = "plugin.json"
)

var (
	// ErrNotAPlugin reports that a directory contains no recognized plugin manifest.
	ErrNotAPlugin = errors.New("directory does not contain a recognized plugin manifest")
	// ErrInvalidManifest reports a structurally invalid plugin manifest.
	ErrInvalidManifest = errors.New("invalid plugin manifest")
	// ErrPathTraversal reports a manifest path attempting to escape the plugin root.
	ErrPathTraversal = errors.New("path escapes plugin root directory")
)

var validPluginNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

// DetectManifest checks whether root contains a Claude Code, Codex, or Agent
// Plugin manifest.
func DetectManifest(root string) (string, Format, bool) {
	candidates := []struct {
		rel    string
		format Format
	}{
		{rel: claudeManifestRel, format: FormatClaude},
		{rel: codexManifestRel, format: FormatCodex},
		{rel: agentManifestRel, format: FormatAgent},
	}

	for _, c := range candidates {
		path := filepath.Join(root, filepath.FromSlash(c.rel))
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		if c.format == FormatAgent && !looksLikeAgentPluginManifest(path) {
			continue
		}
		return path, c.format, true
	}

	return "", "", false
}

// DetectMarketplace checks whether root contains a plugin marketplace catalog.
func DetectMarketplace(root string) (string, bool) {
	candidates := []string{
		".claude-plugin/marketplace.json",
		".agents/plugins/marketplace.json",
		".codex-plugin/marketplace.json",
		"marketplace.json",
	}
	for _, rel := range candidates {
		path := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Stat(path)
		if err == nil && !info.IsDir() {
			return path, true
		}
	}
	return "", false
}

func looksLikeAgentPluginManifest(path string) bool {
	data, err := os.ReadFile(path) //nolint:gosec // manifest path is resolved under scanned plugin root
	if err != nil {
		return false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return false
	}
	if _, hasName := raw["name"]; !hasName {
		return false
	}
	// Require at least one plugin-specific hint or schema so random JSON files
	// named plugin.json are not misclassified.
	for _, key := range []string{"$schema", "skills", "commands", "mcpServers", "hooks", "interface", "extensions", "version", "description"} {
		if _, ok := raw[key]; ok {
			return true
		}
	}
	return false
}

type rawManifest struct {
	Name        string          `json:"name"`
	Version     string          `json:"version"`
	Description string          `json:"description"`
	Author      json.RawMessage `json:"author"`
	Homepage    string          `json:"homepage"`
	Repository  json.RawMessage `json:"repository"`
	License     string          `json:"license"`
	Keywords    []string        `json:"keywords"`
	Skills      json.RawMessage `json:"skills"`
	Commands    json.RawMessage `json:"commands"`
	MCPServers  json.RawMessage `json:"mcpServers"`
	Hooks       json.RawMessage `json:"hooks"`
	Interface   *rawInterface   `json:"interface"`
}

type rawInterface struct {
	DisplayName      string `json:"displayName"`
	ShortDescription string `json:"shortDescription"`
	LongDescription  string `json:"longDescription"`
	Category         string `json:"category"`
}

// ParseManifest reads and resolves one plugin directory into a Plugin value.
func ParseManifest(root string, scope Scope, origin Origin) (*Plugin, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve plugin root: %w", err)
	}
	manifestPath, format, ok := DetectManifest(absRoot)
	if !ok {
		return nil, ErrNotAPlugin
	}

	rawBytes, err := os.ReadFile(manifestPath) //nolint:gosec // manifestPath is detected inside absRoot
	if err != nil {
		return nil, fmt.Errorf("read manifest %s: %w", manifestPath, err)
	}

	var raw rawManifest
	if err := json.Unmarshal(rawBytes, &raw); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidManifest, err)
	}

	name := strings.TrimSpace(raw.Name)
	if name == "" {
		name = filepath.Base(absRoot)
	}
	if !validPluginNameRe.MatchString(name) {
		return nil, fmt.Errorf("%w: invalid plugin name %q", ErrInvalidManifest, name)
	}

	displayName := name
	description := strings.TrimSpace(raw.Description)
	category := ""
	if raw.Interface != nil {
		if v := strings.TrimSpace(raw.Interface.DisplayName); v != "" {
			displayName = v
		}
		if description == "" {
			if v := strings.TrimSpace(raw.Interface.ShortDescription); v != "" {
				description = v
			} else if v := strings.TrimSpace(raw.Interface.LongDescription); v != "" {
				description = v
			}
		}
		category = strings.TrimSpace(raw.Interface.Category)
	}

	plugin := &Plugin{
		ID:           makePluginID(scope, name),
		Name:         name,
		DisplayName:  displayName,
		Version:      strings.TrimSpace(raw.Version),
		Description:  description,
		Author:       parseFlexibleAuthor(raw.Author),
		Homepage:     strings.TrimSpace(raw.Homepage),
		Repository:   parseFlexibleRepository(raw.Repository),
		License:      strings.TrimSpace(raw.License),
		Keywords:     cleanStringSlice(raw.Keywords),
		Category:     category,
		Format:       format,
		Scope:        scope,
		Origin:       origin,
		RootDir:      absRoot,
		ManifestPath: manifestPath,
		Removable:    origin == OriginManaged,
	}

	// 1. Skills directories.
	plugin.SkillRoots = resolveDirectoryField(absRoot, raw.Skills, []string{"skills"}, &plugin.Problems, "skills")
	plugin.SkillNames = discoverSkillNames(plugin.SkillRoots, scope)

	// 2. Commands directories.
	plugin.CommandRoots = resolveDirectoryField(absRoot, raw.Commands, []string{"commands", "command"}, &plugin.Problems, "commands")
	plugin.CommandNames = discoverCommandNames(plugin.CommandRoots)

	// 3. MCP servers.
	plugin.MCPServers = resolveMCPField(absRoot, raw.MCPServers, scope == ScopeProject, &plugin.Problems)

	// 4. Lifecycle hooks.
	plugin.Hooks = resolveHooksField(absRoot, raw.Hooks, &plugin.Problems)

	return plugin, nil
}

type rawMarketplace struct {
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Metadata    *rawMarketplaceMeta   `json:"metadata"`
	Interface   *rawInterface         `json:"interface"`
	Plugins     []rawMarketplaceEntry `json:"plugins"`
}

type rawMarketplaceMeta struct {
	Description string `json:"description"`
}

type rawMarketplaceEntry struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Version     string          `json:"version"`
	Category    string          `json:"category"`
	Source      json.RawMessage `json:"source"`
}

type rawMarketplaceSourceObj struct {
	Source string `json:"source"`
	Path   string `json:"path"`
	Repo   string `json:"repo"`
	URL    string `json:"url"`
}

// ParseMarketplace reads a marketplace.json catalog under root.
func ParseMarketplace(root string) (*InspectResult, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve marketplace root: %w", err)
	}
	marketPath, ok := DetectMarketplace(absRoot)
	if !ok {
		return nil, ErrNotAPlugin
	}

	data, err := os.ReadFile(marketPath) //nolint:gosec // detected inside absRoot
	if err != nil {
		return nil, fmt.Errorf("read marketplace %s: %w", marketPath, err)
	}

	var raw rawMarketplace
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidManifest, err)
	}

	desc := strings.TrimSpace(raw.Description)
	if desc == "" && raw.Metadata != nil {
		desc = strings.TrimSpace(raw.Metadata.Description)
	}
	if desc == "" && raw.Interface != nil {
		desc = strings.TrimSpace(raw.Interface.ShortDescription)
	}

	name := strings.TrimSpace(raw.Name)
	if name == "" && raw.Interface != nil {
		name = strings.TrimSpace(raw.Interface.DisplayName)
	}
	if name == "" {
		name = filepath.Base(absRoot)
	}

	entries := make([]MarketplacePlugin, 0, len(raw.Plugins))
	for _, item := range raw.Plugins {
		itemName := strings.TrimSpace(item.Name)
		if itemName == "" {
			continue
		}
		src := parseMarketplaceSource(item.Source)
		entry := MarketplacePlugin{
			Name:        itemName,
			DisplayName: itemName,
			Description: strings.TrimSpace(item.Description),
			Version:     strings.TrimSpace(item.Version),
			Source:      src,
			Category:    strings.TrimSpace(item.Category),
		}

		// Enrich metadata if the referenced source is a local relative directory.
		if src != "" && !isRemoteSource(src) {
			if targetDir, pathErr := safeJoinUnderRoot(absRoot, src); pathErr == nil {
				if parsed, parseErr := ParseManifest(targetDir, ScopeGlobal, OriginExternal); parseErr == nil {
					entry.Format = parsed.Format
					if parsed.DisplayName != "" {
						entry.DisplayName = parsed.DisplayName
					}
					if entry.Description == "" {
						entry.Description = parsed.Description
					}
					if entry.Version == "" {
						entry.Version = parsed.Version
					}
					if entry.Category == "" {
						entry.Category = parsed.Category
					}
				}
			}
		}

		entries = append(entries, entry)
	}

	return &InspectResult{
		Source:                 absRoot,
		Kind:                   "marketplace",
		MarketplaceName:        name,
		MarketplaceDescription: desc,
		Plugins:                entries,
	}, nil
}

func parseMarketplaceSource(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		return strings.TrimSpace(str)
	}
	var obj rawMarketplaceSourceObj
	if err := json.Unmarshal(raw, &obj); err == nil {
		if strings.TrimSpace(obj.Path) != "" {
			return strings.TrimSpace(obj.Path)
		}
		if strings.TrimSpace(obj.URL) != "" {
			return strings.TrimSpace(obj.URL)
		}
		if strings.TrimSpace(obj.Repo) != "" {
			if strings.EqualFold(obj.Source, "github") {
				return "github:" + strings.TrimSpace(obj.Repo)
			}
			return strings.TrimSpace(obj.Repo)
		}
		if strings.TrimSpace(obj.Source) != "" && obj.Source != "local" {
			return strings.TrimSpace(obj.Source)
		}
	}
	return ""
}

func makePluginID(scope Scope, name string) string {
	return string(scope) + "__" + sanitizeIDSegment(name)
}

func sanitizeIDSegment(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "plugin"
	}
	return out
}

func parseFlexibleAuthor(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		name := strings.TrimSpace(obj.Name)
		email := strings.TrimSpace(obj.Email)
		if name != "" && email != "" {
			return name + " <" + email + ">"
		}
		if name != "" {
			return name
		}
		return email
	}
	return ""
}

func parseFlexibleRepository(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return strings.TrimSpace(obj.URL)
	}
	return ""
}

func cleanStringSlice(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		v := strings.TrimSpace(item)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

// safeJoinUnderRoot resolves rel beneath root, rejecting absolute paths and
// path traversal (including via symlinks).
func safeJoinUnderRoot(root, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", fmt.Errorf("%w: empty path", ErrPathTraversal)
	}
	normalized := filepath.FromSlash(rel)
	if filepath.IsAbs(normalized) {
		return "", fmt.Errorf("%w: absolute path %q is not allowed", ErrPathTraversal, rel)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	joined := filepath.Clean(filepath.Join(absRoot, normalized))
	relCheck, err := filepath.Rel(absRoot, joined)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrPathTraversal, rel)
	}
	if relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q", ErrPathTraversal, rel)
	}

	// If the target exists, also ensure symlinks do not escape root.
	if realRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
		if realTarget, err := filepath.EvalSymlinks(joined); err == nil {
			realRel, relErr := filepath.Rel(realRoot, realTarget)
			if relErr != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(filepath.Separator)) {
				return "", fmt.Errorf("%w: symlink %q escapes plugin root", ErrPathTraversal, rel)
			}
		}
	}

	return joined, nil
}

func parseStringOrSlice(raw json.RawMessage) ([]string, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, false
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		if strings.TrimSpace(single) == "" {
			return nil, true
		}
		return []string{strings.TrimSpace(single)}, true
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		return cleanStringSlice(list), true
	}
	return nil, false
}

func resolveDirectoryField(root string, raw json.RawMessage, defaults []string, problems *[]string, field string) []string {
	paths, explicit := parseStringOrSlice(raw)
	if !explicit {
		out := make([]string, 0, len(defaults))
		for _, def := range defaults {
			candidate, err := safeJoinUnderRoot(root, def)
			if err != nil {
				continue
			}
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				out = append(out, candidate)
			}
		}
		return out
	}

	out := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, rel := range paths {
		candidate, err := safeJoinUnderRoot(root, rel)
		if err != nil {
			*problems = append(*problems, fmt.Sprintf("%s: %v", field, err))
			continue
		}
		info, err := os.Stat(candidate)
		if err != nil {
			*problems = append(*problems, fmt.Sprintf("%s: %q not found", field, rel))
			continue
		}
		if !info.IsDir() {
			*problems = append(*problems, fmt.Sprintf("%s: %q is not a directory", field, rel))
			continue
		}
		if _, dup := seen[candidate]; !dup {
			seen[candidate] = struct{}{}
			out = append(out, candidate)
		}
	}
	return out
}

func discoverSkillNames(roots []string, scope Scope) []string {
	if len(roots) == 0 {
		return nil
	}
	skillScope := skills.ScopeGlobal
	if scope == ScopeProject {
		skillScope = skills.ScopeProject
	}
	skillRoots := make([]skills.Root, 0, len(roots))
	for _, dir := range roots {
		skillRoots = append(skillRoots, skills.Root{Dir: dir, Scope: skillScope})
	}
	loaded := skills.LoadScoped(skillRoots)
	if len(loaded) == 0 {
		return nil
	}
	names := make([]string, 0, len(loaded))
	for _, s := range loaded {
		names = append(names, s.Name)
	}
	sort.Strings(names)
	return names
}

func discoverCommandNames(roots []string) []string {
	if len(roots) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	names := make([]string, 0, 4)
	for _, dir := range roots {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
				continue
			}
			name := strings.TrimSuffix(entry.Name(), ".md")
			if name == "" {
				continue
			}
			if _, dup := seen[name]; !dup {
				seen[name] = struct{}{}
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return names
}

func expandPluginVars(value, root string) string {
	if value == "" {
		return ""
	}
	replacer := strings.NewReplacer(
		"${CLAUDE_PLUGIN_ROOT}", root,
		"${PLUGIN_ROOT}", root,
	)
	return replacer.Replace(value)
}

func expandPluginVarsSlice(items []string, root string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = expandPluginVars(item, root)
	}
	return out
}

func expandPluginVarsMap(m map[string]string, root string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = expandPluginVars(v, root)
	}
	return out
}

type rawMCPServer struct {
	Type          string            `json:"type"`
	Command       string            `json:"command"`
	Args          []string          `json:"args"`
	Env           map[string]string `json:"env"`
	URL           string            `json:"url"`
	Headers       map[string]string `json:"headers"`
	Disabled      bool              `json:"disabled"`
	DisabledTools []string          `json:"disabledTools"`
}

func resolveMCPField(root string, raw json.RawMessage, isProject bool, problems *[]string) []mcp.Declaration {
	trimmed := strings.TrimSpace(string(raw))
	var out []mcp.Declaration

	// Case 1: Omitted — try default .mcp.json and mcp.json.
	if trimmed == "" || trimmed == "null" {
		for _, def := range []string{".mcp.json", "mcp.json"} {
			candidate, err := safeJoinUnderRoot(root, def)
			if err != nil {
				continue
			}
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				out = append(out, parseMCPFile(root, candidate, isProject, problems)...)
			}
		}
		return dedupeMCP(out)
	}

	// Case 2: String or array of file paths.
	if paths, ok := parseStringOrSlice(raw); ok {
		for _, rel := range paths {
			candidate, err := safeJoinUnderRoot(root, rel)
			if err != nil {
				*problems = append(*problems, fmt.Sprintf("mcpServers: %v", err))
				continue
			}
			out = append(out, parseMCPFile(root, candidate, isProject, problems)...)
		}
		return dedupeMCP(out)
	}

	// Case 3: Inline JSON object.
	out = append(out, parseMCPJSON(root, raw, "manifest", isProject, problems)...)
	return dedupeMCP(out)
}

func parseMCPFile(root, path string, isProject bool, problems *[]string) []mcp.Declaration {
	data, err := os.ReadFile(path) //nolint:gosec // validated inside plugin root
	if err != nil {
		*problems = append(*problems, fmt.Sprintf("mcpServers: read %s: %v", filepath.Base(path), err))
		return nil
	}
	return parseMCPJSON(root, data, filepath.Base(path), isProject, problems)
}

func parseMCPJSON(root string, data []byte, source string, isProject bool, problems *[]string) []mcp.Declaration {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		*problems = append(*problems, fmt.Sprintf("mcpServers (%s): invalid JSON: %v", source, err))
		return nil
	}

	entriesMap := top
	if nested, ok := top["mcpServers"]; ok {
		var inner map[string]json.RawMessage
		if err := json.Unmarshal(nested, &inner); err != nil {
			*problems = append(*problems, fmt.Sprintf("mcpServers (%s): invalid mcpServers object: %v", source, err))
			return nil
		}
		entriesMap = inner
	}

	names := make([]string, 0, len(entriesMap))
	for name := range entriesMap {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]mcp.Declaration, 0, len(names))
	for _, name := range names {
		var item rawMCPServer
		if err := json.Unmarshal(entriesMap[name], &item); err != nil {
			*problems = append(*problems, fmt.Sprintf("mcpServers (%s.%s): %v", source, name, err))
			continue
		}
		decl, err := buildMCPDeclaration(root, name, item, isProject)
		if err != nil {
			*problems = append(*problems, fmt.Sprintf("mcpServers (%s.%s): %v", source, name, err))
			continue
		}
		out = append(out, decl)
	}
	return out
}

func buildMCPDeclaration(root, name string, item rawMCPServer, isProject bool) (mcp.Declaration, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return mcp.Declaration{}, errors.New("server name is empty")
	}

	command := expandPluginVars(strings.TrimSpace(item.Command), root)
	url := expandPluginVars(strings.TrimSpace(item.URL), root)

	transport := normalizeMCPTransport(item.Type, command, url)
	if transport == "" {
		return mcp.Declaration{}, errors.New("server must specify either command or url")
	}

	env := expandPluginVarsMap(item.Env, root)
	if transport == mcp.TransportStdio {
		if env == nil {
			env = make(map[string]string, 2)
		}
		if _, ok := env["CLAUDE_PLUGIN_ROOT"]; !ok {
			env["CLAUDE_PLUGIN_ROOT"] = root
		}
		if _, ok := env["PLUGIN_ROOT"]; !ok {
			env["PLUGIN_ROOT"] = root
		}
	}

	return mcp.Declaration{
		Name:          name,
		Type:          transport,
		Command:       command,
		Args:          expandPluginVarsSlice(item.Args, root),
		Env:           env,
		URL:           url,
		Headers:       expandPluginVarsMap(item.Headers, root),
		Disabled:      item.Disabled,
		DisabledTools: cleanStringSlice(item.DisabledTools),
		Project:       isProject,
	}, nil
}

func normalizeMCPTransport(kind, command, url string) mcp.Transport {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "stdio":
		if command != "" {
			return mcp.TransportStdio
		}
	case "http", "streamable-http", "streamable_http", "remote":
		if url != "" {
			return mcp.TransportHTTP
		}
	case "sse":
		if url != "" {
			return mcp.TransportSSE
		}
	}
	if command != "" {
		return mcp.TransportStdio
	}
	if url != "" {
		return mcp.TransportHTTP
	}
	return ""
}

func dedupeMCP(in []mcp.Declaration) []mcp.Declaration {
	if len(in) == 0 {
		return nil
	}
	byName := make(map[string]mcp.Declaration, len(in))
	for _, d := range in {
		byName[d.Name] = d
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]mcp.Declaration, 0, len(names))
	for _, name := range names {
		out = append(out, byName[name])
	}
	return out
}

type rawHookGroup struct {
	Matcher string         `json:"matcher"`
	Hooks   []rawHookEntry `json:"hooks"`
}

type rawHookEntry struct {
	Type           string            `json:"type"`
	Command        string            `json:"command"`
	Args           []string          `json:"args"`
	Timeout        int               `json:"timeout"`
	TimeoutSeconds int               `json:"timeout_seconds"`
	Env            map[string]string `json:"env"`
}

type rawFlatHook struct {
	Event          string            `json:"event"`
	Matcher        string            `json:"matcher"`
	Type           string            `json:"type"`
	Command        string            `json:"command"`
	Args           []string          `json:"args"`
	Timeout        int               `json:"timeout"`
	TimeoutSeconds int               `json:"timeout_seconds"`
	Env            map[string]string `json:"env"`
}

func resolveHooksField(root string, raw json.RawMessage, problems *[]string) []hooks.Config {
	trimmed := strings.TrimSpace(string(raw))
	var out []hooks.Config

	// Case 1: Omitted — try default hooks/hooks.json and hooks.json.
	if trimmed == "" || trimmed == "null" {
		for _, def := range []string{"hooks/hooks.json", "hooks.json"} {
			candidate, err := safeJoinUnderRoot(root, def)
			if err != nil {
				continue
			}
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				out = append(out, parseHooksFile(root, candidate, problems)...)
			}
		}
		return out
	}

	// Case 2: String or array of paths.
	if paths, ok := parseStringOrSlice(raw); ok {
		for _, rel := range paths {
			candidate, err := safeJoinUnderRoot(root, rel)
			if err != nil {
				*problems = append(*problems, fmt.Sprintf("hooks: %v", err))
				continue
			}
			out = append(out, parseHooksFile(root, candidate, problems)...)
		}
		return out
	}

	// Case 3: Inline JSON (object or array).
	out = append(out, parseHooksJSON(root, raw, "manifest", problems)...)
	return out
}

func parseHooksFile(root, path string, problems *[]string) []hooks.Config {
	data, err := os.ReadFile(path) //nolint:gosec // validated inside plugin root
	if err != nil {
		*problems = append(*problems, fmt.Sprintf("hooks: read %s: %v", filepath.Base(path), err))
		return nil
	}
	return parseHooksJSON(root, data, filepath.Base(path), problems)
}

func parseHooksJSON(root string, data []byte, source string, problems *[]string) []hooks.Config {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}

	// Support flat array format: [ { "event": "...", "command": "..." } ].
	if strings.HasPrefix(trimmed, "[") {
		var flat []rawFlatHook
		if err := json.Unmarshal(data, &flat); err != nil {
			*problems = append(*problems, fmt.Sprintf("hooks (%s): invalid array: %v", source, err))
			return nil
		}
		out := make([]hooks.Config, 0, len(flat))
		for _, item := range flat {
			if cfg, ok := convertHookEntry(root, item.Event, item.Matcher, rawHookEntry{
				Type:           item.Type,
				Command:        item.Command,
				Args:           item.Args,
				Timeout:        item.Timeout,
				TimeoutSeconds: item.TimeoutSeconds,
				Env:            item.Env,
			}, source, problems); ok {
				out = append(out, cfg)
			}
		}
		return out
	}

	// Support Claude Code object format: { "hooks": { "PreToolUse": [...] } }
	// or direct event map: { "PreToolUse": [...] }.
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		*problems = append(*problems, fmt.Sprintf("hooks (%s): invalid JSON: %v", source, err))
		return nil
	}

	eventMap := top
	if nested, ok := top["hooks"]; ok {
		var inner map[string]json.RawMessage
		if err := json.Unmarshal(nested, &inner); err == nil {
			eventMap = inner
		}
	}

	eventNames := make([]string, 0, len(eventMap))
	for eventName := range eventMap {
		if eventName == "description" || eventName == "$schema" {
			continue
		}
		eventNames = append(eventNames, eventName)
	}
	sort.Strings(eventNames)

	var out []hooks.Config
	for _, eventName := range eventNames {
		if !hooks.Known(eventName) {
			*problems = append(*problems, fmt.Sprintf("hooks (%s): unsupported event %q (skipped)", source, eventName))
			continue
		}
		var groups []rawHookGroup
		if err := json.Unmarshal(eventMap[eventName], &groups); err != nil {
			*problems = append(*problems, fmt.Sprintf("hooks (%s.%s): invalid hook group list: %v", source, eventName, err))
			continue
		}
		for _, group := range groups {
			for _, entry := range group.Hooks {
				if cfg, ok := convertHookEntry(root, eventName, group.Matcher, entry, source, problems); ok {
					out = append(out, cfg)
				}
			}
		}
	}

	return out
}

func convertHookEntry(root, eventName, matcher string, entry rawHookEntry, source string, problems *[]string) (hooks.Config, bool) {
	if !hooks.Known(eventName) {
		*problems = append(*problems, fmt.Sprintf("hooks (%s): unsupported event %q (skipped)", source, eventName))
		return hooks.Config{}, false
	}

	hookType := strings.ToLower(strings.TrimSpace(entry.Type))
	if hookType != "" && hookType != "command" {
		*problems = append(*problems, fmt.Sprintf("hooks (%s.%s): unsupported hook type %q (only command hooks are supported)", source, eventName, entry.Type))
		return hooks.Config{}, false
	}

	cmdText := expandPluginVars(strings.TrimSpace(entry.Command), root)
	if cmdText == "" {
		*problems = append(*problems, fmt.Sprintf("hooks (%s.%s): empty command (skipped)", source, eventName))
		return hooks.Config{}, false
	}

	var cmd string
	var args []string
	if len(entry.Args) > 0 {
		cmd = cmdText
		args = expandPluginVarsSlice(entry.Args, root)
	} else {
		cmd, args = splitHookCommand(cmdText)
	}

	timeout := entry.TimeoutSeconds
	if timeout <= 0 {
		timeout = entry.Timeout
	}

	env := expandPluginVarsMap(entry.Env, root)
	if env == nil {
		env = make(map[string]string, 2)
	}
	if _, ok := env["CLAUDE_PLUGIN_ROOT"]; !ok {
		env["CLAUDE_PLUGIN_ROOT"] = root
	}
	if _, ok := env["PLUGIN_ROOT"]; !ok {
		env["PLUGIN_ROOT"] = root
	}

	cfg := hooks.Config{
		Event:          eventName,
		Matcher:        translateHookMatcher(matcher),
		Command:        cmd,
		Args:           args,
		TimeoutSeconds: timeout,
		Env:            env,
	}
	if _, err := cfg.Compile(); err != nil {
		*problems = append(*problems, fmt.Sprintf("hooks (%s.%s): %v", source, eventName, err))
		return hooks.Config{}, false
	}

	return cfg, true
}

// claudeToolAliases maps common Claude Code tool names in hook matchers to
// PineCode's built-in tool names so Claude Code hooks work seamlessly.
var claudeToolAliases = map[string]string{
	"Bash":      "shell",
	"Edit":      "edit",
	"MultiEdit": "edit",
	"Write":     "write",
	"Read":      "read",
	"Glob":      "glob",
	"Grep":      "grep",
	"WebFetch":  "webfetch",
	"WebSearch": "websearch",
}

func translateHookMatcher(matcher string) string {
	trimmed := strings.TrimSpace(matcher)
	if trimmed == "" || trimmed == "*" || trimmed == ".*" {
		return ""
	}
	if strings.HasPrefix(trimmed, "/") && strings.HasSuffix(trimmed, "/") && len(trimmed) >= 2 {
		return trimmed
	}

	// If the matcher uses regex syntax beyond simple pipe alternation, wrap as /.../.
	if strings.ContainsAny(trimmed, "^$.*+?()[]\\") {
		if _, err := regexp.Compile(trimmed); err == nil {
			return "/" + trimmed + "/"
		}
	}

	parts := strings.Split(trimmed, "|")
	expanded := make([]string, 0, len(parts)*2)
	seen := make(map[string]struct{}, len(parts)*2)
	add := func(name string) {
		if name == "" {
			return
		}
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		expanded = append(expanded, name)
	}
	for _, p := range parts {
		name := strings.TrimSpace(p)
		if name == "" {
			continue
		}
		add(name)
		if alias, ok := claudeToolAliases[name]; ok {
			add(alias)
		}
	}
	return strings.Join(expanded, "|")
}

// splitHookCommand splits a command string into executable + args. If shell
// control operators are present, it delegates to the host shell.
func splitHookCommand(cmdLine string) (string, []string) {
	if hasShellOperators(cmdLine) {
		if runtime.GOOS == "windows" {
			return "cmd", []string{"/C", cmdLine}
		}
		return "sh", []string{"-c", cmdLine}
	}

	fields := splitSimpleArgv(cmdLine)
	if len(fields) == 0 {
		return cmdLine, nil
	}
	return fields[0], fields[1:]
}

func hasShellOperators(s string) bool {
	inSingle := false
	inDouble := false
	escaped := false
	for i := range len(s) {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && !inSingle {
			escaped = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if inSingle || inDouble {
			continue
		}
		switch c {
		case '|', '&', ';', '>', '<', '`', '\n':
			return true
		case '$':
			if i+1 < len(s) && s[i+1] == '(' {
				return true
			}
		}
	}
	return false
}

func splitSimpleArgv(s string) []string {
	var args []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	escaped := false
	hasToken := false

	for i := range len(s) {
		c := s[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			hasToken = true
			continue
		}
		if c == '\\' && !inSingle && runtime.GOOS != "windows" {
			escaped = true
			hasToken = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			hasToken = true
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			hasToken = true
			continue
		}
		if !inSingle && !inDouble && (c == ' ' || c == '\t') {
			if hasToken {
				args = append(args, cur.String())
				cur.Reset()
				hasToken = false
			}
			continue
		}
		cur.WriteByte(c)
		hasToken = true
	}
	if hasToken {
		args = append(args, cur.String())
	}
	return args
}
