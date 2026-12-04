// Command gencontract turns the frontend's OpenAPI document into Go contract types.
//
// The UI is the authority: its schema is generated from the frontend's own
// protocol, so the backend must shape its JSON exactly like that document says.
// This generator reads ui/openapi.json and writes Go DTOs under api/contract.
//
// Response bodies are the wire format, not an internal model: handlers build
// these structs and huma serialises them.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

type Doc struct {
	Paths      map[string]map[string]*Operation `json:"paths"`
	Components struct {
		Schemas map[string]*Schema `json:"schemas"`
	} `json:"components"`
}

type Operation struct {
	Tags        []string         `json:"tags"`
	OperationID string           `json:"operationId"`
	Summary     string           `json:"summary"`
	Description string           `json:"description"`
	Parameters  []*Parameter     `json:"parameters"`
	RequestBody *RequestBody     `json:"requestBody"`
	Responses   map[string]*Resp `json:"responses"`
}

type Parameter struct {
	Name     string  `json:"name"`
	In       string  `json:"in"`
	Required bool    `json:"required"`
	Schema   *Schema `json:"schema"`
}

type RequestBody struct {
	Required bool                  `json:"required"`
	Content  map[string]*MediaType `json:"content"`
}

type Resp struct {
	Description string                `json:"description"`
	Content     map[string]*MediaType `json:"content"`
}

type MediaType struct {
	Schema *Schema `json:"schema"`
}

type Schema struct {
	Ref                  string             `json:"$ref"`
	Type                 any                `json:"type"`
	Properties           map[string]*Schema `json:"properties"`
	Required             []string           `json:"required"`
	Items                *Schema            `json:"items"`
	AnyOf                []*Schema          `json:"anyOf"`
	OneOf                []*Schema          `json:"oneOf"`
	AllOf                []*Schema          `json:"allOf"`
	Enum                 []any              `json:"enum"`
	AdditionalProperties any                `json:"additionalProperties"`
	Format               string             `json:"format"`
	Description          string             `json:"description"`
}

// typeName maps an OpenAPI schema name (dots and dashes allowed) to a Go identifier.
func typeName(s string) string {
	var b strings.Builder
	for _, seg := range strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		b.WriteString(upperFirst(seg))
	}
	out := b.String()
	if out == "" {
		return "X"
	}
	if r := rune(out[0]); r >= '0' && r <= '9' {
		out = "X" + out
	}
	return out
}

var acronyms = map[string]string{
	"id": "ID", "ids": "IDs", "url": "URL", "uri": "URI", "urls": "URLs",
	"api": "API", "http": "HTTP", "https": "HTTPS", "json": "JSON", "yaml": "YAML",
	"ttl": "TTL", "usd": "USD", "mcp": "MCP", "vcs": "VCS", "pty": "PTY",
	"rpc": "RPC", "gui": "GUI", "lsp": "LSP", "sse": "SSE", "db": "DB",
	"os": "OS", "ip": "IP", "sql": "SQL", "html": "HTML", "css": "CSS",
	"csp": "CSP", "acl": "ACL", "tls": "TLS", "smtp": "SMTP", "llm": "LLM",
	"dto": "DTO", "uuid": "UUID", "nanoid": "Nanoid", "utf8": "UTF8",
}

// fieldName maps a JSON property name to an exported Go field name.
func fieldName(s string) string {
	if s == "" {
		return "X"
	}
	var words []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		words = append(words, splitCamel(part)...)
	}
	var b strings.Builder
	for _, w := range words {
		if low := strings.ToLower(w); acronyms[low] != "" {
			b.WriteString(acronyms[low])
			continue
		}
		b.WriteString(upperFirst(w))
	}
	out := b.String()
	if out == "" {
		return "X"
	}
	if r := rune(out[0]); r >= '0' && r <= '9' {
		out = "X" + out
	}
	return out
}

// splitCamel breaks "providerID" into ["provider", "ID"] and "firstToken" into
// ["first", "Token"], so acronyms survive into the Go name.
func splitCamel(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	start := 0
	rs := []rune(s)
	for i := 1; i < len(rs); i++ {
		prev, cur := rs[i-1], rs[i]
		if cur >= 'A' && cur <= 'Z' && prev >= 'a' && prev <= 'z' {
			out = append(out, string(rs[start:i]))
			start = i
		}
	}
	out = append(out, string(rs[start:]))
	return out
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	return string(r)
}

type generator struct {
	doc *Doc

	// schemaTypes maps a component schema name to its Go type name.
	schemaTypes map[string]string
	// emitted holds generated type declarations in emission order.
	emitted []string
	// declared records already emitted Go type names, to dedupe inline shapes.
	declared map[string]bool
	// shapes records the canonical JSON each Go type was generated from, so two
	// different inline schemas that land on one name are reported instead of
	// silently merged.
	shapes map[string]string
	// files holds the per-domain operation files built by generateOps.
	files map[string]*opFile
	// origins records where a Go type name came from, to report collisions.
	origins map[string]string
}

const header = `// Code generated by cmd/gencontract from ui/openapi.json. DO NOT EDIT.
//
// These types are the wire contract the web UI expects. Field names, optionality
// and shapes must match the document exactly: the frontend deserialises them
// without a schema check, so a renamed field fails silently in the browser.

package contract
`

func main() {
	var (
		in  = flag.String("in", "ui/openapi.json", "OpenAPI document to read")
		out = flag.String("out", "api/contract", "directory for the generated package")
	)
	flag.Parse()

	raw, err := os.ReadFile(*in)
	if err != nil {
		fail("read %s: %v", *in, err)
	}
	var doc Doc
	if err := json.Unmarshal(raw, &doc); err != nil {
		fail("parse %s: %v", *in, err)
	}

	g := &generator{
		doc:         &doc,
		schemaTypes: map[string]string{},
		declared:    map[string]bool{},
		shapes:      map[string]string{},
		files:       map[string]*opFile{},
		origins:     map[string]string{},
	}

	names := make([]string, 0, len(doc.Components.Schemas))
	for name := range doc.Components.Schemas {
		names = append(names, name)
	}
	sort.Strings(names)

	// Reserve every component name first so references resolve before emission.
	for _, name := range names {
		goName := typeName(name)
		if prev, ok := g.origins[goName]; ok && prev != name {
			fail("schema name collision: %q and %q both map to %q", prev, name, goName)
		}
		g.origins[goName] = name
		g.schemaTypes[name] = goName
	}

	for _, name := range names {
		g.emitComponent(name, doc.Components.Schemas[name])
	}

	var domains int
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fail("mkdir %s: %v", *out, err)
	}
	// Operations first: they may add inline types to the schema file.
	if err := g.generateOps(*out); err != nil {
		fail("%v", err)
	}
	for _, f := range g.files {
		domains += len(f.registrations)
	}
	target := filepath.Join(*out, "schemas_gen.go")
	body := header + "\n" + strings.Join(g.emitted, "\n")
	formatted, err := format.Source([]byte(body))
	if err != nil {
		fail("format generated Go: %v", err)
	}
	if err := os.WriteFile(target, formatted, 0o644); err != nil {
		fail("write %s: %v", target, err)
	}
	fmt.Printf("wrote %s and %d domain files: %d types, %d operations from %d schemas\n",
		target, len(g.files), len(g.emitted), domains, len(names))
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "gencontract: "+format+"\n", args...)
	os.Exit(1)
}

func formatSource(src []byte) ([]byte, error) {
	return format.Source(src)
}

func (g *generator) emitComponent(name string, s *Schema) {
	goName := g.schemaTypes[name]
	g.origins[goName] = name
	if g.declared[goName] {
		return
	}

	desc := comment(s.Description)
	switch {
	case isEnum(s):
		g.declared[goName] = true
		g.emitted = append(g.emitted, g.enumDecl(goName, name, s, desc))
	case s.Type == nil && len(s.AnyOf) == 0 && len(s.OneOf) == 0 && len(s.AllOf) == 0 && s.Ref == "":
		// No shape information at all: free-form JSON.
		g.declared[goName] = true
		g.emitted = append(g.emitted, fmt.Sprintf("%s// %s is unconstrained in the contract.\ntype %s = any\n", desc, name, goName))
	default:
		gt := g.typeOf(s, goName, name)
		if gt == goName {
			return // emitted as a struct by typeOf
		}
		g.declared[goName] = true
		g.emitted = append(g.emitted, fmt.Sprintf("%s// %s mirrors the contract schema %q.\ntype %s %s\n", desc, name, name, goName, gt))
	}
}

func (g *generator) emitStruct(goName, contractName string, s *Schema, desc string) {
	canon, err := json.Marshal(s)
	if err != nil {
		fail("canonicalise %q: %v", goName, err)
	}
	if prev, ok := g.shapes[goName]; ok {
		if prev != string(canon) {
			fail("type %q would be generated from two different schemas; give the inline shape its own hint", goName)
		}
		return
	}
	g.shapes[goName] = string(canon)
	if g.declared[goName] {
		return
	}
	g.declared[goName] = true

	var b strings.Builder
	b.WriteString(desc)
	if contractName != "" && contractName != goName {
		fmt.Fprintf(&b, "// %s mirrors the contract schema %q.\n", goName, contractName)
	}
	fmt.Fprintf(&b, "type %s struct {\n", goName)

	props := make([]string, 0, len(s.Properties))
	for p := range s.Properties {
		props = append(props, p)
	}
	sort.Strings(props)

	required := map[string]bool{}
	for _, r := range s.Required {
		required[r] = true
	}

	for _, p := range props {
		ps := s.Properties[p]
		field := fieldName(p)
		hint := goName + field
		gt := g.typeOf(ps, hint, hint)
		optional := !required[p]

		if optional && needsPointer(gt) {
			gt = "*" + gt
		}
		tag := p
		if optional && !isSliceOrMap(gt) && !strings.HasPrefix(gt, "*") && gt != "any" {
			// Keep optionality visible even where a pointer would be noise.
			tag = p + ",omitempty"
		} else if optional {
			tag = p + ",omitempty"
		}
		if d := comment(ps.Description); d != "" {
			b.WriteString(d)
		}
		fmt.Fprintf(&b, "\t%s %s `json:%q`\n", field, gt, tag)
	}
	b.WriteString("}\n")
	g.emitted = append(g.emitted, b.String())
}

// typeOf returns the Go type for a schema, emitting named helper types as needed.
// hint names any inline object struct it has to create.
func (g *generator) typeOf(s *Schema, hint, contractName string) string {
	if s == nil {
		return "any"
	}
	if s.Ref != "" {
		name := refName(s.Ref)
		goName, ok := g.schemaTypes[name]
		if !ok {
			fail("reference to unknown schema %q", name)
		}
		return goName
	}

	// A union is only representable when exactly one branch is non-null.
	if len(s.AnyOf) > 0 {
		return g.unionType(s.AnyOf, hint, contractName)
	}
	if len(s.OneOf) > 0 {
		return g.unionType(s.OneOf, hint, contractName)
	}
	if len(s.AllOf) > 0 {
		return g.mergeAllOf(s, hint, contractName)
	}
	if isEnum(s) {
		return "string"
	}

	switch baseType(s) {
	case "string":
		return "string"
	case "boolean":
		return "bool"
	case "integer":
		if s.Format == "int32" {
			return "int32"
		}
		return "int64"
	case "number":
		return "float64"
	case "null":
		return "any"
	case "array":
		if s.Items == nil {
			return "[]any"
		}
		return "[]" + g.typeOf(s.Items, hint+"Item", contractName+"Item")
	case "object":
		if len(s.Properties) > 0 {
			g.emitStruct(hint, contractName, s, comment(s.Description))
			return hint
		}
		if m, ok := s.AdditionalProperties.(map[string]any); ok && len(m) > 0 {
			return "map[string]" + g.typeOf(anyToSchema(m), hint+"Value", contractName+"Value")
		}
		return "map[string]any"
	}
	return "any"
}

func (g *generator) unionType(branches []*Schema, hint, contractName string) string {
	var nonNull []*Schema
	for _, b := range branches {
		if baseType(b) == "null" {
			continue
		}
		nonNull = append(nonNull, b)
	}
	switch len(nonNull) {
	case 0:
		return "any"
	case 1:
		return g.typeOf(nonNull[0], hint, contractName)
	}
	// Several distinct shapes with no discriminator we can rely on: keep the
	// payload as raw JSON rather than inventing a wrong struct.
	return "any"
}

func (g *generator) mergeAllOf(s *Schema, hint, contractName string) string {
	merged := &Schema{Properties: map[string]*Schema{}, Required: s.Required}
	for _, part := range s.AllOf {
		if part.Ref != "" {
			name := refName(part.Ref)
			target := g.doc.Components.Schemas[name]
			if target == nil {
				fail("allOf reference to unknown schema %q", name)
			}
			for k, v := range target.Properties {
				merged.Properties[k] = v
			}
			merged.Required = append(merged.Required, target.Required...)
			continue
		}
		for k, v := range part.Properties {
			merged.Properties[k] = v
		}
		merged.Required = append(merged.Required, part.Required...)
	}
	if len(merged.Properties) == 0 {
		return "any"
	}
	g.emitStruct(hint, contractName, merged, comment(s.Description))
	return hint
}

func (g *generator) enumDecl(goName, contractName string, s *Schema, desc string) string {
	var b strings.Builder
	b.WriteString(desc)
	fmt.Fprintf(&b, "// %s lists the %q values.\ntype %s string\n\nconst (\n", goName, contractName, goName)
	for _, v := range s.Enum {
		str, ok := v.(string)
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "\t%s%s %s = %q\n", goName, fieldName(str), goName, str)
	}
	b.WriteString(")\n")
	return b.String()
}

func refName(ref string) string {
	const marker = "#/components/schemas/"
	if i := strings.LastIndex(ref, marker); i >= 0 {
		return ref[i+len(marker):]
	}
	return ref
}

// baseType normalises `type`, which OpenAPI allows as a string or a list.
func baseType(s *Schema) string {
	switch t := s.Type.(type) {
	case string:
		return t
	case []any:
		for _, v := range t {
			if str, ok := v.(string); ok && str != "null" {
				return str
			}
		}
		if len(t) > 0 {
			if str, ok := t[0].(string); ok {
				return str
			}
		}
	}
	return ""
}

func isEnum(s *Schema) bool {
	return len(s.Enum) > 0 && baseType(s) == "string" && len(s.Properties) == 0
}

func needsPointer(goType string) bool {
	if isSliceOrMap(goType) || goType == "any" || strings.HasPrefix(goType, "*") {
		return false
	}
	return true
}

func isSliceOrMap(goType string) bool {
	return strings.HasPrefix(goType, "[]") || strings.HasPrefix(goType, "map[")
}

func anyToSchema(v map[string]any) *Schema {
	b, err := json.Marshal(v)
	if err != nil {
		return &Schema{}
	}
	var s Schema
	if err := json.Unmarshal(b, &s); err != nil {
		return &Schema{}
	}
	return &s
}

// comment renders a description as Go doc comment lines.
func comment(desc string) string {
	desc = strings.TrimSpace(desc)
	if desc == "" {
		return ""
	}
	var b strings.Builder
	for _, line := range strings.Split(desc, "\n") {
		b.WriteString("// ")
		b.WriteString(strings.TrimSpace(line))
		b.WriteString("\n")
	}
	return b.String()
}
