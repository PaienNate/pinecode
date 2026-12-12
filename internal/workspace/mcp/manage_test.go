package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A config file the reader wrote by hand can carry keys we do not know about.
// Rewriting it must leave them alone: losing a field the reader typed is the one
// damage this feature can do that they cannot see immediately.

// writeFile puts a file in place, creating directories.
func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// manageOptions is a workspace with an empty home and a project directory.
func manageOptions(t *testing.T, store Store) (LoadOptions, string, string) {
	t.Helper()

	home := t.TempDir()
	cwd := t.TempDir()

	return LoadOptions{Home: home, CWD: cwd, Trust: TrustAllow, Store: store}, home, cwd
}

func stdioDeclaration(name string) Declaration {
	return Declaration{
		Name:    name,
		Type:    TransportStdio,
		Command: "run",
		Args:    []string{"--flag"},
		Env:     map[string]string{"TOKEN": "secret"},
	}
}

func TestSaveKeepsKeysWeDoNotKnow(t *testing.T) {
	options, _, cwd := manageOptions(t, nil)

	// A hand-written file with a key this package has never heard of, plus one
	// server it must not touch.
	writeFile(t, projectPath(cwd), `{
  "mcpServers": {
    "other": {"command": "keep-me"},
    "mine": {"command": "old", "futureField": 42}
  },
  "$schema": "https://example.test/schema.json"
}`)

	if err := Save(options, ScopeProject, "mine", stdioDeclaration("mine"), ""); err != nil {
		t.Fatalf("save: %v", err)
	}

	raw, err := os.ReadFile(projectPath(cwd))
	if err != nil {
		t.Fatalf("read back: %v", err)
	}

	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("the file is no longer valid JSON: %v\n%s", err, raw)
	}

	// The top-level key we know nothing about survives.
	if string(document["$schema"]) != `"https://example.test/schema.json"` {
		t.Fatalf("$schema = %s, want it kept", document["$schema"])
	}

	var servers map[string]json.RawMessage
	if err := json.Unmarshal(document["mcpServers"], &servers); err != nil {
		t.Fatalf("mcpServers: %v", err)
	}

	// The sibling server survives untouched.
	if !strings.Contains(string(servers["other"]), "keep-me") {
		t.Fatalf("other = %s, want it untouched", servers["other"])
	}

	// The unknown field inside the entry we edited survives too.
	if !strings.Contains(string(servers["mine"]), "futureField") {
		t.Fatalf("mine = %s, want the unknown field kept", servers["mine"])
	}

	// And the edit landed.
	if !strings.Contains(string(servers["mine"]), "--flag") {
		t.Fatalf("mine = %s, want the new args", servers["mine"])
	}
}

func TestSaveKeepsTheEnvironmentSpellingTheFileUses(t *testing.T) {
	options, _, cwd := manageOptions(t, nil)

	// The two spellings both exist in the wild; a file that says "environment"
	// must not sprout an "env" key beside it.
	writeFile(t, projectPath(cwd), `{"mcpServers": {"s": {"command": "run", "environment": {"A": "1"}}}}`)

	if err := Save(options, ScopeProject, "s", stdioDeclaration("s"), ""); err != nil {
		t.Fatalf("save: %v", err)
	}

	raw, _ := os.ReadFile(projectPath(cwd))
	body := string(raw)

	if strings.Contains(body, `"env"`) && !strings.Contains(body, `"environment"`) {
		t.Fatalf("body = %s, want the environment spelling kept", body)
	}
	if !strings.Contains(body, `"environment"`) {
		t.Fatalf("body = %s, want environment kept", body)
	}
}

func TestSaveRoundTripsRedactedValues(t *testing.T) {
	options, _, cwd := manageOptions(t, nil)

	writeFile(t, projectPath(cwd), `{"mcpServers": {"s": {"command": "run", "env": {"TOKEN": "stored-secret"}}}}`)

	incoming := stdioDeclaration("s")
	// What the editor sends back when the reader did not touch that row.
	incoming.Env = map[string]string{"TOKEN": Redacted}

	if err := Save(options, ScopeProject, "s", incoming, ""); err != nil {
		t.Fatalf("save: %v", err)
	}

	read, ok := Read(options, ScopeProject, "s")
	if !ok {
		t.Fatal("the server vanished")
	}

	// The stored value must survive the round trip, and a reader of the API must
	// never receive it.
	if read.Env["TOKEN"] != Redacted {
		t.Fatalf("read env = %q, want the placeholder", read.Env["TOKEN"])
	}

	raw, _ := os.ReadFile(projectPath(cwd))
	if !strings.Contains(string(raw), "stored-secret") {
		t.Fatalf("body = %s, want the stored secret kept on disk", raw)
	}
}

func TestSaveRefusesToRedactAValueItDoesNotHave(t *testing.T) {
	options, _, cwd := manageOptions(t, nil)

	writeFile(t, projectPath(cwd), `{"mcpServers": {"s": {"command": "run"}}}`)
	before, _ := os.ReadFile(projectPath(cwd))

	incoming := stdioDeclaration("s")
	incoming.Env = map[string]string{"TOKEN": Redacted}

	err := Save(options, ScopeProject, "s", incoming, "")
	if !errors.Is(err, ErrNoStoredValue) {
		t.Fatalf("err = %v, want ErrNoStoredValue", err)
	}

	// A refused save must not have written anything.
	after, _ := os.ReadFile(projectPath(cwd))
	if string(before) != string(after) {
		t.Fatal("a refused save changed the file")
	}
}

func TestSaveRefusesAStaleFingerprint(t *testing.T) {
	options, _, cwd := manageOptions(t, nil)

	writeFile(t, projectPath(cwd), `{"mcpServers": {"s": {"command": "run", "args": ["--now"]}}}`)

	read, ok := Read(options, ScopeProject, "s")
	if !ok {
		t.Fatal("missing")
	}

	// Someone else edits the file after the editor read it.
	writeFile(t, projectPath(cwd), `{"mcpServers": {"s": {"command": "run", "args": ["--changed"]}}}`)
	before, _ := os.ReadFile(projectPath(cwd))

	next := read.Declaration
	next.Args = []string{"--mine"}

	err := Save(options, ScopeProject, "s", next, read.Fingerprint)
	if !errors.Is(err, ErrDeclarationChanged) {
		t.Fatalf("err = %v, want ErrDeclarationChanged", err)
	}

	after, _ := os.ReadFile(projectPath(cwd))
	if string(before) != string(after) {
		t.Fatal("a refused save overwrote the other writer's work")
	}
}

func TestSaveAcceptsWhenTheFingerprintStillMatches(t *testing.T) {
	options, _, cwd := manageOptions(t, nil)
	writeFile(t, projectPath(cwd), `{"mcpServers": {"s": {"command": "run"}}}`)

	read, _ := Read(options, ScopeProject, "s")
	next := read.Declaration
	next.Command = "run-next"

	if err := Save(options, ScopeProject, "s", next, read.Fingerprint); err != nil {
		t.Fatalf("save: %v", err)
	}

	again, _ := Read(options, ScopeProject, "s")
	if again.Command != "run-next" {
		t.Fatalf("command = %q, want run-next", again.Command)
	}
	if again.Fingerprint == read.Fingerprint {
		t.Fatal("the fingerprint did not follow the declaration")
	}
}

func TestDeleteRemovesOnlyTheNamedScope(t *testing.T) {
	options, home, cwd := manageOptions(t, nil)

	// The same name in both files: deleting one must leave the other.
	writeFile(t, filepath.Join(home, "mcp.json"), `{"mcpServers": {"s": {"command": "global-run"}}}`)
	writeFile(t, projectPath(cwd), `{"mcpServers": {"s": {"command": "project-run"}}}`)

	if err := Delete(options, ScopeProject, "s"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if _, ok := Read(options, ScopeProject, "s"); ok {
		t.Fatal("the project declaration survived its delete")
	}
	if _, ok := Read(options, ScopeGlobal, "s"); !ok {
		t.Fatal("deleting the project declaration removed the global one")
	}

	if err := Delete(options, ScopeProject, "s"); !errors.Is(err, ErrNoSuchServer) {
		t.Fatalf("second delete = %v, want ErrNoSuchServer", err)
	}
}

func TestSaveCreatesAMissingFile(t *testing.T) {
	options, home, _ := manageOptions(t, nil)

	if err := Save(options, ScopeGlobal, "fresh", stdioDeclaration("fresh"), ""); err != nil {
		t.Fatalf("save: %v", err)
	}

	path := filepath.Join(home, "mcp.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	// A new file holds secrets, so only its owner may read it.
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %o, want 600", mode)
	}

	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "fresh") {
		t.Fatalf("body = %s", raw)
	}
}

func TestSaveLeavesTheOriginalReadableWhenTheWriteFails(t *testing.T) {
	options, _, cwd := manageOptions(t, nil)
	writeFile(t, projectPath(cwd), `{"mcpServers": {"s": {"command": "run"}}}`)
	before, _ := os.ReadFile(projectPath(cwd))

	// Make the directory unwritable so the temporary file cannot be created.
	dir := filepath.Join(cwd, ".pinecode")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Skip("cannot restrict the directory")
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	if err := Save(options, ScopeProject, "s", stdioDeclaration("s"), ""); err == nil {
		t.Skip("the write succeeded despite the read-only directory")
	}

	after, err := os.ReadFile(projectPath(cwd))
	if err != nil {
		t.Fatalf("the original file is gone: %v", err)
	}
	if string(before) != string(after) {
		t.Fatal("a failed write changed the original")
	}
}

func TestSaveRefusesAnEmptyName(t *testing.T) {
	options, _, _ := manageOptions(t, nil)

	for _, name := range []string{"", "  ", "has space", "has/slash", `has\backslash`} {
		if err := Save(options, ScopeGlobal, name, stdioDeclaration(name), ""); !errors.Is(err, ErrInvalidName) {
			t.Fatalf("name %q: err = %v, want ErrInvalidName", name, err)
		}
	}
}

func TestSaveRefusesADeclarationWithNoTransport(t *testing.T) {
	options, _, _ := manageOptions(t, nil)

	empty := Declaration{Name: "s"}
	if err := Save(options, ScopeGlobal, "s", empty, ""); !errors.Is(err, ErrInvalidDeclaration) {
		t.Fatalf("err = %v, want ErrInvalidDeclaration", err)
	}
}

func TestSaveApprovesAProjectDeclaration(t *testing.T) {
	store := newMemoryStore()
	options, _, cwd := manageOptions(t, store)

	declaration := stdioDeclaration("s")
	if err := Save(options, ScopeProject, "s", declaration, ""); err != nil {
		t.Fatalf("save: %v", err)
	}

	// Typing the entry is the decision the trust gate asks for.
	if !store.Approved(WorkspaceKey(cwd), "s", declaration.Fingerprint()) {
		t.Fatal("saving a project declaration did not approve it")
	}

	// And an edit withdraws that approval, because the fingerprint moved.
	next := declaration
	next.Command = "run-something-else"
	if err := Save(options, ScopeProject, "s", next, ""); err != nil {
		t.Fatalf("save: %v", err)
	}
	if store.Approved(WorkspaceKey(cwd), "s", declaration.Fingerprint()) {
		t.Fatal("the old approval still covers the edited declaration")
	}
	if !store.Approved(WorkspaceKey(cwd), "s", next.Fingerprint()) {
		t.Fatal("the edit was not approved")
	}
}

// memoryStore is the Store a test can inspect. It is an implementation of the
// interface, not a test-only hook in production code.
type memoryStore struct {
	states  map[string]map[string]ServerState
	trusted map[string]map[string]string
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		states:  map[string]map[string]ServerState{},
		trusted: map[string]map[string]string{},
	}
}

func (m *memoryStore) ServerState(workspace string) (map[string]ServerState, error) {
	return m.states[workspace], nil
}

func (m *memoryStore) SetServerDisabled(workspace, server string, disabled bool) error {
	state := m.state(workspace, server)
	state.Disabled = disabled
	m.state(workspace, server)
	m.states[workspace][server] = state
	return nil
}

func (m *memoryStore) SetDisabledTools(workspace, server string, tools []string) error {
	state := m.state(workspace, server)
	state.DisabledTools = tools
	m.states[workspace][server] = state
	return nil
}

func (m *memoryStore) Approved(workspace, server, fingerprint string) bool {
	return m.trusted[workspace][server] == fingerprint
}

func (m *memoryStore) Approve(workspace, server, fingerprint string) error {
	if m.trusted[workspace] == nil {
		m.trusted[workspace] = map[string]string{}
	}
	m.trusted[workspace][server] = fingerprint
	return nil
}

func (m *memoryStore) state(workspace, server string) ServerState {
	if m.states[workspace] == nil {
		m.states[workspace] = map[string]ServerState{}
	}
	return m.states[workspace][server]
}

func TestSavePreservesEnvPlaceholdersWithoutExpandingSecrets(t *testing.T) {
	t.Setenv("TEST_MCP_SECRET_TOKEN", "plain-runtime-secret-value")
	store := newMemoryStore()
	options, _, cwd := manageOptions(t, store)

	writeFile(t, projectPath(cwd), `{
  "mcpServers": {
    "mine": {
      "command": "run",
      "env": {
        "API_TOKEN": "${TEST_MCP_SECRET_TOKEN}"
      }
    }
  }
}`)

	detail, ok := Read(options, ScopeProject, "mine")
	if !ok {
		t.Fatal("Read returned !ok")
	}
	if detail.Env["API_TOKEN"] != Redacted {
		t.Fatalf("Read Env = %v, want Redacted", detail.Env)
	}
	detail.Args = []string{"--verbose"}
	if err := Save(options, ScopeProject, "mine", detail.Declaration, detail.Fingerprint); err != nil {
		t.Fatalf("Save: %v", err)
	}

	raw, err := os.ReadFile(projectPath(cwd))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	text := string(raw)
	if strings.Contains(text, "plain-runtime-secret-value") {
		t.Fatalf("Save expanded secret into mcp.json:\n%s", text)
	}
	if !strings.Contains(text, "${TEST_MCP_SECRET_TOKEN}") {
		t.Fatalf("Save lost ${TEST_MCP_SECRET_TOKEN} placeholder:\n%s", text)
	}
}
