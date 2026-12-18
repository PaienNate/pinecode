// Package codemode implements an embedded, pure-Go QuickJS sandbox for
// Pi-style Code Mode tool orchestration.
//
// Instead of dumping dozens of tool JSON Schemas into every LLM turn, Codemode
// exposes two lightweight meta-tools (`codemode_search` and `execute`) and
// binds the underlying tools as async JavaScript functions inside an isolated,
// zero-capability QuickJS runtime. Scripts may compose calls with `async/await`
// and `Promise.all`, filter/aggregate intermediate payloads in JS, and return
// only the concise final result to the model context.
package codemode

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"

	piagent "github.com/PaienNate/pineagent"
)

// NamespacedTool may be implemented by an AgentTool (such as an MCP adapter)
// to expose its logical namespace and method name cleanly without requiring
// callers to reverse-parse flattened wire names.
type NamespacedTool interface {
	ToolNamespace() (namespace, method string)
}

// ToolEntry is one tool indexed inside a Codemode sandbox catalog.
type ToolEntry struct {
	Tool        piagent.AgentTool
	RawName     string
	Namespace   string
	Method      string
	JSNamespace string
	JSMethod    string
	DisplayTool string
	CallExpr    string
	Description string
	TypeScript  string
}

// Catalog holds the deterministic, read-only index of tools available inside a
// Codemode sandbox for one session turn.
type Catalog struct {
	entries    []ToolEntry
	namespaces []namespaceInfo
}

type namespaceInfo struct {
	name   string
	jsName string
	count  int
}

// jsReservedGlobals are identifiers we never overwrite at the global scope so
// scripts can always rely on standard ES2023 built-ins and our own namespaces.
var jsReservedGlobals = map[string]bool{
	"Array": true, "ArrayBuffer": true, "BigInt": true, "Boolean": true,
	"DataView": true, "Date": true, "Error": true, "EvalError": true,
	"Float32Array": true, "Float64Array": true, "Function": true,
	"Infinity": true, "Int8Array": true, "Int16Array": true, "Int32Array": true,
	"Intl": true, "JSON": true, "Map": true, "Math": true, "NaN": true,
	"Number": true, "Object": true, "Promise": true, "Proxy": true,
	"RangeError": true, "ReferenceError": true, "Reflect": true, "RegExp": true,
	"Set": true, "String": true, "Symbol": true, "SyntaxError": true,
	"TypeError": true, "URIError": true, "Uint8Array": true, "Uint16Array": true,
	"Uint32Array": true, "WeakMap": true, "WeakSet": true,
	"console": true, "decodeURI": true, "decodeURIComponent": true,
	"encodeURI": true, "encodeURIComponent": true, "eval": true,
	"globalThis": true, "isFinite": true, "isNaN": true, "mcp": true,
	"parseFloat": true, "parseInt": true, "tools": true, "undefined": true,
	// JS keywords
	"await": true, "break": true, "case": true, "catch": true, "class": true,
	"const": true, "continue": true, "debugger": true, "default": true,
	"delete": true, "do": true, "else": true, "enum": true, "export": true,
	"extends": true, "false": true, "finally": true, "for": true,
	"function": true, "if": true, "import": true, "in": true, "instanceof": true,
	"let": true, "new": true, "null": true, "return": true, "super": true,
	"switch": true, "this": true, "throw": true, "true": true, "try": true,
	"typeof": true, "var": true, "void": true, "while": true, "with": true,
	"yield": true,
}

// NewCatalog builds a deterministic Catalog from the supplied tools.
func NewCatalog(tools []piagent.AgentTool) *Catalog {
	if len(tools) == 0 {
		return &Catalog{}
	}

	entries := make([]ToolEntry, 0, len(tools))
	seenRaw := make(map[string]struct{}, len(tools))
	nsCounts := make(map[string]int)
	nsJS := make(map[string]string)

	for _, tool := range tools {
		if tool == nil {
			continue
		}
		rawName := strings.TrimSpace(tool.Name())
		if rawName == "" {
			continue
		}
		if _, dup := seenRaw[rawName]; dup {
			continue
		}
		seenRaw[rawName] = struct{}{}

		var ns, method string
		if nt, ok := tool.(NamespacedTool); ok {
			ns, method = nt.ToolNamespace()
			ns = strings.TrimSpace(ns)
			method = strings.TrimSpace(method)
		}

		entry := ToolEntry{
			Tool:        tool,
			RawName:     rawName,
			Namespace:   ns,
			Description: strings.TrimSpace(tool.Description()),
			TypeScript:  SchemaToTS(tool.Parameters()),
		}

		if ns != "" && method != "" {
			entry.Method = method
			entry.JSNamespace = SanitizeJSIdent(ns, "ns")
			entry.JSMethod = SanitizeJSIdent(method, "call")
			entry.DisplayTool = ns + "." + method
			entry.CallExpr = "mcp." + entry.JSNamespace + "." + entry.JSMethod
			nsCounts[ns]++
			nsJS[ns] = entry.JSNamespace
		} else {
			entry.Method = rawName
			entry.JSMethod = SanitizeJSIdent(rawName, "tool")
			entry.DisplayTool = rawName
			if !jsReservedGlobals[entry.JSMethod] {
				entry.CallExpr = entry.JSMethod
			} else {
				entry.CallExpr = "tools." + entry.JSMethod
			}
			nsCounts["tools"]++
			nsJS["tools"] = "tools"
		}

		entries = append(entries, entry)
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].DisplayTool < entries[j].DisplayTool
	})

	namespaces := make([]namespaceInfo, 0, len(nsCounts))
	for name, count := range nsCounts {
		namespaces = append(namespaces, namespaceInfo{
			name:   name,
			jsName: nsJS[name],
			count:  count,
		})
	}
	sort.Slice(namespaces, func(i, j int) bool {
		if namespaces[i].name == "tools" {
			return true
		}
		if namespaces[j].name == "tools" {
			return false
		}
		return namespaces[i].name < namespaces[j].name
	})

	return &Catalog{
		entries:    entries,
		namespaces: namespaces,
	}
}

// Len returns the number of tools indexed in the catalog.
func (c *Catalog) Len() int {
	if c == nil {
		return 0
	}
	return len(c.entries)
}

// Entries returns a copy of all catalog entries in deterministic order.
func (c *Catalog) Entries() []ToolEntry {
	if c == nil || len(c.entries) == 0 {
		return nil
	}
	out := make([]ToolEntry, len(c.entries))
	copy(out, c.entries)
	return out
}

// NamespaceSummary renders a compact one-line summary of available namespaces
// for inclusion in tool descriptions (e.g. "tools (18), mcp.github (12)").
func (c *Catalog) NamespaceSummary() string {
	if c == nil || len(c.namespaces) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(c.namespaces))
	for _, ns := range c.namespaces {
		label := "mcp." + ns.jsName
		if ns.name == "tools" {
			label = "tools (built-ins)"
		}
		parts = append(parts, fmt.Sprintf("%s (%d)", label, ns.count))
	}
	return strings.Join(parts, ", ")
}

// Search matches catalog entries by whitespace-separated keywords across tool
// name, namespace, method, and description, with an optional namespace filter.
func (c *Catalog) Search(query, namespace string, limit int) []ToolEntry {
	if c == nil || len(c.entries) == 0 {
		return nil
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}

	nsFilter := strings.ToLower(strings.TrimSpace(namespace))
	nsFilter = strings.TrimPrefix(nsFilter, "mcp.")
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))

	type scored struct {
		entry ToolEntry
		score int
	}
	matches := make([]scored, 0, len(c.entries))
	for _, entry := range c.entries {
		if nsFilter != "" {
			if nsFilter == "tools" {
				if entry.Namespace != "" {
					continue
				}
			} else if !strings.EqualFold(entry.Namespace, nsFilter) && !strings.EqualFold(entry.JSNamespace, nsFilter) {
				continue
			}
		}

		if len(terms) == 0 {
			matches = append(matches, scored{entry: entry, score: 1})
			continue
		}

		nameLower := strings.ToLower(entry.DisplayTool + " " + entry.RawName + " " + entry.CallExpr)
		descLower := strings.ToLower(entry.Description)
		score := 0
		matchedAll := true
		for _, term := range terms {
			switch {
			case strings.Contains(nameLower, term):
				score += 4
			case strings.Contains(descLower, term):
				score += 1
			default:
				matchedAll = false
			}
			if !matchedAll {
				break
			}
		}
		if matchedAll {
			matches = append(matches, scored{entry: entry, score: score})
		}
	}

	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].entry.DisplayTool < matches[j].entry.DisplayTool
	})

	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]ToolEntry, len(matches))
	for i, m := range matches {
		out[i] = m.entry
	}
	return out
}

// SanitizeJSIdent turns an arbitrary MCP server or tool name into a valid
// JavaScript identifier (replacing punctuation/spaces with `_` and prefixing
// leading digits).
func SanitizeJSIdent(raw, fallback string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for i, r := range trimmed {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_', r == '$':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			if i == 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r)
		case unicode.IsLetter(r):
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return fallback
	}
	return out
}

// SchemaToTS converts a JSON Schema into a concise TypeScript type expression
// for `codemode_search` results so the LLM can write accurate tool calls
// without consuming full verbose JSON Schema prose.
func SchemaToTS(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "Record<string, unknown>"
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil || len(schema) == 0 {
		return "Record<string, unknown>"
	}
	return renderSchemaNode(schema, 0)
}

const maxSchemaDepth = 4

func renderSchemaNode(node map[string]any, depth int) string {
	if depth >= maxSchemaDepth || len(node) == 0 {
		return "unknown"
	}

	if rawEnum, ok := node["enum"].([]any); ok && len(rawEnum) > 0 {
		parts := make([]string, 0, len(rawEnum))
		for _, item := range rawEnum {
			encoded, err := json.Marshal(item)
			if err != nil {
				continue
			}
			parts = append(parts, string(encoded))
		}
		if len(parts) > 0 {
			return strings.Join(parts, " | ")
		}
	}

	for _, unionKey := range []string{"anyOf", "oneOf"} {
		if variants, ok := node[unionKey].([]any); ok && len(variants) > 0 {
			parts := make([]string, 0, len(variants))
			for _, v := range variants {
				if sub, ok := v.(map[string]any); ok {
					parts = append(parts, renderSchemaNode(sub, depth+1))
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, " | ")
			}
		}
	}

	typ, _ := node["type"].(string)
	if typ == "" {
		if _, hasProps := node["properties"]; hasProps {
			typ = "object"
		} else if _, hasItems := node["items"]; hasItems {
			typ = "array"
		}
	}

	switch typ {
	case "string":
		return "string"
	case "number", "integer":
		return "number"
	case "boolean":
		return "boolean"
	case "null":
		return "null"
	case "array":
		if items, ok := node["items"].(map[string]any); ok {
			elem := renderSchemaNode(items, depth+1)
			if strings.Contains(elem, " | ") {
				return "(" + elem + ")[]"
			}
			return elem + "[]"
		}
		return "unknown[]"
	case "object":
		props, _ := node["properties"].(map[string]any)
		if len(props) == 0 {
			if addProps, ok := node["additionalProperties"].(map[string]any); ok {
				return "Record<string, " + renderSchemaNode(addProps, depth+1) + ">"
			}
			return "Record<string, unknown>"
		}
		required := make(map[string]bool)
		if reqList, ok := node["required"].([]any); ok {
			for _, r := range reqList {
				if s, ok := r.(string); ok {
					required[s] = true
				}
			}
		}
		keys := make([]string, 0, len(props))
		for k := range props {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		fields := make([]string, 0, len(keys))
		for _, k := range keys {
			sub, _ := props[k].(map[string]any)
			opt := "?"
			if required[k] {
				opt = ""
			}
			keyExpr := k
			if !isSimpleTSKey(k) {
				encoded, _ := json.Marshal(k)
				keyExpr = string(encoded)
			}
			field := fmt.Sprintf("%s%s: %s", keyExpr, opt, renderSchemaNode(sub, depth+1))
			if desc, ok := sub["description"].(string); ok && depth == 0 {
				if short := conciseDescription(desc, 96); short != "" {
					field += " /* " + short + " */"
				}
			}
			fields = append(fields, field)
		}
		if depth == 0 && len(fields) > 1 {
			return "{\n  " + strings.Join(fields, ";\n  ") + ";\n}"
		}
		return "{ " + strings.Join(fields, "; ") + " }"
	default:
		return "unknown"
	}
}

func isSimpleTSKey(k string) bool {
	if k == "" {
		return false
	}
	for i, r := range k {
		if i == 0 && r >= '0' && r <= '9' {
			return false
		}
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '$' {
			return false
		}
	}
	return true
}

func conciseDescription(desc string, maxLen int) string {
	s := strings.Join(strings.Fields(desc), " ")
	s = strings.ReplaceAll(s, "*/", "* /")
	if len(s) <= maxLen {
		return s
	}
	return strings.TrimSpace(s[:maxLen-1]) + "…"
}
