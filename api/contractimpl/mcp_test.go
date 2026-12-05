package contractimpl

import (
	"encoding/json"
	"testing"

	"auth/internal/mcp"
)

func TestMcpStatusCoversEveryPhase(t *testing.T) {
	cases := []struct {
		status mcp.Status
		want   string
		error  string
	}{
		{mcp.Status{Status: mcp.StatusConnected}, "connected", ""},
		{mcp.Status{Status: mcp.StatusPending}, "pending", ""},
		{mcp.Status{Status: mcp.StatusDisabled}, "disabled", ""},
		{mcp.Status{Status: mcp.StatusNeedsAuth, Error: "401"}, "needs_auth", "401"},
		{mcp.Status{Status: mcp.StatusFailed, Error: "boom"}, "failed", "boom"},
	}

	for _, test := range cases {
		encoded, err := json.Marshal(mcpStatus(test.status))
		if err != nil {
			t.Fatalf("marshal %s: %v", test.want, err)
		}

		// The generated client narrows on this shape, so the branch has to be the
		// one its type expects, not a wrapper around it.
		var decoded map[string]any
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatalf("unmarshal %s: %v", test.want, err)
		}
		if decoded["status"] != test.want {
			t.Fatalf("status = %v, want %q", decoded["status"], test.want)
		}
		if test.error != "" && decoded["error"] != test.error {
			t.Fatalf("error = %v, want %q", decoded["error"], test.error)
		}
	}
}

func TestMcpListAnswersAWellFormedBody(t *testing.T) {
	deps := Deps{Directory: t.TempDir()}

	out, err := deps.mcpList(&mcpRequestStub{})
	if err != nil {
		t.Fatalf("mcpList: %v", err)
	}

	// The body must never be nil: the client reads `.data` and a nil response
	// makes it read a property of nothing.
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded struct {
		Body struct {
			Data []map[string]any `json:"data"`
		} `json:"body"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.Body.Data == nil {
		t.Fatalf("data = nil, want a list (encoded %s)", encoded)
	}
}

// mcpRequestStub is a request type with no location, so the handler falls back to
// the server's own directory.
type mcpRequestStub struct{}

// TestMcpToolCallsAskByDefault guards the one user-visible default an MCP tool
// inherits: its name matches no built-in case, so permissionForTool falls through
// to asking. A server tool reaching bypass would be a permission hole opened by
// adding a config row.
func TestMcpToolCallsAskByDefault(t *testing.T) {
	action, resources, _ := permissionForTool("goland_apply_patch", json.RawMessage(`{"path":"a.go"}`), "/work")

	if action != "goland_apply_patch" {
		t.Fatalf("action = %q, want the tool's own name", action)
	}
	if len(resources) != 1 || resources[0] != "*" {
		t.Fatalf("resources = %v, want a wildcard", resources)
	}

	// It must not be mistaken for the native apply_patch, which carries the
	// edit action and its path rules.
	if action == "edit" || action == "read" || action == "shell" {
		t.Fatalf("action = %q, want it treated as its own action", action)
	}
}
