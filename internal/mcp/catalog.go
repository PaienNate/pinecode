package mcp

import "encoding/json"

// Catalog is what one connection offers, kept as our own type so the rest of the
// package never depends on a protocol library's shapes.
//
// It is also what survives a dropped connection: a server that listed its tools
// once keeps answering with them while it reconnects, because a model that was
// told it could call a tool should not be told a minute later that the tool
// never existed.
type Catalog struct {
	// Tools are the tools the server listed, in the order it listed them.
	Tools []ToolInfo
	// Instructions is what the server said at handshake about how to use it,
	// empty when it said nothing.
	Instructions string
}

// ToolInfo is one tool a server listed.
//
// The annotations are resolved here rather than carried as a nullable struct:
// a real server omits them (GoLand's MCP server sends none at all), so every
// consumer would otherwise repeat the nil check.
type ToolInfo struct {
	// Server is the declaration's name, which prefixes the tool name.
	Server string
	// Name is the tool's own name, exactly as the server sent it.
	Name string
	// Description is what the model is told the tool does.
	Description string
	// Schema is the JSON Schema of the arguments, as the server sent it.
	Schema json.RawMessage
	// ReadOnly and Idempotent come from the tool's annotations and decide
	// whether a batch of calls may run together.
	ReadOnly   bool
	Idempotent bool
}

// Allows reports whether this tool may be offered at all.
//
// A tool with no name, or one whose name cannot survive sanitizing into an empty
// string, is dropped: it could not be called back.
func (t ToolInfo) Allows() bool {
	return normalizeName(t.Name) != "" && t.Server != ""
}

// Filter applies the declaration's disabledTools list and drops tools that do
// not satisfy Allows() even when disabled is empty.
func (c Catalog) Filter(disabled []string) Catalog {
	kept := make([]ToolInfo, 0, len(c.Tools))
	for _, tool := range c.Tools {
		if !tool.Allows() {
			continue
		}
		skip := false
		for _, name := range disabled {
			if name == tool.Name {
				skip = true
				break
			}
		}
		if !skip {
			kept = append(kept, tool)
		}
	}

	out := c
	out.Tools = kept
	return out
}
