package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// This file writes declarations. The rule it is built around: only the keys this
// package understands are rewritten, everything else in the file is carried
// across untouched.
//
// A reader who hand-writes a field we have not taught the editor about must not
// lose it to a click in the UI. That is why the file is held as raw JSON per key
// rather than as a typed struct: a struct round trip silently drops every key it
// has no field for, which is exactly the damage that goes unnoticed until someone
// needs the field that vanished.

// rawFile is one mcp.json as it sits on disk.
type rawFile struct {
	path string
	// mode is what a new file is written as, and what an existing one keeps.
	mode os.FileMode
	// wrapped is true when the servers live under "mcpServers".
	wrapped bool
	// document is the whole object for a wrapped file, nil for a bare one.
	document map[string]json.RawMessage
	// rows is the server map, the part we edit.
	rows map[string]json.RawMessage
}

// readRawFile loads one file, treating a missing one as empty.
func readRawFile(path string) (*rawFile, error) {
	out := &rawFile{path: path, mode: 0o600, rows: map[string]json.RawMessage{}, document: map[string]json.RawMessage{}}

	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			out.wrapped = true
			return out, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	// An existing file keeps its permissions: a checkout's file may be shared on
	// purpose, and narrowing it to 0600 would be a change nobody asked for.
	if info, statErr := os.Stat(path); statErr == nil {
		out.mode = info.Mode().Perm()
	}

	if len(bytes.TrimSpace(raw)) == 0 {
		out.wrapped = true
		return out, nil
	}

	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, fmt.Errorf("%s is not a JSON object: %w", path, err)
	}

	if wrapped, ok := document["mcpServers"]; ok {
		var rows map[string]json.RawMessage
		if err := json.Unmarshal(wrapped, &rows); err != nil {
			return nil, fmt.Errorf("%s: mcpServers is not an object of servers: %w", path, err)
		}
		out.wrapped = true
		out.document = document
		out.rows = rows
		return out, nil
	}

	// A bare {name: {...}} file keeps that shape: rewriting it wrapped would be a
	// reformat the reader did not ask for.
	out.rows = document
	return out, nil
}

// entry returns one server's raw object.
func (f *rawFile) entry(name string) (json.RawMessage, bool) {
	raw, ok := f.rows[name]
	return raw, ok
}

// write saves the file, atomically and with everything it already held.
func (f *rawFile) write() error {
	var body any = f.rows
	if f.wrapped {
		encoded, err := json.Marshal(f.rows)
		if err != nil {
			return fmt.Errorf("encode mcpServers: %w", err)
		}
		document := make(map[string]json.RawMessage, len(f.document)+1)
		for key, value := range f.document {
			if key == "mcpServers" {
				continue
			}
			document[key] = value
		}
		document["mcpServers"] = encoded
		body = document
	}

	encoded, err := json.MarshalIndent(body, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", f.path, err)
	}
	encoded = append(encoded, '\n')

	return writeFileAtomic(f.path, encoded, f.mode)
}

// writeFileAtomic replaces a file in one step.
//
// A temporary file in the same directory, then a rename: a reader that lists the
// directory mid-write sees either the old file or the new one, and a failure
// before the rename leaves the original untouched.
func writeFileAtomic(path string, body []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}

	temporary, err := os.CreateTemp(dir, ".mcp-*.json")
	if err != nil {
		return fmt.Errorf("create a temporary file in %s: %w", dir, err)
	}
	name := temporary.Name()
	defer os.Remove(name)

	if _, err := temporary.Write(body); err != nil {
		temporary.Close()
		return fmt.Errorf("write %s: %w", name, err)
	}
	// Flush before the rename, or a crash can leave the new name pointing at an
	// empty file.
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return fmt.Errorf("flush %s: %w", name, err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close %s: %w", name, err)
	}
	if err := os.Chmod(name, mode); err != nil {
		return fmt.Errorf("chmod %s: %w", name, err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

// Detail is one declaration as the editor reads it.
//
// The fingerprint travels beside the declaration rather than inside it: it
// describes the entry on disk, not the declaration as a value, and a caller that
// edits the declaration must send the fingerprint it read unchanged.
type Detail struct {
	Declaration
	// Fingerprint identifies the entry as the file holds it.
	Fingerprint string
	// Scope is the file the entry came from.
	Scope Scope
}

// Read returns one declaration as the editor sees it.
//
// Secrets are masked: the API never carries a value the browser did not already
// have. The stored switches are merged in, so the editor shows the state the
// reader last set rather than what some file happens to say.
func Read(options LoadOptions, scope Scope, name string) (Detail, bool) {
	file, err := readRawFile(scopePath(options, scope))
	if err == nil {
		if raw, ok := file.entry(name); ok {
			declaration, buildErr := buildRawDeclaration(name, raw)
			if buildErr == nil {
				declaration.Project = scope == ScopeProject
				if state, ok := storedState(options, name); ok {
					declaration.DisabledTools = state.DisabledTools
				}
				return Detail{
					Declaration: maskSecrets(declaration),
					Fingerprint: fingerprintOfRaw(raw, name),
					Scope:       scope,
				}, true
			}
		}
	}

	// Fallback to plugin-supplied extra declarations of the requested scope.
	wantProject := scope == ScopeProject
	for _, declaration := range options.ExtraDeclarations {
		if declaration.Name != name || declaration.Project != wantProject {
			continue
		}
		if state, ok := storedState(options, name); ok {
			declaration.DisabledTools = state.DisabledTools
		}
		return Detail{
			Declaration: maskSecrets(declaration),
			Fingerprint: declaration.Fingerprint(),
			Scope:       scope,
		}, true
	}

	return Detail{}, false
}

// fingerprintOfRaw is the declaration's fingerprint as the file holds it.
//
// It is computed from the parsed entry rather than from the text, so reformatting
// the file does not look like an edit: only a change to what would run does.
func fingerprintOfRaw(raw json.RawMessage, name string) string {
	declaration, err := buildDeclaration(name, raw)
	if err != nil {
		return ""
	}
	return declaration.Fingerprint()
}

// storedState reads the switches this workspace keeps outside the file.
func storedState(options LoadOptions, name string) (ServerState, bool) {
	if options.Store == nil {
		return ServerState{}, false
	}
	states, err := options.Store.ServerState(WorkspaceKey(options.CWD))
	if err != nil {
		return ServerState{}, false
	}
	state, ok := states[name]
	return state, ok
}

// maskSecrets replaces every value with the placeholder.
func maskSecrets(declaration Declaration) Declaration {
	declaration.Env = maskMap(declaration.Env)
	declaration.Headers = maskMap(declaration.Headers)
	return declaration
}

// maskMap replaces the values of a map, keeping its keys.
func maskMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]string, len(values))
	for name := range values {
		out[name] = Redacted
	}
	return out
}

// Save writes one declaration, creating it when it is new.
//
// fingerprint is the fingerprint the editor read; empty means "this is a new
// declaration, there is nothing to have gone stale". A mismatch refuses the write
// rather than overwrite whatever the other writer did.
func Save(options LoadOptions, scope Scope, name string, incoming Declaration, fingerprint string) error {
	name = strings.TrimSpace(name)
	if err := validateName(name); err != nil {
		return err
	}
	if err := validateDeclaration(incoming); err != nil {
		return err
	}

	file, err := readRawFile(scopePath(options, scope))
	if err != nil {
		return err
	}

	existing, hasExisting := file.entry(name)

	if fingerprint != "" {
		if !hasExisting || fingerprintOfRaw(existing, name) != fingerprint {
			return ErrDeclarationChanged
		}
	}

	// Resolve the placeholders against what the file holds, so a secret survives a
	// save that never saw it.
	resolved, err := resolveIncoming(existing, hasExisting, incoming)
	if err != nil {
		return err
	}

	merged, err := mergeEntry(existing, hasExisting, resolved)
	if err != nil {
		return err
	}

	file.rows[name] = merged
	if err := file.write(); err != nil {
		return err
	}

	return recordState(options, name, resolved)
}

// recordState persists the per-tool switches that are not repository content.
func recordState(options LoadOptions, name string, final Declaration) error {
	if options.Store == nil {
		return nil
	}

	workspace := WorkspaceKey(options.CWD)
	return options.Store.SetDisabledTools(workspace, name, final.DisabledTools)
}

// Delete removes one declaration from one scope.
func Delete(options LoadOptions, scope Scope, name string) error {
	file, err := readRawFile(scopePath(options, scope))
	if err != nil {
		return err
	}

	if _, ok := file.entry(name); !ok {
		return ErrNoSuchServer
	}
	delete(file.rows, name)

	if err := file.write(); err != nil {
		return err
	}

	// The tool switches described a declaration that no longer exists.
	if options.Store != nil {
		if err := options.Store.SetDisabledTools(WorkspaceKey(options.CWD), name, nil); err != nil {
			return err
		}
	}
	return nil
}

// resolveIncoming turns the editor's masked values back into the stored ones
// without expanding ${ENV_VAR} placeholders onto disk.
func resolveIncoming(existing json.RawMessage, hasExisting bool, incoming Declaration) (Declaration, error) {
	var stored Declaration
	if hasExisting {
		parsed, err := buildRawDeclaration(incoming.Name, existing)
		if err != nil {
			return Declaration{}, err
		}
		stored = parsed
	}

	resolved := incoming
	resolved.Env, _ = resolveSecrets(incoming.Env, stored.Env)
	resolved.Headers, _ = resolveSecrets(incoming.Headers, stored.Headers)

	if err := checkResolved(incoming.Env, stored.Env); err != nil {
		return Declaration{}, err
	}
	if err := checkResolved(incoming.Headers, stored.Headers); err != nil {
		return Declaration{}, err
	}

	return resolved, nil
}

// resolveSecrets replaces placeholders with the stored values.
func resolveSecrets(incoming, stored map[string]string) (map[string]string, bool) {
	if len(incoming) == 0 {
		return nil, true
	}

	out := make(map[string]string, len(incoming))
	complete := true
	for name, value := range incoming {
		if value != Redacted {
			out[name] = value
			continue
		}
		if stored, ok := stored[name]; ok {
			out[name] = stored
			continue
		}
		complete = false
	}
	return out, complete
}

// checkResolved refuses a placeholder the file cannot fill.
func checkResolved(incoming, stored map[string]string) error {
	for name, value := range incoming {
		if value != Redacted {
			continue
		}
		if _, ok := stored[name]; !ok {
			return fmt.Errorf("%w: %s", ErrNoStoredValue, name)
		}
	}
	return nil
}

// mergeEntry rebuilds one server entry from the existing raw object.
func mergeEntry(existing json.RawMessage, hasExisting bool, declaration Declaration) (json.RawMessage, error) {
	fields := map[string]json.RawMessage{}
	if hasExisting && len(existing) > 0 {
		if err := json.Unmarshal(existing, &fields); err != nil {
			return nil, fmt.Errorf("decode the stored entry: %w", err)
		}
	}

	// Keep the spelling the file already uses, so a reader who wrote
	// "environment" does not find an "env" key beside it afterwards.
	envKey := "env"
	if _, ok := fields["environment"]; ok {
		envKey = "environment"
	}

	// Drop the fields that belong to the other transport: a row that switched from
	// stdio to a url must not keep a command nobody runs.
	if declaration.Type == TransportStdio {
		delete(fields, "url")
		delete(fields, "headers")
	} else {
		delete(fields, "command")
		delete(fields, "args")
		delete(fields, envKey)
		if envKey != "env" {
			delete(fields, "env")
		}
	}

	// "type" stays out of a file that never had it and is a stdio server: the
	// transport is inferable, and adding a key the reader did not write is noise.
	if _, hadType := fields["type"]; hadType || declaration.Type != TransportStdio {
		if err := setField(fields, "type", string(declaration.Type)); err != nil {
			return nil, err
		}
	}

	if declaration.Type == TransportStdio {
		if err := setField(fields, "command", declaration.Command); err != nil {
			return nil, err
		}
		if err := setField(fields, "args", declaration.Args); err != nil {
			return nil, err
		}
		if len(declaration.Env) > 0 {
			if err := setField(fields, envKey, declaration.Env); err != nil {
				return nil, err
			}
		} else {
			delete(fields, envKey)
		}
	} else {
		if err := setField(fields, "url", declaration.URL); err != nil {
			return nil, err
		}
		if len(declaration.Headers) > 0 {
			if err := setField(fields, "headers", declaration.Headers); err != nil {
				return nil, err
			}
		} else {
			delete(fields, "headers")
		}
	}

	// `disabled` is the declaration's persistent switch: write it when off and
	// drop it when on, keeping a hand-written file's other keys untouched.
	if declaration.Disabled {
		fields["disabled"] = json.RawMessage("true")
	} else {
		delete(fields, "disabled")
	}

	encoded, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("encode the entry: %w", err)
	}
	return encoded, nil
}

// setField writes one key, dropping it when the value is empty.
func setField(fields map[string]json.RawMessage, key string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode %s: %w", key, err)
	}
	fields[key] = encoded
	return nil
}

// validateName refuses names that could not be a key or a tool prefix.
// MigrateLegacyDisabled writes a legacy, workspace-scoped disabled switch back
// into the declaration file that owns it: the workspace's own file when it
// declares the server, otherwise the global file.
func MigrateLegacyDisabled(home, workspace, name string) (bool, error) {
	options := LoadOptions{Home: home, CWD: workspace}
	for _, scope := range []Scope{ScopeProject, ScopeGlobal} {
		file, err := readRawFile(scopePath(options, scope))
		if err != nil {
			return false, err
		}
		raw, ok := file.entry(name)
		if !ok {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return false, err
		}
		if string(fields["disabled"]) == "true" {
			return true, nil
		}
		fields["disabled"] = json.RawMessage("true")
		merged, err := json.Marshal(fields)
		if err != nil {
			return false, err
		}
		file.rows[name] = merged
		return true, file.write()
	}
	return false, nil
}

func validateName(name string) error {
	if name == "" {
		return ErrInvalidName
	}
	if strings.ContainsAny(name, " /\\") {
		return ErrInvalidName
	}
	return nil
}

// validateDeclaration refuses a declaration that could not start anything.
func validateDeclaration(declaration Declaration) error {
	switch declaration.Type {
	case TransportStdio:
		if strings.TrimSpace(declaration.Command) == "" {
			return ErrInvalidDeclaration
		}
	case TransportHTTP, TransportSSE:
		if strings.TrimSpace(declaration.URL) == "" {
			return ErrInvalidDeclaration
		}
	default:
		return ErrInvalidDeclaration
	}
	return nil
}
