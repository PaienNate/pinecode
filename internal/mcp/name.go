package mcp

import (
	"fmt"
	"hash/fnv"
	"strings"
)

// maxToolNameLength is the ceiling a provider accepts for a function name.
//
// OpenAI's own validator refuses anything longer, and the gateways that wrap it
// copy the rule, so a name that exceeds it would make an otherwise fine turn
// fail at the provider with an error that names no tool.
const maxToolNameLength = 64

// toolNameSeparator joins a server to its tool.
//
// One underscore, not two: two is what a string-sniffing implementation uses to
// recognize its own tools, and the moment a name can be recognized by its text,
// a native tool whose name happens to contain the marker is misrouted. Here the
// name is composed once, when the tool is registered, and no code ever parses it
// back.
const toolNameSeparator = "_"

// normalizeName keeps what a function name may contain and replaces the rest.
//
// Tool names in the wild carry dots, spaces, colons and slashes (GoLand's MCP
// server and most others do not, but the spec allows it), and every provider
// rejects those.
func normalizeName(value string) string {
	var out strings.Builder
	out.Grow(len(value))

	for _, char := range value {
		switch {
		case char >= 'a' && char <= 'z',
			char >= 'A' && char <= 'Z',
			char >= '0' && char <= '9',
			char == '_', char == '-':
			out.WriteRune(char)
		default:
			out.WriteByte('_')
		}
	}

	return out.String()
}

// ToolName is the name this server's tool is registered under.
//
// Two long names can shorten to the same prefix, so the tail carries a hash of
// the whole name: the result is unique per (server, tool) without a lookup table,
// and stable across runs, which is what keeps the model's prompt cache valid.
func ToolName(server, tool string) string {
	name := normalizeName(server) + toolNameSeparator + normalizeName(tool)
	// Providers such as Gemini require function names to start with a letter
	// or underscore; prefix names starting with a digit or hyphen.
	if name != "" {
		c := name[0]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !isLetter && c != '_' {
			name = "mcp_" + name
		}
	}
	if len(name) <= maxToolNameLength {
		return name
	}

	digest := fnv.New32a()
	_, _ = digest.Write([]byte(server))
	_, _ = digest.Write([]byte{0})
	_, _ = digest.Write([]byte(tool))

	suffix := fmt.Sprintf("_%04x", digest.Sum32()&0xffff)
	return name[:maxToolNameLength-len(suffix)] + suffix
}
