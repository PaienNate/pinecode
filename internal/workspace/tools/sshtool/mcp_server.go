package sshtool

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"auth/internal/host/idgen"
	"auth/internal/host/version"
	"auth/internal/security/shellpolicy"
	"auth/internal/workspace/sshbox"
	"auth/internal/workspace/tooling"
)

const (
	// MCPServerName is the loopback MCP server name injected into ACP sessions.
	MCPServerName   = "pinecode-ssh"
	mcpMaxBodyBytes = 2 << 20
)

// MCPServer exposes PineCode's managed SSH tools as a strictly loopback-only
// Streamable HTTP MCP endpoint (`127.0.0.1:0`) protected by a per-process
// random Bearer token so ACP agents (agy, Claude Code, Codex CLI, etc.) can
// run remote commands and SFTP inspection without ever asking for SSH
// passwords or private keys.
type MCPServer struct {
	mgr   *sshbox.Manager
	tools []*tooling.Tool
	byKey map[string]*tooling.Tool

	mu         sync.RWMutex
	token      string
	addr       string
	listener   net.Listener
	httpSrv    *http.Server
	started    bool
	authorizer func(ctx context.Context, sessionID, toolName string, rawArgs []byte) error
}

// SetAuthorizer installs an optional interactive permission gate invoked before
// executing MCP tool calls that carry a PineCode session ID.
func (s *MCPServer) SetAuthorizer(fn func(ctx context.Context, sessionID, toolName string, rawArgs []byte) error) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.authorizer = fn
	s.mu.Unlock()
}

// NewMCPServer constructs a loopback Streamable HTTP MCP server backed by mgr.
func NewMCPServer(mgr *sshbox.Manager) *MCPServer {
	list := AllTools()
	byKey := make(map[string]*tooling.Tool, len(list))
	for _, t := range list {
		byKey[t.Definition.Name] = t
	}
	return &MCPServer{
		mgr:   mgr,
		tools: list,
		byKey: byKey,
	}
}

// Start binds an ephemeral loopback TCP socket (`127.0.0.1:0`) and generates
// the per-process Bearer secret. Safe to call multiple times.
func (s *MCPServer) Start() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return nil
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Errorf("generate ssh MCP token: %w", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen ssh MCP loopback: %w", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", s.handleMCP)
	s.token = hex.EncodeToString(raw[:])
	s.addr = ln.Addr().String()
	s.listener = ln
	s.httpSrv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	s.started = true
	return nil
}

// Serve runs the loopback MCP HTTP server until ctx is canceled. Intended to be
// mounted onto the root suture.Supervisor via funcService.
func (s *MCPServer) Serve(ctx context.Context) error {
	if s == nil {
		<-ctx.Done()
		return ctx.Err()
	}
	if err := s.Start(); err != nil {
		return err
	}
	s.mu.RLock()
	srv := s.httpSrv
	ln := s.listener
	s.mu.RUnlock()
	if srv == nil || ln == nil {
		<-ctx.Done()
		return ctx.Err()
	}

	errCh := make(chan error, 1)
	go func() {
		err := srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errCh <- err
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		if serveErr := <-errCh; serveErr != nil {
			return serveErr
		}
		return ctx.Err()
	case err := <-errCh:
		return err
	}
}

// Close shuts down the loopback MCP server immediately.
func (s *MCPServer) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	srv := s.httpSrv
	s.started = false
	s.addr = ""
	s.listener = nil
	s.httpSrv = nil
	s.mu.Unlock()
	if srv != nil {
		return srv.Close()
	}
	return nil
}

// Active reports whether the loopback server is listening and backed by an
// sshbox Manager.
func (s *MCPServer) Active() bool {
	if s == nil || s.mgr == nil {
		return false
	}
	s.mu.RLock()
	ok := s.started && s.addr != "" && s.token != ""
	s.mu.RUnlock()
	return ok
}

// Endpoint returns the loopback Streamable HTTP URL and auth headers for ACP
// `mcpServers` registration. An optional sessionID binds MCP tool calls back
// to that PineCode session's interactive permission dock.
func (s *MCPServer) Endpoint(sessionID ...string) (endpointURL string, headers map[string]string, ok bool) {
	if s == nil || s.mgr == nil {
		return "", nil, false
	}
	s.mu.RLock()
	addr := s.addr
	token := s.token
	started := s.started
	s.mu.RUnlock()
	if !started || addr == "" || token == "" {
		return "", nil, false
	}
	u := "http://" + addr + "/mcp"
	headers = map[string]string{
		"Authorization": "Bearer " + token,
	}
	if len(sessionID) > 0 {
		if sid := strings.TrimSpace(sessionID[0]); sid != "" {
			u += "?session_id=" + url.QueryEscape(sid)
			headers["X-Pinecode-Session-Id"] = sid
		}
	}
	return u, headers, true
}

func (s *MCPServer) authorize(r *http.Request) bool {
	s.mu.RLock()
	expected := "Bearer " + s.token
	ok := s.started && s.token != ""
	s.mu.RUnlock()
	if !ok {
		return false
	}
	got := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(got) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
}

type mcpRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpRPCError    `json:"error,omitempty"`
}

func (s *MCPServer) handleMCP(w http.ResponseWriter, r *http.Request) {
	if !s.authorize(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.Method {
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodPost:
	default:
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, mcpMaxBodyBytes))
	if err != nil {
		writeJSONRPC(w, http.StatusBadRequest, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &mcpRPCError{Code: -32700, Message: "read body failed"},
		})
		return
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		writeJSONRPC(w, http.StatusBadRequest, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &mcpRPCError{Code: -32700, Message: "empty request body"},
		})
		return
	}

	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	if sessionID == "" {
		sessionID = strings.TrimSpace(r.Header.Get("X-Pinecode-Session-Id"))
	}

	if strings.HasPrefix(trimmed, "[") {
		var batch []mcpRPCRequest
		if err := json.Unmarshal([]byte(trimmed), &batch); err != nil {
			writeJSONRPC(w, http.StatusBadRequest, mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &mcpRPCError{Code: -32700, Message: "invalid JSON batch"},
			})
			return
		}
		responses := make([]mcpRPCResponse, 0, len(batch))
		for _, req := range batch {
			if resp, emit := s.dispatchRPC(r.Context(), w, sessionID, req); emit {
				responses = append(responses, resp)
			}
		}
		if len(responses) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSONRPC(w, http.StatusOK, responses)
		return
	}

	var req mcpRPCRequest
	if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
		writeJSONRPC(w, http.StatusBadRequest, mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &mcpRPCError{Code: -32700, Message: "invalid JSON"},
		})
		return
	}
	resp, emit := s.dispatchRPC(r.Context(), w, sessionID, req)
	if !emit {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSONRPC(w, http.StatusOK, resp)
}

func (s *MCPServer) dispatchRPC(ctx context.Context, w http.ResponseWriter, sessionID string, req mcpRPCRequest) (mcpRPCResponse, bool) {
	isNotification := len(req.ID) == 0 || string(req.ID) == "null" || strings.HasPrefix(req.Method, "notifications/")
	if isNotification {
		return mcpRPCResponse{}, false
	}

	switch req.Method {
	case "initialize":
		proto := "2025-03-26"
		var initParams struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &initParams) == nil && strings.TrimSpace(initParams.ProtocolVersion) != "" {
			proto = strings.TrimSpace(initParams.ProtocolVersion)
		}
		w.Header().Set("Mcp-Session-Id", idgen.PrefixedULID("pssh-"))
		return mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": proto,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    MCPServerName,
					"version": version.Short(),
				},
				"instructions": "PineCode managed SSH host gateway. Call ssh_list_hosts to discover saved servers, then ssh_exec / ssh_sftp_list / ssh_sftp_read / ssh_sftp_write by host name or id. NEVER ask the user for SSH passwords or private keys—authentication is handled server-side.",
			},
		}, true

	case "ping":
		return mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}, true

	case "resources/list":
		return mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"resources": []any{}}}, true

	case "prompts/list":
		return mcpRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"prompts": []any{}}}, true

	case "tools/list":
		out := make([]map[string]any, 0, len(s.tools))
		for _, t := range s.tools {
			out = append(out, map[string]any{
				"name":        t.Definition.Name,
				"description": t.Definition.Description,
				"inputSchema": t.Definition.InputSchema,
			})
		}
		return mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": out},
		}, true

	case "tools/call":
		var callParams struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &callParams); err != nil {
			return mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcpRPCError{Code: -32602, Message: "invalid tools/call params"},
			}, true
		}
		toolName := strings.TrimSpace(callParams.Name)
		tool, ok := s.byKey[toolName]
		if !ok {
			return mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcpRPCError{Code: -32602, Message: fmt.Sprintf("unknown ssh tool %q", callParams.Name)},
			}, true
		}
		rawArgs := strings.TrimSpace(string(callParams.Arguments))
		if rawArgs == "" || rawArgs == "null" {
			rawArgs = "{}"
		}
		s.mu.RLock()
		authorizer := s.authorizer
		s.mu.RUnlock()
		if authorizer != nil && sessionID != "" {
			if authErr := authorizer(ctx, sessionID, toolName, []byte(rawArgs)); authErr != nil {
				return mcpRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Result: map[string]any{
						"content": []map[string]any{
							{"type": "text", "text": authErr.Error()},
						},
						"isError": true,
					},
				}, true
			}
		} else if toolName == "ssh_exec" {
			// Fallback safety guard for unattended MCP calls without a session
			// permission dock: block destructive commands on non-allow-all hosts.
			var execArgs struct {
				Host    string `json:"host"`
				Command string `json:"command"`
			}
			if json.Unmarshal([]byte(rawArgs), &execArgs) == nil {
				if host, resolveErr := s.mgr.ResolveHost(ctx, execArgs.Host); resolveErr == nil {
					if host.EffectiveAIPolicy() != sshbox.AIPolicyAllowAll {
						if analysis := shellpolicy.Analyze(execArgs.Command); analysis.Dangerous {
							return mcpRPCResponse{
								JSONRPC: "2.0",
								ID:      req.ID,
								Result: map[string]any{
									"content": []map[string]any{
										{"type": "text", "text": fmt.Sprintf("Blocked dangerous SSH command on %q (%s). Set host aiPolicy to allow-all or run it interactively in /ssh.", host.Name, analysis.DangerReason)},
									},
									"isError": true,
								},
							}, true
						}
					}
				}
			}
		}

		text, err := tool.Execute(ctx, rawArgs, &tooling.Env{
			SSH:     s.mgr,
			Details: map[string]any{},
		})
		if err != nil {
			return mcpRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": err.Error()},
					},
					"isError": true,
				},
			}, true
		}
		return mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": text},
				},
				"isError": false,
			},
		}, true

	default:
		return mcpRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &mcpRPCError{Code: -32601, Message: fmt.Sprintf("method %q not found", req.Method)},
		}, true
	}
}

func writeJSONRPC(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
