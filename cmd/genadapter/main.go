// Command genadapter emits the TypeScript route table the UI's contract client
// is built from.
//
// The generated heyapi SDK is flat (one exported function per operation), while
// the app calls a nested, namespaced API (session.message.list, file.read, ...).
// The names come from the UI's own client, not from the OpenAPI operation ids:
// the two disagree for a handful of operations (fs/find is file.find there, and
// session-scoped message and permission calls hang off their own namespaces).
//
// So this tool joins both sides on method + path: the UI client supplies the
// name, the served document supplies the parameters.
//
//	go run ./cmd/genadapter
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

type Doc struct {
	Paths map[string]map[string]*Operation `json:"paths"`
}

type Operation struct {
	OperationID string       `json:"operationId"`
	Parameters  []*Parameter `json:"parameters"`
	RequestBody *struct {
		Content map[string]json.RawMessage `json:"content"`
	} `json:"requestBody"`
}

type Parameter struct {
	Name string `json:"name"`
	In   string `json:"in"`
}

// call is one entry parsed out of the UI client: the name the app uses and the
// request it maps to.
type call struct {
	key    string
	method string
	path   string
}

// entry is one operation joined from both sides.
type entry struct {
	key          string
	sdkFn        string
	responseType string
	method       string
	path         string
	pathParams   []string
	queryParams  []string
	hasBody      bool
	operationID  string
}

func main() {
	var (
		docPath   = flag.String("doc", "ui/openapi.huma.json", "served OpenAPI document")
		client    = flag.String("client", "ui/packages/client/src/promise/generated/client.ts", "UI client to take names from")
		typesFile = flag.String("types", "ui/packages/client/src/contract/types.gen.ts", "generated types to check names against")
		out       = flag.String("out", "ui/packages/client/src/heyapi-adapter/routes.gen.ts", "file to write")
	)
	flag.Parse()

	var doc Doc
	raw, err := os.ReadFile(*docPath)
	if err != nil {
		fail("read %s: %v", *docPath, err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		fail("parse %s: %v", *docPath, err)
	}

	names, err := parseClient(*client)
	if err != nil {
		fail("%v", err)
	}

	available, err := typeNames(*typesFile)
	if err != nil {
		fail("read %s: %v", *typesFile, err)
	}

	var entries []entry
	for path, methods := range doc.Paths {
		for method, op := range methods {
			if op == nil || op.OperationID == "" {
				continue
			}
			e := entry{
				key:          appKey(names, method, path),
				sdkFn:        camel(op.OperationID),
				responseType: responseTypeName(op, available),
				method:       strings.ToUpper(method),
				path:         path,
				operationID:  op.OperationID,
			}
			if e.key == "" {
				// No client counterpart: fall back to the operation id so the
				// operation is still reachable.
				e.key = op.OperationID
			}
			for _, p := range op.Parameters {
				switch p.In {
				case "path":
					e.pathParams = append(e.pathParams, p.Name)
				case "query":
					e.queryParams = append(e.queryParams, p.Name)
				}
			}
			sort.Strings(e.pathParams)
			sort.Strings(e.queryParams)
			e.hasBody = op.RequestBody != nil && op.RequestBody.Content["application/json"] != nil
			entries = append(entries, e)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].key < entries[j].key })

	var b strings.Builder
	b.WriteString(header)
	b.WriteString("\n// RouteKey names one operation the way the UI calls it.\n")
	b.WriteString("export type RouteKey =\n")
	for i, e := range entries {
		sep := ""
		if i == len(entries)-1 {
			sep = ";"
		}
		fmt.Fprintf(&b, "\t| %q%s\n", e.key, sep)
	}
	b.WriteString("\n// Route is how one operation's request is split from the flat input the UI\n")
	b.WriteString("// passes: named path and query parameters, everything else is the body.\nexport type Route = {\n")
	b.WriteString("\top: string;\n\tpath: readonly string[];\n\tquery: readonly string[];\n\tbody: boolean;\n};\n\n")
	b.WriteString("export const routes: Record<RouteKey, Route> = {\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "\t%q: { op: %q, path: %s, query: %s, body: %t },\n",
			e.key, e.sdkFn, stringList(e.pathParams), stringList(e.queryParams), e.hasBody)
	}
	b.WriteString("};\n\n")

	// The nested surface the app imports, with the response type of each call.
	b.WriteString("// ContractApi is the nested API the UI calls, mirroring its own client.\n")
	b.WriteString("export type ContractApi = {\n")
	writeTree(&b, buildTree(entries), 1)
	b.WriteString("};\n")

	target := *out
	if err := os.MkdirAll(dirOf(target), 0o755); err != nil {
		fail("mkdir: %v", err)
	}
	if err := os.WriteFile(target, []byte(b.String()), 0o644); err != nil {
		fail("write %s: %v", target, err)
	}
	fmt.Printf("wrote %s: %d routes from %d client calls\n", target, len(entries), len(names))
}

const header = `// Code generated by cmd/genadapter from ui/openapi.huma.json and the UI client. DO NOT EDIT.
//
// It joins the served document (parameters) with the UI's own client (names), so
// the generated heyapi SDK can be called exactly like the client the app already
// uses.

import type * as Contract from "../contract/types.gen";

// Payload is the value a caller asked for.
//
// An answer that also carries a location describes where it happened, so the
// caller is given both. Any other answer is handed over as its payload alone,
// which is what the screens read.
type Payload<R> = R extends { location: unknown }
	? R
	: R extends { cursor: unknown }
		? R
		: R extends { data: infer D }
			? D
			: R
`

var (
	methodRe = regexp.MustCompile(`method:\s*"(\w+)",\s*path:\s*` + "`" + `([^` + "`" + `]+)` + "`")
	nsRe     = regexp.MustCompile(`^(\s+)([A-Za-z]+): \{\s*$`)
	methodFn = regexp.MustCompile(`^(\s+)([A-Za-z]+): \(`)
)

// parseClient reads the UI client's request declarations, which are the
// authority for how the app names each operation.
func parseClient(path string) (map[string]call, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	lines := strings.Split(string(raw), "\n")
	var stack [][2]any // (indent, namespace)
	out := map[string]call{}

	for i, line := range lines {
		if m := nsRe.FindStringSubmatch(line); m != nil {
			indent := len(m[1])
			name := m[2]
			if name == "body" || name == "query" || name == "headers" || name == "socket" {
				continue
			}
			for len(stack) > 0 && stack[len(stack)-1][0].(int) >= indent {
				stack = stack[:len(stack)-1]
			}
			stack = append(stack, [2]any{indent, name})
			continue
		}
		m := methodFn.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		indent := len(m[1])
		var ns []string
		for _, s := range stack {
			if s[0].(int) < indent {
				ns = append(ns, s[1].(string))
			}
		}
		if len(ns) == 0 {
			continue
		}
		tail := strings.Join(lines[i:min(i+14, len(lines))], "\n")
		mm := methodRe.FindStringSubmatch(tail)
		if mm == nil {
			continue
		}
		key := strings.Join(append(ns, m[2]), ".")
		out[methodKey(strings.ToUpper(mm[1]), mm[2])] = call{key: key, method: strings.ToUpper(mm[1]), path: mm[2]}
	}
	return out, nil
}

func appKey(names map[string]call, method, path string) string {
	if c, ok := names[methodKey(strings.ToUpper(method), path)]; ok {
		return c.key
	}
	return ""
}

// methodKey normalises a path so both sides match despite different placeholder
// spellings (${encodeURIComponent(input.sessionID)} versus {sessionID}).
func methodKey(method, path string) string {
	path = strings.ReplaceAll(path, "/*", "/{p}")
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`\$\{[^}]*\}`),
		regexp.MustCompile(`\{[^}]*\}`),
	} {
		path = re.ReplaceAllString(path, "{}")
	}
	return method + " " + path
}

func camel(s string) string {
	parts := splitIdent(s)
	if len(parts) == 0 {
		return s
	}
	var b strings.Builder
	b.WriteString(strings.ToLower(parts[0][:1]) + parts[0][1:])
	for _, p := range parts[1:] {
		b.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	return b.String()
}

func pascal(s string) string {
	var b strings.Builder
	for _, p := range splitIdent(s) {
		b.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	return b.String()
}

func splitIdent(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	})
}

func stringList(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = fmt.Sprintf("%q", s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// tree is the nested namespace shape built from dotted keys.
type tree struct {
	children map[string]*tree
	leaf     string // response type, empty for a namespace
}

func buildTree(entries []entry) *tree {
	root := &tree{children: map[string]*tree{}}
	for _, e := range entries {
		parts := strings.Split(e.key, ".")
		node := root
		for _, p := range parts[:len(parts)-1] {
			if node.children[p] == nil {
				node.children[p] = &tree{children: map[string]*tree{}}
			}
			node = node.children[p]
		}
		node.children[parts[len(parts)-1]] = &tree{leaf: e.responseType}
	}
	return root
}

func writeTree(b *strings.Builder, t *tree, depth int) {
	names := make([]string, 0, len(t.children))
	for n := range t.children {
		names = append(names, n)
	}
	sort.Strings(names)
	ind := strings.Repeat("\t", depth)
	for _, n := range names {
		child := t.children[n]
		if child.leaf != "" {
			fmt.Fprintf(b, "%s%s: (input?: unknown) => Promise<Payload<Contract.%s>>;\n", ind, n, child.leaf)
			continue
		}
		fmt.Fprintf(b, "%s%s: {\n", ind, n)
		writeTree(b, child, depth+1)
		fmt.Fprintf(b, "%s};\n", ind)
	}
}

func dirOf(p string) string {
	if i := strings.LastIndex(p, "/"); i > 0 {
		return p[:i]
	}
	return "."
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "genadapter: "+format+"\n", args...)
	os.Exit(1)
}

// responseTypeName picks the type heyapi gives an operation's answer.
//
// heyapi aliases a JSON answer after the operation. A stream or binary answer
// gets no alias, only its status map, so the entry for 200 is used instead.
func responseTypeName(op *Operation, available map[string]bool) string {
	name := pascal(op.OperationID)
	if available[name+"Response"] {
		return name + "Response"
	}
	return name + "Responses[200]"
}

// typeNames reads the names a generated types file exports.
func typeNames(path string) (map[string]bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	names := map[string]bool{}
	for _, match := range exportType.FindAllSubmatch(raw, -1) {
		names[string(match[1])] = true
	}
	return names, nil
}

var exportType = regexp.MustCompile(`(?m)^export type (\w+) =`)
