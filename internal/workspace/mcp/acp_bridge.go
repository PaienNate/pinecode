package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"auth/internal/host/version"
)

// ACPServerSpec describes an enabled, approved MCP server declaration in a
// workspace ready to be forwarded to an ACP agent on session creation.
type ACPServerSpec struct {
	Name      string
	Transport string // "stdio", "http", or "sse"
	URL       string
	Headers   map[string]string
	Command   string // absolute path for stdio
	Args      []string
	Env       map[string]string
}

// ACPServers returns every enabled and trusted MCP declaration (stdio, http,
// and sse) in dir suitable for forwarding to an ACP agent.
func (p *Pool) ACPServers(dir string) []ACPServerSpec {
	loaded := p.load(dir)

	p.mu.Lock()
	defer p.mu.Unlock()

	var out []ACPServerSpec
	for _, decl := range loaded.Declarations {
		if decl.Disabled || decl.NeedsApproval {
			continue
		}
		// Workspace declarations require trust approval or an active connection.
		current := p.entries[key(dir, decl.Name)]
		if decl.Project && decl.NeedsApproval && (current == nil || current.conn == nil) {
			continue
		}
		switch decl.Type {
		case TransportHTTP, TransportSSE:
			url := strings.TrimSpace(decl.URL)
			if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
				continue
			}
			headers := make(map[string]string, len(decl.Headers))
			for k, v := range decl.Headers {
				headers[k] = v
			}
			out = append(out, ACPServerSpec{
				Name:      decl.Name,
				Transport: string(decl.Type),
				URL:       url,
				Headers:   headers,
			})
		case TransportStdio:
			cmd := strings.TrimSpace(decl.Command)
			if cmd == "" {
				continue
			}
			if !filepath.IsAbs(cmd) {
				resolved, err := exec.LookPath(cmd)
				if err != nil || resolved == "" {
					continue
				}
				cmd = resolved
			}
			args := append([]string(nil), decl.Args...)
			env := make(map[string]string, len(decl.Env))
			for k, v := range decl.Env {
				env[k] = v
			}
			out = append(out, ACPServerSpec{
				Name:      decl.Name,
				Transport: string(TransportStdio),
				Command:   cmd,
				Args:      args,
				Env:       env,
			})
		}
	}
	return out
}

// ACPBridge exposes a workspace's Pool tools over ACP v2's MCP-over-ACP
// transport (mcp/connect, mcp/message, mcp/disconnect). It satisfies
// llm.ACPMCPBridge structurally.
type ACPBridge struct {
	pool     *Pool
	dir      string
	serverID string

	mu         sync.RWMutex
	conns      map[string]bool
	toolMap    map[string]acpBridgedTool // exposedName -> (server, tool)
	authorizer func(ctx context.Context, server, tool string, rawArgs []byte) error
	seq        atomic.Uint64
}

// SetAuthorizer installs an optional permission gate invoked before forwarding
// an MCP-over-ACP tools/call invocation to the underlying MCP pool.
func (b *ACPBridge) SetAuthorizer(fn func(ctx context.Context, server, tool string, rawArgs []byte) error) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.authorizer = fn
	b.mu.Unlock()
}

type acpBridgedTool struct {
	server string
	tool   string
}

// NewACPBridge constructs a workspace MCP-over-ACP bridge backed by p.
func (p *Pool) NewACPBridge(dir string) *ACPBridge {
	return &ACPBridge{
		pool:     p,
		dir:      dir,
		serverID: "pinecode",
		conns:    map[string]bool{},
		toolMap:  map[string]acpBridgedTool{},
	}
}

func (b *ACPBridge) ServerID() string   { return b.serverID }
func (b *ACPBridge) ServerName() string { return "pinecode" }

func (b *ACPBridge) Connect(_ context.Context, serverID string) (string, error) {
	if strings.TrimSpace(serverID) != b.serverID {
		return "", fmt.Errorf("unknown ACP MCP server %q", serverID)
	}
	id := fmt.Sprintf("mcp-conn-%d", b.seq.Add(1))
	b.mu.Lock()
	b.conns[id] = true
	b.mu.Unlock()
	return id, nil
}

func (b *ACPBridge) hasConn(connectionID string) bool {
	b.mu.RLock()
	ok := b.conns[connectionID]
	b.mu.RUnlock()
	return ok
}

func (b *ACPBridge) Message(ctx context.Context, connectionID, method string, params []byte) (any, error) {
	if !b.hasConn(connectionID) {
		return nil, fmt.Errorf("unknown MCP-over-ACP connection %q", connectionID)
	}
	switch method {
	case "initialize":
		return map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "pinecode",
				"version": version.Token(),
			},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return b.listTools(), nil
	case "tools/call":
		return b.callTool(ctx, params)
	default:
		return nil, fmt.Errorf("unsupported MCP method %q", method)
	}
}

func (b *ACPBridge) Notify(_ context.Context, connectionID, _ string, _ []byte) error {
	if !b.hasConn(connectionID) {
		return fmt.Errorf("unknown MCP-over-ACP connection %q", connectionID)
	}
	return nil
}

func (b *ACPBridge) Disconnect(_ context.Context, connectionID string) error {
	b.mu.Lock()
	delete(b.conns, connectionID)
	b.mu.Unlock()
	return nil
}

func (b *ACPBridge) Close() {
	b.mu.Lock()
	b.conns = map[string]bool{}
	b.mu.Unlock()
}

func (b *ACPBridge) listTools() map[string]any {
	if b.pool == nil {
		return map[string]any{"tools": []any{}}
	}
	tools := b.pool.Tools(b.dir)
	out := make([]map[string]any, 0, len(tools))
	mapping := make(map[string]acpBridgedTool, len(tools))
	used := make(map[string]int, len(tools))
	for _, t := range tools {
		base := normalizeName(t.Server + "_" + t.Name)
		if base == "" {
			continue
		}
		exposed := base
		if n := used[base]; n > 0 {
			exposed = fmt.Sprintf("%s_%d", base, n+1)
		}
		used[base]++
		mapping[exposed] = acpBridgedTool{server: t.Server, tool: t.Name}
		var schema any = map[string]any{"type": "object", "properties": map[string]any{}}
		if len(t.Schema) > 0 {
			var parsed any
			if json.Unmarshal(t.Schema, &parsed) == nil && parsed != nil {
				schema = parsed
			}
		}
		item := map[string]any{
			"name":        exposed,
			"inputSchema": schema,
		}
		if desc := strings.TrimSpace(t.Description); desc != "" {
			item["description"] = desc
		}
		out = append(out, item)
	}
	b.mu.Lock()
	b.toolMap = mapping
	b.mu.Unlock()
	return map[string]any{"tools": out}
}

func (b *ACPBridge) callTool(ctx context.Context, params []byte) (map[string]any, error) {
	if b.pool == nil {
		return nil, errors.New("mcp pool unavailable")
	}
	var req struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, fmt.Errorf("invalid tools/call params: %w", err)
	}
	name := strings.TrimSpace(req.Name)
	b.mu.RLock()
	target, ok := b.toolMap[name]
	b.mu.RUnlock()
	if !ok {
		// Refresh catalog once in case tools/call arrived before tools/list.
		b.listTools()
		b.mu.RLock()
		target, ok = b.toolMap[name]
		b.mu.RUnlock()
	}
	if !ok {
		return nil, fmt.Errorf("unknown MCP tool %q", name)
	}
	args := req.Arguments
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	b.mu.RLock()
	authorizer := b.authorizer
	b.mu.RUnlock()
	if authorizer != nil {
		if authErr := authorizer(ctx, target.server, target.tool, args); authErr != nil {
			return map[string]any{ //nolint:nilerr // MCP tools/call surfaces authorization denials in the payload with isError=true
				"content": []map[string]any{{"type": "text", "text": authErr.Error()}},
				"isError": true,
			}, nil
		}
	}
	rep, err := b.pool.Call(ctx, b.dir, target.server, target.tool, args)
	if err != nil {
		return map[string]any{ //nolint:nilerr // MCP tools/call surfaces tool failures in the payload with isError=true
			"content": []map[string]any{{"type": "text", "text": err.Error()}},
			"isError": true,
		}, nil
	}
	content := make([]map[string]any, 0, len(rep.parts))
	for _, pt := range rep.parts {
		switch pt.kind {
		case partImage:
			mime := pt.mime
			if mime == "" {
				mime = "image/png"
			}
			content = append(content, map[string]any{
				"type":     "image",
				"data":     base64.StdEncoding.EncodeToString(pt.data),
				"mimeType": mime,
			})
		case partBinary:
			label := pt.uri
			if label == "" {
				label = pt.mime
			}
			content = append(content, map[string]any{
				"type": "text",
				"text": fmt.Sprintf("[binary content: %s (%d bytes)]", label, len(pt.data)),
			})
		default:
			content = append(content, map[string]any{
				"type": "text",
				"text": pt.text,
			})
		}
	}
	res := map[string]any{
		"content": content,
		"isError": rep.isError,
	}
	if len(rep.structured) > 0 && string(rep.structured) != "null" {
		var s any
		if json.Unmarshal(rep.structured, &s) == nil {
			res["structuredContent"] = s
		}
	}
	return res, nil
}
