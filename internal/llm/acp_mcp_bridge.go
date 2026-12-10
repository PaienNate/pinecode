package llm

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	acpsdk "github.com/coder/acp-go-sdk"
)

const acpMCPMaxBridgeConnections = 16

// acpMCPBridgeRouter routes incoming ACP v2 MCP-over-ACP client methods
// (mcp/connect, mcp/message, mcp/disconnect) on one acpProcess to the active
// ACPMCPBridge registered by sessions using that process.
type acpMCPBridgeRouter struct {
	mu      sync.RWMutex
	bridges map[string]ACPMCPBridge // serverID -> bridge
	conns   map[string]ACPMCPBridge // connectionID -> bridge
}

func newACPMCPBridgeRouter() *acpMCPBridgeRouter {
	return &acpMCPBridgeRouter{
		bridges: map[string]ACPMCPBridge{},
		conns:   map[string]ACPMCPBridge{},
	}
}

func (r *acpMCPBridgeRouter) register(b ACPMCPBridge) {
	if r == nil || b == nil {
		return
	}
	id := strings.TrimSpace(b.ServerID())
	if id == "" {
		return
	}
	r.mu.Lock()
	r.bridges[id] = b
	r.mu.Unlock()
}

func (r *acpMCPBridgeRouter) connect(ctx context.Context, req acpMCPConnectRequest) (*acpMCPConnectResponse, *acpsdk.RequestError) {
	serverID := strings.TrimSpace(req.ServerID)
	if serverID == "" {
		return nil, acpsdk.NewInvalidParams(map[string]any{"error": "serverId is required"})
	}
	r.mu.RLock()
	bridge := r.bridges[serverID]
	connCount := len(r.conns)
	r.mu.RUnlock()
	if bridge == nil {
		return nil, acpsdk.NewInvalidParams(map[string]any{"error": "unknown ACP MCP server: " + serverID})
	}
	if connCount >= acpMCPMaxBridgeConnections {
		return nil, acpsdk.NewInternalError(map[string]any{"error": "too many MCP-over-ACP connections"})
	}
	connID, err := bridge.Connect(ctx, serverID)
	if err != nil {
		return nil, acpsdk.NewInternalError(map[string]any{"error": err.Error()})
	}
	r.mu.Lock()
	r.conns[connID] = bridge
	r.mu.Unlock()
	return &acpMCPConnectResponse{ConnectionID: connID}, nil
}

func (r *acpMCPBridgeRouter) message(ctx context.Context, req acpMCPMessageRequest) (any, *acpsdk.RequestError) {
	connID := strings.TrimSpace(req.ConnectionID)
	if connID == "" || strings.TrimSpace(req.Method) == "" {
		return nil, acpsdk.NewInvalidParams(map[string]any{"error": "connectionId and method are required"})
	}
	r.mu.RLock()
	bridge := r.conns[connID]
	r.mu.RUnlock()
	if bridge == nil {
		return nil, acpsdk.NewInvalidParams(map[string]any{"error": "unknown MCP-over-ACP connection: " + connID})
	}
	res, err := bridge.Message(ctx, connID, req.Method, req.Params)
	if err != nil {
		return nil, acpsdk.NewInternalError(map[string]any{"error": err.Error()})
	}
	return res, nil
}

func (r *acpMCPBridgeRouter) notify(ctx context.Context, raw json.RawMessage) {
	if r == nil || len(raw) == 0 {
		return
	}
	var req acpMCPMessageRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return
	}
	connID := strings.TrimSpace(req.ConnectionID)
	if connID == "" || strings.TrimSpace(req.Method) == "" {
		return
	}
	r.mu.RLock()
	bridge := r.conns[connID]
	r.mu.RUnlock()
	if bridge == nil {
		return
	}
	_ = bridge.Notify(ctx, connID, req.Method, req.Params)
}

func (r *acpMCPBridgeRouter) disconnect(ctx context.Context, req acpMCPDisconnectRequest) (acpEmptyResponse, *acpsdk.RequestError) {
	connID := strings.TrimSpace(req.ConnectionID)
	if connID == "" {
		return acpEmptyResponse{}, acpsdk.NewInvalidParams(map[string]any{"error": "connectionId is required"})
	}
	r.mu.Lock()
	bridge := r.conns[connID]
	delete(r.conns, connID)
	r.mu.Unlock()
	if bridge == nil {
		return acpEmptyResponse{}, acpsdk.NewInvalidParams(map[string]any{"error": "unknown MCP-over-ACP connection: " + connID})
	}
	if err := bridge.Disconnect(ctx, connID); err != nil {
		return acpEmptyResponse{}, acpsdk.NewInternalError(map[string]any{"error": err.Error()})
	}
	return acpEmptyResponse{}, nil
}

func (r *acpMCPBridgeRouter) closeAll() {
	if r == nil {
		return
	}
	r.mu.Lock()
	conns := r.conns
	r.conns = map[string]ACPMCPBridge{}
	bridges := r.bridges
	r.bridges = map[string]ACPMCPBridge{}
	r.mu.Unlock()
	for connID, b := range conns {
		_ = b.Disconnect(context.Background(), connID)
	}
	seen := map[ACPMCPBridge]bool{}
	for _, b := range bridges {
		if !seen[b] {
			seen[b] = true
			b.Close()
		}
	}
}
