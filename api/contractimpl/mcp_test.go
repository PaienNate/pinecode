package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/mcp"
	"auth/internal/piagent"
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

// mcpTestDeps is a dispatcher whose MCP state lives in a temporary home, so a
// test never touches the machine's real configuration.
func mcpTestDeps(t *testing.T, store mcp.Store) Deps {
	t.Helper()

	home := t.TempDir()
	cwd := t.TempDir()
	pool := mcp.NewPool(nil, home, mcp.TrustAllow, time.Minute, store)
	t.Cleanup(pool.Close)

	return Deps{Directory: cwd, MCP: pool}
}

// setServer saves one declaration through the operation and returns the response.
func setServer(t *testing.T, deps Deps, request *contract.McpServerSetRequest) (*contract.McpServerDetailResponseBody, error) {
	t.Helper()

	out, err := deps.mcpServerSet(context.Background(), request)
	if err != nil {
		return nil, err
	}
	response, ok := out.(*contract.McpServerSetResponse)
	if !ok {
		t.Fatalf("response = %T", out)
	}
	return &response.Body, nil
}

// stdioRequest is a valid stdio declaration.
func stdioRequest(server string, scope contract.McpScope) *contract.McpServerSetRequest {
	return &contract.McpServerSetRequest{
		Server: server,
		Scope:  scope,
		Body: contract.McpServerSetBody{
			Transport:   "stdio",
			Command:     "run",
			Args:        []string{"--flag"},
			Environment: map[string]string{"TOKEN": "s3cret"},
		},
	}
}

func TestMcpServerSetCreatesAndReadsBack(t *testing.T) {
	deps := mcpTestDeps(t, nil)

	body, err := setServer(t, deps, stdioRequest("ide", contract.McpScopeGlobal))
	if err != nil {
		t.Fatalf("set: %v", err)
	}

	if body.Data.Name != "ide" || body.Data.Command != "run" {
		t.Fatalf("detail = %+v", body.Data)
	}
	// The contract declares these as arrays and maps: null would crash a client
	// that maps over them.
	if body.Data.Args == nil || body.Data.Tools == nil || body.Data.Environment == nil {
		t.Fatalf("detail = %+v, want no nil collections", body.Data)
	}
	if body.Data.Fingerprint == "" {
		t.Fatal("no fingerprint was reported")
	}

	// A read answers with the same shape a save does.
	out, err := deps.mcpServerGet(context.Background(), &contract.McpServerGetRequest{Server: "ide"})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	read := out.(*contract.McpServerGetResponse).Body.Data

	if read.Command != "run" || len(read.Args) != 1 {
		t.Fatalf("read = %+v", read)
	}
}

func TestMcpServerGetNeverCarriesASecret(t *testing.T) {
	deps := mcpTestDeps(t, nil)
	if _, err := setServer(t, deps, stdioRequest("ide", contract.McpScopeGlobal)); err != nil {
		t.Fatalf("set: %v", err)
	}

	out, err := deps.mcpServerGet(context.Background(), &contract.McpServerGetRequest{Server: "ide"})
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	read := out.(*contract.McpServerGetResponse).Body.Data
	if value := read.Environment["TOKEN"]; value != mcp.Redacted {
		t.Fatalf("environment value = %q, want the placeholder", value)
	}
}

func TestMcpServerSetRefusesBadInput(t *testing.T) {
	deps := mcpTestDeps(t, nil)

	cases := map[string]*contract.McpServerSetRequest{
		"no name": {Scope: contract.McpScopeGlobal, Body: contract.McpServerSetBody{Transport: "stdio", Command: "run"}},
		"space in name": {
			Server: "has space", Scope: contract.McpScopeGlobal,
			Body: contract.McpServerSetBody{Transport: "stdio", Command: "run"},
		},
		"nothing to run": {
			Server: "ide", Scope: contract.McpScopeGlobal,
			Body: contract.McpServerSetBody{Transport: "stdio"},
		},
		"no scope": {Server: "ide", Body: contract.McpServerSetBody{Transport: "stdio", Command: "run"}},
	}

	for name, request := range cases {
		if _, err := deps.mcpServerSet(context.Background(), request); err == nil {
			t.Fatalf("%s: the write was accepted", name)
		}
	}
}

func TestMcpServerSetRefusesAStaleFingerprint(t *testing.T) {
	deps := mcpTestDeps(t, nil)

	body, err := setServer(t, deps, stdioRequest("ide", contract.McpScopeGlobal))
	if err != nil {
		t.Fatalf("set: %v", err)
	}

	request := stdioRequest("ide", contract.McpScopeGlobal)
	request.Fingerprint = body.Data.Fingerprint
	request.Body.Command = "run-mine"

	// Someone else's write lands between the read and this save.
	other := stdioRequest("ide", contract.McpScopeGlobal)
	other.Body.Command = "run-theirs"
	if _, err := setServer(t, deps, other); err != nil {
		t.Fatalf("the second write: %v", err)
	}

	_, err = deps.mcpServerSet(context.Background(), request)

	var model *huma.ErrorModel
	if !errors.As(err, &model) || model.Status != 409 {
		t.Fatalf("err = %v, want a 409", err)
	}
}

func TestMcpServerGetAndRemoveReportAMissingServer(t *testing.T) {
	deps := mcpTestDeps(t, nil)

	if _, err := deps.mcpServerGet(context.Background(), &contract.McpServerGetRequest{Server: "nope"}); err == nil {
		t.Fatal("reading an undeclared server succeeded")
	}

	_, err := deps.mcpServerRemove(context.Background(), &contract.McpServerRemoveRequest{
		Server: "nope", Scope: contract.McpScopeGlobal,
	})
	var model *huma.ErrorModel
	if !errors.As(err, &model) || model.Status != 404 {
		t.Fatalf("err = %v, want a 404", err)
	}
}

func TestMcpServerRemoveDropsTheDeclaration(t *testing.T) {
	deps := mcpTestDeps(t, nil)
	if _, err := setServer(t, deps, stdioRequest("ide", contract.McpScopeGlobal)); err != nil {
		t.Fatalf("set: %v", err)
	}

	if _, err := deps.mcpServerRemove(context.Background(), &contract.McpServerRemoveRequest{
		Server: "ide", Scope: contract.McpScopeGlobal,
	}); err != nil {
		t.Fatalf("remove: %v", err)
	}

	if _, err := deps.mcpServerGet(context.Background(), &contract.McpServerGetRequest{Server: "ide"}); err == nil {
		t.Fatal("the server is still readable after its delete")
	}
}

func TestMcpServerSetPersistsSwitchesThroughTheStore(t *testing.T) {
	store := newStoreStub()
	deps := mcpTestDeps(t, store)

	request := stdioRequest("ide", contract.McpScopeGlobal)
	request.Body.Disabled = true
	request.Body.DisabledTools = []string{"write_file"}

	if _, err := setServer(t, deps, request); err != nil {
		t.Fatalf("set: %v", err)
	}

	out, err := deps.mcpServerGet(context.Background(), &contract.McpServerGetRequest{Server: "ide"})
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	read := out.(*contract.McpServerGetResponse).Body.Data
	if !read.Disabled {
		t.Fatal("the disabled switch was not persisted")
	}
	if len(read.DisabledTools) != 1 || read.DisabledTools[0] != "write_file" {
		t.Fatalf("disabledTools = %v", read.DisabledTools)
	}
}

// storeStub is an in-memory mcp.Store for the handler tests.
type storeStub struct {
	states map[string]map[string]mcp.ServerState
	trust  map[string]map[string]string
}

func newStoreStub() *storeStub {
	return &storeStub{states: map[string]map[string]mcp.ServerState{}, trust: map[string]map[string]string{}}
}

func (s *storeStub) ServerState(workspace string) (map[string]mcp.ServerState, error) {
	return s.states[workspace], nil
}

func (s *storeStub) SetServerDisabled(workspace, server string, disabled bool) error {
	state := s.state(workspace, server)
	state.Disabled = disabled
	s.state(workspace, server)
	s.states[workspace][server] = state
	return nil
}

func (s *storeStub) SetDisabledTools(workspace, server string, tools []string) error {
	state := s.state(workspace, server)
	state.DisabledTools = tools
	s.states[workspace][server] = state
	return nil
}

func (s *storeStub) Approved(workspace, server, fingerprint string) bool {
	return s.trust[workspace][server] == fingerprint
}

func (s *storeStub) Approve(workspace, server, fingerprint string) error {
	if s.trust[workspace] == nil {
		s.trust[workspace] = map[string]string{}
	}
	s.trust[workspace][server] = fingerprint
	return nil
}

func (s *storeStub) state(workspace, server string) mcp.ServerState {
	if s.states[workspace] == nil {
		s.states[workspace] = map[string]mcp.ServerState{}
	}
	return s.states[workspace][server]
}

func TestMcpServerSetApprovesAProjectDeclaration(t *testing.T) {
	store := newStoreStub()
	deps := mcpTestDeps(t, store)

	request := stdioRequest("ide", contract.McpScopeProject)
	if _, err := setServer(t, deps, request); err != nil {
		t.Fatalf("set: %v", err)
	}

	// Typing a workspace declaration into the editor is the decision the trust
	// gate asks for, so the save records the approval itself.
	workspace := mcp.WorkspaceKey(deps.Directory)
	if len(store.trust[workspace]) != 1 {
		t.Fatalf("trust = %+v, want one approval for %s", store.trust, workspace)
	}

	// And an edit withdraws it: the fingerprint moved, so the old receipt covers
	// a declaration that no longer exists.
	before := store.trust[workspace]["ide"]

	next := stdioRequest("ide", contract.McpScopeProject)
	next.Body.Command = "run-something-else"
	if _, err := setServer(t, deps, next); err != nil {
		t.Fatalf("second set: %v", err)
	}

	if store.trust[workspace]["ide"] == before {
		t.Fatal("the approval still covers the edited declaration")
	}
}

// TestMcpListNamesTheDirectoryItAnsweredFor guards the one field the client
// cannot work without.
//
// The client files what it receives under the location the response names, and
// looks it up by the directory it asked for. An endpoint that answered with rows
// but no location put them in a slot nothing reads: the MCP page rendered an
// empty list while this operation was returning the server all along.
func TestMcpListNamesTheDirectoryItAnsweredFor(t *testing.T) {
	deps := mcpTestDeps(t, nil)

	if _, err := setServer(t, deps, stdioRequest("ide", contract.McpScopeGlobal)); err != nil {
		t.Fatalf("set: %v", err)
	}

	out, err := deps.mcpList(&contract.McpListRequest{LocationDirectory: deps.Directory})
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	body := out.(*contract.McpListResponse).Body
	if got := string(body.Location.Directory); got != deps.Directory {
		t.Fatalf("location.directory = %q, want %q", got, deps.Directory)
	}
	if len(body.Data) != 1 || body.Data[0].Name != "ide" {
		t.Fatalf("data = %+v, want the saved server", body.Data)
	}

	// The catalog names it too, for the same reason.
	catalogOut, err := deps.mcpResourceCatalog(context.Background(), &contract.McpResourceCatalogRequest{
		LocationDirectory: deps.Directory,
	})
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	catalog := catalogOut.(*contract.McpResourceCatalogResponse).Body
	if got := string(catalog.Location.Directory); got != deps.Directory {
		t.Fatalf("catalog location.directory = %q, want %q", got, deps.Directory)
	}
}

// TestSystemPromptNamesTheToolsTheAgentHas guards the other half of "what can this
// agent call": the tools reach the model through the system prompt, so an MCP tool
// must be named there. Without it the model can call a tool it cannot enumerate,
// which is what "it is registered but it does not know what it has" looks like from
// a conversation.
//
// The description must NOT be repeated: it already travels in the tool's schema on
// the same request, and the MCP descriptions are long enough that the second copy
// was the largest avoidable part of the prompt.
func TestSystemPromptNamesTheToolsTheAgentHas(t *testing.T) {
	prompt := systemPromptFor([]piagent.AgentTool{
		fakeTool{name: "goland_read_file", description: "Reads a file through the IDE"},
	}, "")

	if !strings.Contains(prompt, "goland_read_file") {
		t.Fatalf("the prompt does not name the tool:\n%s", prompt)
	}
	if strings.Contains(prompt, "Reads a file through the IDE") {
		t.Fatalf("the prompt repeats the tool description, which its schema already carries:\n%s", prompt)
	}
}

// fakeTool is the least an AgentTool can be, for a test that only reads its name.
type fakeTool struct {
	name        string
	description string
}

func (f fakeTool) Name() string                             { return f.name }
func (f fakeTool) Description() string                      { return f.description }
func (f fakeTool) Parameters() json.RawMessage              { return json.RawMessage(`{"type":"object"}`) }
func (f fakeTool) ExecutionMode() piagent.ToolExecutionMode { return piagent.ToolExecutionParallel }
func (f fakeTool) PrepareArguments(raw json.RawMessage) json.RawMessage {
	return raw
}
func (f fakeTool) Execute(context.Context, piagent.ToolCall, json.RawMessage, piagent.ToolUpdateFunc) (piagent.AgentToolResult, error) {
	return piagent.AgentToolResult{}, nil
}
