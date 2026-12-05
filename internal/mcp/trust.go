package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A workspace's own mcp.json travels with the checkout, so its rows are code
// that arrived with a clone: "command" may be anything. Trust is therefore per
// declaration and per workspace, and it is a receipt rather than a flag:
// approving a row approves exactly that row, and editing the command, the
// arguments, the environment or the URL invalidates the approval because the
// fingerprint no longer matches.
//
// The receipts live beside the global config and never inside the checkout,
// because the checkout is the thing that must not be able to change its own
// answer.

// receiptsFileName is where approvals are kept, under the pinecode home.
const receiptsFileName = "mcp-trust.json"

// Receipts is the approved declarations, keyed by workspace then server name.
//
// The value is the fingerprint that was approved, not a boolean: a boolean would
// survive an edit to the command it once approved.
type Receipts struct {
	// Workspaces maps a workspace key (see WorkspaceKey) to approved servers.
	Workspaces map[string]map[string]string `json:"workspaces,omitempty"`
}

// LoadReceipts reads the receipts file.
//
// An unreadable or malformed file yields no receipts, which refuses every
// project declaration rather than trusting one. Refusing to start a server is
// the recoverable failure; starting one that was never approved is not.
func LoadReceipts(home string) Receipts {
	raw, err := os.ReadFile(filepath.Join(home, receiptsFileName))
	if err != nil {
		return Receipts{}
	}

	var receipts Receipts
	if err := json.Unmarshal(raw, &receipts); err != nil {
		return Receipts{}
	}
	return receipts
}

// Approved reports whether this workspace approved exactly this declaration.
func (r Receipts) Approved(workspace, server, fingerprint string) bool {
	servers, ok := r.Workspaces[workspace]
	if !ok {
		return false
	}
	approved, ok := servers[server]
	return ok && approved == fingerprint
}

// Server returns the servers this workspace approved, for a caller that wants to
// show what an approval covers.
func (r Receipts) Server(workspace string) map[string]string {
	return r.Workspaces[workspace]
}

// Approve records one declaration as approved in one workspace.
//
// The file is read again before the write so an approval made by another
// request in the meantime is kept rather than overwritten.
func Approve(home, workspace, server, fingerprint string) error {
	receipts := LoadReceipts(home)
	if receipts.Workspaces == nil {
		receipts.Workspaces = make(map[string]map[string]string)
	}
	if receipts.Workspaces[workspace] == nil {
		receipts.Workspaces[workspace] = make(map[string]string)
	}
	receipts.Workspaces[workspace][server] = fingerprint

	encoded, err := json.MarshalIndent(receipts, "", "  ")
	if err != nil {
		return fmt.Errorf("encode mcp receipts: %w", err)
	}

	if err := os.MkdirAll(home, 0o755); err != nil {
		return fmt.Errorf("create mcp home %s: %w", home, err)
	}

	path := filepath.Join(home, receiptsFileName)
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, encoded, 0o600); err != nil {
		return fmt.Errorf("write mcp receipts: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("replace mcp receipts: %w", err)
	}
	return nil
}

// WorkspaceKey is how one working directory is named in the receipts.
//
// It is the absolute, cleaned path. A worktree and its main checkout are
// deliberately different keys: the same declaration approved in one is not the
// same decision as approving it in the other.
func WorkspaceKey(cwd string) string {
	trimmed := strings.TrimSpace(cwd)
	if trimmed == "" {
		if resolved, err := os.Getwd(); err == nil {
			return filepath.Clean(resolved)
		}
		return ""
	}
	if absolute, err := filepath.Abs(trimmed); err == nil {
		return filepath.Clean(absolute)
	}
	return filepath.Clean(trimmed)
}

// fingerprintFields is everything that decides what a server executes, in the
// order the hash sees it.
//
// It is a struct rather than a map so a new field cannot silently change the
// hash of an existing declaration: adding one here is a deliberate act, and it
// invalidates every receipt, which is the safe direction.
type fingerprintFields struct {
	Type    string            `json:"type"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

// fingerprint hashes the fields.
//
// JSON of a struct is deterministic, and encoding/json sorts map keys, so two
// declarations that differ only in the order env or headers were written hash
// the same: a reader reformatting the file is not asked to approve it again.
func fingerprint(fields fingerprintFields) string {
	encoded, err := json.Marshal(fields)
	if err != nil {
		// None of these fields can fail to encode. If one ever does, the empty
		// hash matches no receipt, so the declaration stays unapproved.
		return ""
	}

	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
