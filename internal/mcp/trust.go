package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// A workspace's own mcp.json travels with the checkout, so its rows are code that
// arrived with a clone: "command" may be anything. Approval is therefore per
// declaration and per workspace, and it is a receipt rather than a flag:
// approving a row approves exactly that row, and editing the command, the
// arguments, the environment or the URL invalidates the approval because the
// fingerprint no longer matches.
//
// The receipts themselves live in the store (store.go), not in a file beside the
// checkout, because the checkout is the thing that must not be able to change its
// own answer.

// WorkspaceKey is how one working directory is named in the stored state.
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
// It is a struct rather than a map so a new field cannot silently change the hash
// of an existing declaration: adding one here is a deliberate act, and it
// invalidates every receipt, which is the safe direction.
//
// disabled and disabledTools are deliberately absent: switching a tool off is not
// a change to what would run, and asking for approval again every time a reader
// trims the tool list would make the gate noise.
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
// declarations that differ only in the order env or headers were written hash the
// same: a reader reformatting the file is not asked to approve it again.
func fingerprint(fields fingerprintFields) string {
	encoded, err := json.Marshal(fields)
	if err != nil {
		// None of these fields can fail to encode. If one ever does, the empty hash
		// matches no receipt, so the declaration stays unapproved.
		return ""
	}

	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
