package tooling

import (
	"errors"
	"fmt"
	"strings"
)

// Pick names the MCP tools a role wants: one tool of one server, or a whole
// server ("*").
//
// It lives here, in the package both the config and the MCP pool can import,
// because the two sides must agree on one shape: a pick parsed out of YAML is
// the value the adapter filters a catalog with, with no conversion in between
// that could disagree.
//
// It is matched against the (server, tool) pair a server declares, never against
// the composed tool name: mcp.ToolName glues the halves with an underscore and
// shortens long names with a hash, and that package promises nothing parses the
// result back. Matching the composed name would let "demo/tool" and
// "demo_x/tool" pass for each other.
type Pick struct {
	// Server is the declaration's name.
	Server string
	// Tool is the tool's own name, or "*" for every tool the server declares.
	Tool string
}

// ParsePick reads one configured entry: "server/tool" or "server/*".
//
// Both halves are compared exactly as the server declared them, so the entry is
// readable in a config file and needs no escaping.
func ParsePick(value string) (Pick, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return Pick{}, errors.New("mcp pick: empty entry")
	}

	server, tool, ok := strings.Cut(trimmed, "/")
	server = strings.TrimSpace(server)
	tool = strings.TrimSpace(tool)
	if !ok || server == "" || tool == "" {
		return Pick{}, fmt.Errorf("mcp pick %q: want server/tool or server/*", trimmed)
	}

	// One separator, exactly. A second slash means the entry was written as
	// something else — a path, a paste, a typo — and guessing which half was
	// meant to be the tool would whitelist a tool nobody named.
	if strings.Contains(tool, "/") {
		return Pick{}, fmt.Errorf("mcp pick %q: the tool half may not contain %q", trimmed, "/")
	}

	return Pick{Server: server, Tool: tool}, nil
}

// ParsePicks reads a configured list, reporting the first entry that does not
// parse and naming it.
func ParsePicks(values []string) ([]Pick, error) {
	if len(values) == 0 {
		return nil, nil
	}

	picks := make([]Pick, 0, len(values))
	for _, value := range values {
		pick, err := ParsePick(value)
		if err != nil {
			return nil, err
		}
		picks = append(picks, pick)
	}
	return picks, nil
}

// Matches reports whether this pick names the tool a server declared.
func (p Pick) Matches(server, tool string) bool {
	if p.Server != server {
		return false
	}
	return p.Tool == "*" || p.Tool == tool
}
