// Package mcp connects MCP servers and turns their tools into the agent's tools.
//
// The package knows nothing about the agent loop beyond one interface: every
// server tool becomes an AgentTool (adapter.go), and the loop cannot tell it
// from a built-in one. Nothing here imports piagent's loop, and neither name nor
// argument handling ever travels in the other direction.
//
// A server is declared in mcp.json, not in config.yaml: it is a list a reader
// adds rows to, its shape belongs to the MCP ecosystem (Cursor and every other
// client reads the same file), and a workspace carries its own copy.
//
//	<pinecode home>/mcp.json              global, always trusted
//	<cwd>/.pinecode/mcp.json              the workspace's own, gated by project_trust
//
// Three rules the rest of this package follows:
//
//   - A declaration is data. Loading one never starts a process, so a config
//     error can only hide one server, never break a turn.
//   - Names are composed when a tool is registered, never parsed afterwards
//     (see normalizeName). No component may decide anything from a name's text.
//   - A workspace declaration is repository content that arrives with a clone,
//     so it may name any command. It does not run until this workspace approves
//     that exact declaration (trust.go).
package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Transport is how a server is reached.
type Transport string

const (
	// TransportStdio runs a command and speaks JSON-RPC over its stdin and stdout.
	TransportStdio Transport = "stdio"
	// TransportHTTP speaks the streamable HTTP revision against a URL.
	TransportHTTP Transport = "http"
	// TransportSSE speaks the older HTTP+SSE transport.
	TransportSSE Transport = "sse"
)

// ProjectTrust is the policy for the workspace's own declarations.
const (
	// TrustAsk starts none of them until this workspace approves that exact
	// declaration. It is the default because the file may arrive from a clone.
	TrustAsk = "ask"
	// TrustAllow starts them automatically.
	TrustAllow = "allow"
	// TrustDeny never loads them.
	TrustDeny = "deny"
)

// Declaration is one server as a config file declares it.
//
// It is the merged, expanded, trust-gated form: after Load there is nothing
// left to interpret, so the pool only decides how to connect it.
type Declaration struct {
	// Name is the key in mcp.json. It prefixes every tool the server offers.
	Name string
	// Type is the transport, already normalized.
	Type Transport
	// Command and Args are the stdio command, command first.
	Command string
	Args    []string
	// Env is the environment declared by the server, and nothing else.
	Env map[string]string
	// URL and Headers are a remote server's endpoint and static credentials.
	URL     string
	Headers map[string]string
	// Disabled keeps the server cold without removing its row.
	Disabled bool
	// DisabledTools names tools of this server the model is not offered.
	DisabledTools []string
	// Project marks a declaration that came from the workspace's file.
	Project bool
	// NeedsApproval marks a project declaration the workspace has not approved
	// yet: it is listed, never started, until conn.Connect writes the receipt.
	NeedsApproval bool
}

// Problem is one row that did not survive loading, with the reason, so a reader
// can be told which file and which server is wrong instead of guessing.
type Problem struct {
	// Source is the file the row came from.
	Source string
	// Server is the row's name, empty when the file itself was unusable.
	Server string
	// Reason is what went wrong, in words a reader can act on.
	Reason string
}

// Loaded is what one workspace resolved to.
type Loaded struct {
	// Declarations are the servers, sorted by name so the tool list is stable
	// across runs (the model's prompt cache is keyed on it).
	Declarations []Declaration
	// Problems are the rows that were dropped, in file then row order.
	Problems []Problem
}

// LoadOptions is everything Load needs to resolve one workspace.
type LoadOptions struct {
	// Home is the pinecode home directory, holding the global mcp.json.
	Home string
	// CWD is the workspace whose own declaration file is read.
	CWD string
	// Trust is the operator's policy for the workspace's own declarations.
	Trust string
	// Store holds the switches and approvals that are not repository content.
	// Nil means nothing is stored: every declaration is on and none is approved.
	Store Store
	// ExtraDeclarations are additional server declarations injected by external
	// sources such as enabled Agent Plugins. Explicit mcp.json entries take
	// precedence over extra declarations of the same name; project-flagged extra
	// declarations follow the same ProjectTrust policy as .pinecode/mcp.json.
	ExtraDeclarations []Declaration
}

// globalPath is the file every workspace shares.
func globalPath(home string) string { return filepath.Join(home, "mcp.json") }

// projectPath is the workspace's own file, which travels with the checkout.
func projectPath(cwd string) string { return filepath.Join(cwd, ".pinecode", "mcp.json") }

// scopePath picks the file one scope writes.
func scopePath(options LoadOptions, scope Scope) string {
	if scope == ScopeGlobal {
		return globalPath(options.Home)
	}
	return projectPath(options.CWD)
}

// storedStates is the workspace's switches, empty when nothing is stored.
func storedStates(options LoadOptions) map[string]ServerState {
	if options.Store == nil {
		return nil
	}
	states, err := options.Store.ServerState(WorkspaceKey(options.CWD))
	if err != nil {
		// A store that cannot answer leaves every server on rather than hiding
		// them: a broken preference is not a reason to offer no tools.
		return nil
	}
	return states
}

// approvedBy asks the store whether this workspace approved this declaration.
func approvedBy(options LoadOptions, workspace, name, fingerprint string) bool {
	if options.Store == nil {
		return false
	}
	return options.Store.Approved(workspace, name, fingerprint)
}

// Load resolves the servers of one workspace.
//
// A missing file is not a problem: no declarations is the normal state. A file
// that cannot be read or parsed costs only that file.
func Load(options LoadOptions) Loaded {
	var loaded Loaded

	global := readServers(globalPath(options.Home), &loaded)
	project := readServers(projectPath(options.CWD), &loaded)

	policy := normalizeTrust(options.Trust)
	workspace := WorkspaceKey(options.CWD)

	// The workspace file replaces a global server of the same name: a checkout
	// that names one wants its own, not two rows competing for the same tools.
	// Plugin-supplied declarations are applied before explicit mcp.json files of
	// the same scope so operator edits always take precedence.
	merged := make(map[string]Declaration, len(global)+len(project)+len(options.ExtraDeclarations))
	for _, declaration := range options.ExtraDeclarations {
		if declaration.Project || strings.TrimSpace(declaration.Name) == "" {
			continue
		}
		merged[declaration.Name] = declaration
	}
	for _, declaration := range global {
		merged[declaration.Name] = declaration
	}
	applyProjectDecl := func(declaration Declaration, source string) {
		declaration.Project = true
		switch policy {
		case TrustDeny:
			loaded.Problems = append(loaded.Problems, Problem{
				Source: source,
				Server: declaration.Name,
				Reason: "the workspace's own servers are not loaded (agent.mcp.project_trust is deny)",
			})
			return
		case TrustAsk:
			declaration.NeedsApproval = !approvedBy(options, workspace, declaration.Name, declaration.Fingerprint())
		}
		merged[declaration.Name] = declaration
	}
	for _, declaration := range options.ExtraDeclarations {
		if !declaration.Project || strings.TrimSpace(declaration.Name) == "" {
			continue
		}
		applyProjectDecl(declaration, "plugin")
	}
	for _, declaration := range project {
		applyProjectDecl(declaration, declarationSource(options.CWD))
	}

	states := storedStates(options)

	names := make([]string, 0, len(merged))
	for name := range merged {
		names = append(names, name)
	}
	sort.Strings(names)

	loaded.Declarations = make([]Declaration, 0, len(names))
	for _, name := range names {
		declaration := merged[name]
		if state, ok := states[name]; ok {
			// Stored per-workspace switches override file defaults so the reader
			// can both disable and re-enable servers or clear disabledTools.
			declaration.Disabled = state.Disabled
			declaration.DisabledTools = state.DisabledTools
		}
		loaded.Declarations = append(loaded.Declarations, declaration)
	}

	return loaded
}

// declarationSource names the file a project declaration came from, for a
// problem message.
func declarationSource(cwd string) string {
	return filepath.Join(cwd, ".pinecode", "mcp.json")
}

// normalizeTrust reads the operator's policy, defaulting to the safe one.
func normalizeTrust(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case TrustAllow:
		return TrustAllow
	case TrustDeny:
		return TrustDeny
	default:
		return TrustAsk
	}
}

// readServers reads one file's rows, recording why a row was dropped.
//
// Two shapes are accepted because both exist in the wild: Cursor's
// {"mcpServers": {...}} wrapper, and a bare {name: {...}} map.
func readServers(path string, loaded *Loaded) []Declaration {
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			loaded.Problems = append(loaded.Problems, Problem{
				Source: path,
				Reason: fmt.Sprintf("cannot be read: %v", err),
			})
		}
		return nil
	}

	rows, err := decodeServerMap(raw)
	if err != nil {
		loaded.Problems = append(loaded.Problems, Problem{
			Source: path,
			Reason: err.Error(),
		})
		return nil
	}

	names := make([]string, 0, len(rows))
	for name := range rows {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]Declaration, 0, len(names))
	for _, name := range names {
		declaration, err := buildDeclaration(name, rows[name])
		if err != nil {
			loaded.Problems = append(loaded.Problems, Problem{
				Source: path,
				Server: name,
				Reason: err.Error(),
			})
			continue
		}
		out = append(out, declaration)
	}

	return out
}

// decodeServerMap finds the name-to-server object in either accepted shape.
func decodeServerMap(raw []byte) (map[string]json.RawMessage, error) {
	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, fmt.Errorf("is not a JSON object: %w", err)
	}
	if document == nil {
		return nil, errors.New("is an empty JSON null")
	}

	if wrapped, ok := document["mcpServers"]; ok {
		var rows map[string]json.RawMessage
		if err := json.Unmarshal(wrapped, &rows); err != nil {
			return nil, fmt.Errorf("mcpServers is not an object of servers: %w", err)
		}
		return rows, nil
	}

	// Bare shape. Every value must be an object for this to be a server map, so
	// a file that is one server entry by itself is not silently taken as a map
	// of malformed servers.
	for _, value := range document {
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(value, &probe); err != nil {
			return nil, errors.New("is neither {\"mcpServers\": {...}} nor {name: {...}}")
		}
	}

	return document, nil
}

// serverFields is the wire shape of one row, accepting the spellings the
// ecosystem uses for the same thing.
type serverFields struct {
	Type          string            `json:"type"`
	Command       json.RawMessage   `json:"command"`
	Args          []string          `json:"args"`
	Env           map[string]string `json:"env"`
	Environment   map[string]string `json:"environment"`
	URL           string            `json:"url"`
	Headers       map[string]string `json:"headers"`
	Disabled      bool              `json:"disabled"`
	DisabledTools []string          `json:"disabledTools"`
}

// buildDeclaration turns one row into the form the pool connects.
func buildDeclaration(name string, raw json.RawMessage) (Declaration, error) {
	return parseDeclaration(name, raw, true)
}

// buildRawDeclaration parses one row without expanding ${ENV} or ~ placeholders,
// so the editor and Save preserve environment variable references on disk.
func buildRawDeclaration(name string, raw json.RawMessage) (Declaration, error) {
	return parseDeclaration(name, raw, false)
}

func parseDeclaration(name string, raw json.RawMessage, expandValues bool) (Declaration, error) {
	var fields serverFields
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Declaration{}, fmt.Errorf("is not an object: %w", err)
	}

	if strings.TrimSpace(name) == "" {
		return Declaration{}, errors.New("has no name")
	}

	command, args, err := decodeCommand(fields.Command, fields.Args)
	if err != nil {
		return Declaration{}, err
	}

	kind, err := normalizeTransport(fields.Type, command, fields.URL)
	if err != nil {
		return Declaration{}, err
	}

	declaration := Declaration{
		Name:          strings.TrimSpace(name),
		Type:          kind,
		Command:       command,
		Env:           mergeMap(fields.Env, fields.Environment, expandValues),
		URL:           fields.URL,
		Headers:       mergeMap(fields.Headers, nil, expandValues),
		Disabled:      fields.Disabled,
		DisabledTools: fields.DisabledTools,
	}
	if expandValues {
		declaration.Command = expand(expandHome(command))
		declaration.URL = expand(fields.URL)
	}

	declaration.Args = make([]string, 0, len(args))
	for _, arg := range args {
		if expandValues {
			declaration.Args = append(declaration.Args, expand(expandHome(arg)))
		} else {
			declaration.Args = append(declaration.Args, arg)
		}
	}

	return declaration, nil
}

// decodeCommand accepts both spellings of the command: an argv array (the
// MCP ecosystem's own) and a bare string beside separate args (Cursor's).
func decodeCommand(raw json.RawMessage, args []string) (string, []string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", args, nil
	}

	var argv []string
	if err := json.Unmarshal(raw, &argv); err == nil {
		if len(argv) == 0 {
			return "", args, nil
		}
		// An argv array carries its own arguments; the separate args field is
		// appended after them so a file mixing both does not lose either.
		return argv[0], append(argv[1:], args...), nil
	}

	var command string
	if err := json.Unmarshal(raw, &command); err != nil {
		return "", nil, errors.New("command is neither a string nor an array of strings")
	}

	return command, args, nil
}

// normalizeTransport resolves the transport, inferring it when the row omits
// the field, which most files do.
func normalizeTransport(raw string, command, url string) (Transport, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "stdio", "local":
		if command == "" {
			return "", errors.New("is a stdio server without a command")
		}
		return TransportStdio, nil
	case "http", "streamable-http", "streamable", "remote":
		if url == "" {
			return "", errors.New("is an http server without a url")
		}
		return TransportHTTP, nil
	case "sse":
		if url == "" {
			return "", errors.New("is an sse server without a url")
		}
		return TransportSSE, nil
	case "":
		// Infer from what the row provides, so an omitted type is not an error.
		switch {
		case command != "":
			return TransportStdio, nil
		case url != "":
			return TransportHTTP, nil
		default:
			return "", errors.New("has neither a command nor a url")
		}
	default:
		return "", fmt.Errorf("has an unknown type %q", raw)
	}
}

// mergeMap merges the two spellings of the environment, optionally expanding
// values, and letting the primary spelling win.
func mergeMap(primary, alternate map[string]string, expandValues bool) map[string]string {
	if len(primary) == 0 && len(alternate) == 0 {
		return nil
	}

	out := make(map[string]string, len(primary)+len(alternate))
	for name, value := range alternate {
		if expandValues {
			out[name] = expand(value)
		} else {
			out[name] = value
		}
	}
	for name, value := range primary {
		if expandValues {
			out[name] = expand(value)
		} else {
			out[name] = value
		}
	}
	return out
}

// expand substitutes ${NAME} and ${NAME:-default} the way a shell would, and
// passes $${ through as a literal ${ so a value that needs the text can say so.
//
// A name that is not set and has no default becomes empty: a server whose
// command needs a variable that was not exported fails with its own message,
// which names the real problem better than a literal "${TOKEN}" would.
func expand(value string) string {
	if !strings.Contains(value, "$") {
		return value
	}

	var out strings.Builder
	out.Grow(len(value))

	for i := 0; i < len(value); i++ {
		if value[i] != '$' {
			out.WriteByte(value[i])
			continue
		}

		// $${NAME} is the escape for a literal ${NAME}.
		if i+2 < len(value) && value[i+1] == '$' && value[i+2] == '{' {
			out.WriteString("${")
			i += 2
			continue
		}

		if i+1 >= len(value) || value[i+1] != '{' {
			out.WriteByte(value[i])
			continue
		}

		end := strings.IndexByte(value[i+2:], '}')
		if end < 0 {
			// An unclosed brace is literal text, not a half-expansion.
			out.WriteByte(value[i])
			continue
		}

		body := value[i+2 : i+2+end]
		name, fallback, hasFallback := strings.Cut(body, ":-")
		name = strings.TrimSpace(name)

		if resolved, ok := os.LookupEnv(name); ok && resolved != "" {
			out.WriteString(resolved)
		} else if hasFallback {
			out.WriteString(fallback)
		}

		i += 2 + end
	}

	return out.String()
}

// expandHome replaces a leading ~ with the user's home directory, for the
// command and arguments where a reader writes a path.
func expandHome(value string) string {
	if value != "~" && !strings.HasPrefix(value, "~/") {
		return value
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return value
	}
	if value == "~" {
		return home
	}
	return filepath.Join(home, value[2:])
}

// Fingerprint is what this workspace approves: a hash over everything that
// decides what the server executes.
//
// Fields that only change how the server is presented (disabled, disabledTools)
// are left out, so switching a tool off does not ask for approval again.
func (d Declaration) Fingerprint() string {
	return fingerprint(fingerprintFields{
		Type:    string(d.Type),
		Command: d.Command,
		Args:    d.Args,
		Env:     d.Env,
		URL:     d.URL,
		Headers: d.Headers,
	})
}

// EnvList is the declared environment as a sorted NAME=value list, so a caller
// appending it to a process environment gets a stable order.
func (d Declaration) EnvList() []string {
	if len(d.Env) == 0 {
		return nil
	}

	names := make([]string, 0, len(d.Env))
	for name := range d.Env {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, name+"="+d.Env[name])
	}
	return out
}

// AllowsTool reports whether the model is offered one of this server's tools.
func (d Declaration) AllowsTool(name string) bool {
	for _, disabled := range d.DisabledTools {
		if disabled == name {
			return false
		}
	}
	return true
}
