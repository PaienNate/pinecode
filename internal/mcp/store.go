package mcp

import "errors"

// This file is the boundary between what a repository carries and what a machine
// remembers.
//
// A declaration — the command to run, the arguments, the environment — is
// repository content: it belongs in mcp.json beside the checkout, where a reader
// can review it in a diff. What a workspace switched off, and which declarations
// it approved, is the opposite: a per-machine preference that must not be able to
// change itself by editing a file in the repository. Those live in the database,
// behind this interface, so the package never learns what a database is.

// Scope names which file a declaration lives in.
type Scope string

const (
	// ScopeProject is the workspace's own <cwd>/.pinecode/mcp.json.
	ScopeProject Scope = "project"
	// ScopeGlobal is <pinecode home>/mcp.json.
	ScopeGlobal Scope = "global"
)

// Redacted is the placeholder a secret travels under.
//
// A value that comes back as this means "keep what you have": the editor never
// saw the secret, so it cannot send a new one.
const Redacted = "<redacted>"

var (
	// ErrDeclarationChanged means the file no longer holds what the editor read.
	// The reader must reopen it rather than overwrite someone else's edit.
	ErrDeclarationChanged = errors.New("the declaration changed since it was read; open it again")
	// ErrNoStoredValue means a value came back as Redacted but the file stores none.
	ErrNoStoredValue = errors.New("the file stores no value for that name; type the value")
	// ErrNoSuchServer means the named server is not declared in that scope.
	ErrNoSuchServer = errors.New("no such MCP server")
	// ErrInvalidName means the name cannot be a server name.
	ErrInvalidName = errors.New("a server name may not be empty or contain spaces, / or \\")
	// ErrInvalidDeclaration means the declaration could not run anything.
	ErrInvalidDeclaration = errors.New("a server needs a command or a url")
)

// ServerState is the machine-local part of one server.
type ServerState struct {
	// Disabled keeps the server cold without touching its declaration.
	Disabled bool
	// DisabledTools are the server's tools the model is not offered.
	DisabledTools []string
}

// Store is the per-workspace state that is not repository content.
//
// Every method is keyed by workspace, so approving a command in one checkout does
// not approve it in another; WorkspaceKey names them.
type Store interface {
	// ServerState returns every stored switch of one workspace, keyed by server.
	ServerState(workspace string) (map[string]ServerState, error)
	// SetServerDisabled persists one server's switch.
	SetServerDisabled(workspace, server string, disabled bool) error
	// SetDisabledTools persists the tools of one server the model may not see.
	SetDisabledTools(workspace, server string, tools []string) error
	// Approved reports whether this workspace approved exactly this declaration.
	Approved(workspace, server, fingerprint string) bool
	// Approve records one declaration as approved in one workspace.
	Approve(workspace, server, fingerprint string) error
}
