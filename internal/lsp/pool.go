package lsp

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ServerSpec describes a language server executable and the extensions it handles.
type ServerSpec struct {
	ID         string
	Command    string
	Args       []string
	Fallbacks  []serverFallback
	Extensions map[string]string // ext -> LSP languageId
}

type serverFallback struct {
	Command string
	Args    []string
}

var defaultSpecs = []ServerSpec{
	{
		ID:      "gopls",
		Command: "gopls",
		Args:    []string{"serve"},
		Extensions: map[string]string{
			".go": "go",
		},
	},
	{
		ID:      "typescript",
		Command: "typescript-language-server",
		Args:    []string{"--stdio"},
		Extensions: map[string]string{
			".ts":  "typescript",
			".tsx": "typescriptreact",
			".mts": "typescript",
			".cts": "typescript",
			".js":  "javascript",
			".jsx": "javascriptreact",
			".mjs": "javascript",
			".cjs": "javascript",
		},
	},
	{
		ID:      "python",
		Command: "pyright-langserver",
		Args:    []string{"--stdio"},
		Fallbacks: []serverFallback{
			{Command: "basedpyright-langserver", Args: []string{"--stdio"}},
			{Command: "pylsp", Args: nil},
		},
		Extensions: map[string]string{
			".py": "python",
		},
	},
	{
		ID:      "rust",
		Command: "rust-analyzer",
		Extensions: map[string]string{
			".rs": "rust",
		},
	},
	{
		ID:      "clangd",
		Command: "clangd",
		Extensions: map[string]string{
			".c":   "c",
			".h":   "c",
			".cc":  "cpp",
			".cpp": "cpp",
			".cxx": "cpp",
			".hpp": "cpp",
		},
	},
}

// LanguageIDForPath returns the LSP languageId for a file path, or "" if unknown.
func LanguageIDForPath(filePath string) string {
	ext := strings.ToLower(filepath.Ext(filePath))
	for _, spec := range defaultSpecs {
		if langID, ok := spec.Extensions[ext]; ok {
			return langID
		}
	}
	return ""
}

func specForPath(specs []ServerSpec, filePath string) (ServerSpec, string, bool) {
	ext := strings.ToLower(filepath.Ext(filePath))
	for _, spec := range specs {
		if langID, ok := spec.Extensions[ext]; ok {
			return spec, langID, true
		}
	}
	return ServerSpec{}, "", false
}

func resolveServerBinary(spec ServerSpec) (string, []string, error) {
	if path, err := exec.LookPath(spec.Command); err == nil {
		return path, spec.Args, nil
	}
	for _, fb := range spec.Fallbacks {
		if path, err := exec.LookPath(fb.Command); err == nil {
			return path, fb.Args, nil
		}
	}
	return "", nil, fmt.Errorf("language server %q is not installed on PATH; install it to use LSP tools (or fall back to grep/edit)", spec.Command)
}

const defaultIdleTimeout = 15 * time.Minute

type poolEntry struct {
	key           string
	specID        string
	workspaceRoot string
	client        *Client
	idle          *time.Timer
}

// ServerStatus is a point-in-time snapshot of one built-in language server.
type ServerStatus struct {
	ID           string
	Command      string
	Args         []string
	ResolvedPath string
	Extensions   []string
	Enabled      bool
	Available    bool
	Running      bool
	ActiveCount  int
}

// Pool caches running LSP servers keyed by (workspaceRoot, serverID) and stops
// idle servers automatically.
type Pool struct {
	mu       sync.Mutex
	specs    []ServerSpec
	entries  map[string]*poolEntry
	disabled map[string]bool
	idleTTL  time.Duration
}

// NewPool creates an LSP pool with the given server specs (nil uses defaults).
func NewPool(specs []ServerSpec) *Pool {
	if len(specs) == 0 {
		specs = defaultSpecs
	}
	return &Pool{
		specs:    specs,
		entries:  map[string]*poolEntry{},
		disabled: map[string]bool{},
		idleTTL:  defaultIdleTimeout,
	}
}

var sharedPool = NewPool(nil)

// Shared returns the process-wide LSP server pool.
func Shared() *Pool { return sharedPool }

// StopServers stops every running LSP server in the shared pool.
// Called on process shutdown in main.go so no child language servers leak.
func StopServers() { sharedPool.StopAll() }

func normalizeSpecID(id string) string {
	return strings.ToLower(strings.TrimSpace(id))
}

// HasSpec reports whether the pool knows a server spec with the given ID.
func (p *Pool) HasSpec(id string) bool {
	target := normalizeSpecID(id)
	for _, spec := range p.specs {
		if normalizeSpecID(spec.ID) == target {
			return true
		}
	}
	return false
}

// Specs returns a copy of the configured server specs.
func (p *Pool) Specs() []ServerSpec {
	out := make([]ServerSpec, len(p.specs))
	copy(out, p.specs)
	return out
}

// IsDisabled reports whether a server ID is currently disabled.
func (p *Pool) IsDisabled(id string) bool {
	target := normalizeSpecID(id)
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.disabled[target]
}

// SetDisabled replaces the disabled server set and stops any live instances
// whose server ID is now disabled.
func (p *Pool) SetDisabled(ids []string) {
	next := make(map[string]bool, len(ids))
	for _, id := range ids {
		if norm := normalizeSpecID(id); norm != "" {
			next[norm] = true
		}
	}

	p.mu.Lock()
	p.disabled = next
	var toClose []*poolEntry
	for k, e := range p.entries {
		if next[normalizeSpecID(e.specID)] {
			if e.idle != nil {
				e.idle.Stop()
			}
			toClose = append(toClose, e)
			delete(p.entries, k)
		}
	}
	p.mu.Unlock()

	closeEntries(toClose)
}

// StopServer stops all live instances of the given server ID.
func (p *Pool) StopServer(id string) {
	target := normalizeSpecID(id)
	p.mu.Lock()
	var toClose []*poolEntry
	for k, e := range p.entries {
		if normalizeSpecID(e.specID) == target {
			if e.idle != nil {
				e.idle.Stop()
			}
			toClose = append(toClose, e)
			delete(p.entries, k)
		}
	}
	p.mu.Unlock()

	closeEntries(toClose)
}

// Status reports installation, enabled, and running state for every configured
// language server. When workspaceRoot is non-empty, Running and ActiveCount are
// scoped to that workspace; otherwise they reflect all live workspaces.
func (p *Pool) Status(workspaceRoot string) []ServerStatus {
	var absRoot string
	if trimmed := strings.TrimSpace(workspaceRoot); trimmed != "" {
		if abs, err := filepath.Abs(trimmed); err == nil {
			absRoot = abs
		} else {
			absRoot = trimmed
		}
	}

	p.mu.Lock()
	disabledCopy := make(map[string]bool, len(p.disabled))
	for id, off := range p.disabled {
		if off {
			disabledCopy[id] = true
		}
	}
	activeByID := make(map[string]int, len(p.specs))
	for _, entry := range p.entries {
		if entry.client == nil || !entry.client.Alive() {
			continue
		}
		if absRoot != "" && entry.workspaceRoot != absRoot {
			continue
		}
		activeByID[normalizeSpecID(entry.specID)]++
	}
	specs := make([]ServerSpec, len(p.specs))
	copy(specs, p.specs)
	p.mu.Unlock()

	out := make([]ServerStatus, 0, len(specs))
	for _, spec := range specs {
		exts := make([]string, 0, len(spec.Extensions))
		for ext := range spec.Extensions {
			exts = append(exts, ext)
		}
		sort.Strings(exts)

		resolvedPath, _, err := resolveServerBinary(spec)
		normID := normalizeSpecID(spec.ID)
		active := activeByID[normID]
		args := make([]string, len(spec.Args))
		copy(args, spec.Args)

		out = append(out, ServerStatus{
			ID:           spec.ID,
			Command:      spec.Command,
			Args:         args,
			ResolvedPath: resolvedPath,
			Extensions:   exts,
			Enabled:      !disabledCopy[normID],
			Available:    err == nil,
			Running:      active > 0,
			ActiveCount:  active,
		})
	}
	return out
}

// ClientFor returns a live LSP client and languageId for filePath in workspaceRoot.
func (p *Pool) ClientFor(ctx context.Context, workspaceRoot, filePath string) (*Client, string, error) {
	spec, langID, ok := specForPath(p.specs, filePath)
	if !ok {
		return nil, "", fmt.Errorf("no LSP server configured for file extension %q", filepath.Ext(filePath))
	}
	absRoot, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return nil, "", err
	}
	normID := normalizeSpecID(spec.ID)
	key := absRoot + "\x00" + spec.ID

	p.mu.Lock()
	if p.disabled[normID] {
		p.mu.Unlock()
		return nil, "", fmt.Errorf("language server %q is disabled in settings", spec.ID)
	}
	if entry, exists := p.entries[key]; exists && entry.client.Alive() {
		if entry.idle != nil {
			entry.idle.Reset(p.idleTTL)
		}
		client := entry.client
		p.mu.Unlock()
		return client, langID, nil
	}
	p.mu.Unlock()

	bin, args, err := resolveServerBinary(spec)
	if err != nil {
		return nil, "", err
	}
	client, err := StartClient(ctx, absRoot, bin, args)
	if err != nil {
		return nil, "", err
	}

	p.mu.Lock()
	if p.disabled[normID] {
		p.mu.Unlock()
		_ = client.Close()
		return nil, "", fmt.Errorf("language server %q is disabled in settings", spec.ID)
	}
	if existing, exists := p.entries[key]; exists && existing.client.Alive() {
		if existing.idle != nil {
			existing.idle.Reset(p.idleTTL)
		}
		c := existing.client
		p.mu.Unlock()
		_ = client.Close()
		return c, langID, nil
	}
	entry := &poolEntry{
		key:           key,
		specID:        spec.ID,
		workspaceRoot: absRoot,
		client:        client,
	}
	entry.idle = time.AfterFunc(p.idleTTL, func() { p.expire(key, entry) })
	p.entries[key] = entry
	p.mu.Unlock()

	return client, langID, nil
}

func (p *Pool) expire(key string, target *poolEntry) {
	p.mu.Lock()
	if p.entries[key] != target {
		p.mu.Unlock()
		return
	}
	delete(p.entries, key)
	p.mu.Unlock()
	_ = target.client.Close()
}

// StopAll closes every pooled LSP server.
func (p *Pool) StopAll() {
	p.mu.Lock()
	entries := make([]*poolEntry, 0, len(p.entries))
	for k, e := range p.entries {
		if e.idle != nil {
			e.idle.Stop()
		}
		entries = append(entries, e)
		delete(p.entries, k)
	}
	p.mu.Unlock()

	closeEntries(entries)
}

func closeEntries(entries []*poolEntry) {
	if len(entries) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, e := range entries {
		wg.Add(1)
		go func(c *Client) {
			defer wg.Done()
			_ = c.Close()
		}(e.client)
	}
	wg.Wait()
}
