// Package routegen emits the TypeScript route table the UI's contract client is
// built from.
//
// The heyapi SDK is flat (one exported function per operation) while the app
// calls a nested, namespaced API. The namespace path is derived from the
// operation id itself — SessionMessageList reads as session.message.list — so
// the served document is the only authority for names as well as shapes.
package routegen

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

// Defaults used by this repository's generate chain.
const (
	DefaultDoc   = "ui/openapi.huma.json"
	DefaultTypes = "ui/packages/client/src/heyapi/types.gen.ts"
	DefaultOut   = "ui/packages/client/src/heyapi-adapter/routes.gen.ts"
)

type document struct {
	Paths      map[string]map[string]*operation `json:"paths"`
	Components struct {
		Schemas map[string]json.RawMessage `json:"schemas"`
	} `json:"components"`
}

type operation struct {
	OperationID string       `json:"operationId"`
	Parameters  []*parameter `json:"parameters"`
	RequestBody *struct {
		Content map[string]json.RawMessage `json:"content"`
	} `json:"requestBody"`
	Responses map[string]*response `json:"responses"`
}

type response struct {
	Content map[string]*media `json:"content"`
}

type media struct {
	Schema json.RawMessage `json:"schema"`
}

type parameter struct {
	Name string `json:"name"`
	In   string `json:"in"`
}

// entry is one operation as the UI calls it.
type entry struct {
	key                       string
	sdkFn                     string
	responseType              string
	inputType                 string
	pathParams                []string
	queryParams               []string
	hasBody                   bool
	binaryInput, binaryOutput bool
	unwrap                    bool
}

// resolve follows a single $ref into the document's component schemas.
func (d *document) resolve(s map[string]any) map[string]any {
	ref, _ := s["$ref"].(string)
	if ref == "" || s["properties"] != nil {
		return s
	}
	raw, ok := d.Components.Schemas[ref[strings.LastIndex(ref, "/")+1:]]
	if !ok {
		return s
	}
	var next map[string]any
	if json.Unmarshal(raw, &next) != nil {
		return s
	}
	return d.resolve(next)
}

// unwraps reports whether the 200 body is the contract's single-value envelope:
// an object whose only property is `data`, holding something that is not a list.
//
// Lists keep the envelope, because a page carries its cursor beside `data` and
// callers read both. A single value does not, so the thin client returns the
// payload the UI works with rather than the wrapper the contract ships.
func (d *document) unwraps(op *operation) bool {
	r := op.Responses["200"]
	if r == nil || r.Content["application/json"] == nil || r.Content["application/json"].Schema == nil {
		return false
	}
	var s map[string]any
	if json.Unmarshal(r.Content["application/json"].Schema, &s) != nil {
		return false
	}
	props, _ := d.resolve(s)["properties"].(map[string]any)
	if len(props) != 1 {
		return false
	}
	value, ok := props["data"].(map[string]any)
	if !ok {
		return false
	}
	kind, _ := d.resolve(value)["type"].(string)
	return kind != "array"
}

// Run reads the served document and the generated types, then writes the route
// table the adapter is built from.
func Run(docPath, typesFile, out string) error {
	raw, err := os.ReadFile(docPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", docPath, err)
	}
	var doc document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("parse %s: %w", docPath, err)
	}

	available, err := typeNames(typesFile)
	if err != nil {
		return fmt.Errorf("read %s: %w", typesFile, err)
	}

	var entries []entry
	for _, methods := range doc.Paths {
		for _, op := range methods {
			if op == nil || op.OperationID == "" {
				continue
			}
			e := entry{
				key:    keyFromOperationID(op.OperationID),
				sdkFn:  camel(op.OperationID),
				unwrap: doc.unwraps(op),
			}
			e.inputType = pascal(op.OperationID) + "Data"
			e.responseType = responseTypeName(op, available, e.unwrap)
			if e.key == "" {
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
			e.binaryInput = op.RequestBody != nil && op.RequestBody.Content["application/octet-stream"] != nil
			if e.hasBody {
				if err := doc.checkParamBodyCollision(op.OperationID, e.pathParams, e.queryParams, op.RequestBody.Content["application/json"]); err != nil {
					return err
				}
			}
			if r := op.Responses["200"]; r != nil {
				e.binaryOutput = r.Content["application/octet-stream"] != nil
			}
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
	b.WriteString("\top: string;\n\tpath: readonly string[];\n\tquery: readonly string[];\n\tbody: boolean;\n\tbinaryInput?: boolean;\n\tbinaryOutput?: boolean;\n\t/** The 200 body is the contract's single-value `{ data }` envelope; the call returns its payload. */\n\tunwrap: boolean;\n};\n\n")
	b.WriteString("export const routes: Record<RouteKey, Route> = {\n")
	for _, e := range entries {
		extra := ""
		if e.binaryInput {
			extra += ", binaryInput: true"
		}
		if e.binaryOutput {
			extra += ", binaryOutput: true"
		}
		fmt.Fprintf(&b, "\t%q: { op: %q, path: %s, query: %s, body: %t, unwrap: %t%s },\n",
			e.key, e.sdkFn, stringList(e.pathParams), stringList(e.queryParams), e.hasBody || e.binaryInput, e.unwrap, extra)
	}
	b.WriteString("};\n\n")

	// The nested surface the app imports, with the response type of each call.
	b.WriteString("// ContractApi is the nested API the UI calls, mirroring its own client.\n")
	b.WriteString("export type ContractApi = {\n")
	writeTree(&b, buildTree(entries), 1)
	b.WriteString("};\n")

	if err := os.MkdirAll(dirOf(out), 0o755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", out, err)
	}
	fmt.Printf("wrote %s: %d routes\n", out, len(entries))
	return nil
}

const header = `// Code generated by go run . --gen-adapter from ui/openapi.huma.json. DO NOT EDIT.
//
// Names come from the OpenAPI operation id, so the served document is the only
// authority here: SessionMessageList becomes session.message.list.

import type * as HeyApi from "../heyapi/types.gen";

/** What a call site may pass besides the request itself. */
export type CallOptions = { headers?: HeadersInit; signal?: AbortSignal };
type Data = { path?: unknown; query?: unknown; body?: unknown };
type Part<T> = [NonNullable<T>] extends [never] ? {} : NonNullable<T>;
type WireQuery<T> = { [K in keyof T]: T[K] | (K extends "limit" | "context" ? number : K extends "archived" | "descendants" ? boolean : K extends "parentID" ? null : never) };
type Query<T> = WireQuery<Omit<T, "location[directory]">> & ("location[directory]" extends keyof T ? { location?: { directory?: string } } : {});
export type FlatInput<D extends Data> = Part<D["path"]> & Query<Part<D["query"]>> & ([NonNullable<D["body"]>] extends [never] ? {} : NonNullable<D["body"]> extends Blob ? { payload: NonNullable<D["body"]> } : Part<D["body"]>);
type Operation<D extends Data, R> = keyof FlatInput<D> extends never
  ? (options?: CallOptions, overrides?: CallOptions) => Promise<R>
  : {} extends FlatInput<D> ? (input?: FlatInput<D>, options?: CallOptions) => Promise<R>
  : (input: FlatInput<D>, options?: CallOptions) => Promise<R>;

`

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
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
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
	leaf     *entry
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
		node.children[parts[len(parts)-1]] = &tree{leaf: &e}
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
		if child.leaf != nil {
			r := "HeyApi." + child.leaf.responseType
			if child.leaf.binaryOutput {
				r = "Uint8Array<ArrayBuffer>"
			}
			fmt.Fprintf(b, "%s%s: Operation<HeyApi.%s, %s>;\n", ind, n, child.leaf.inputType, r)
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

// responseTypeName picks the type heyapi gives an operation's answer.
//
// heyapi aliases a JSON answer after the operation. A stream or binary answer
// gets no alias, only its status map, so the entry for 200 is used instead.
func responseTypeName(op *operation, available map[string]bool, unwrap bool) string {
	name := pascal(op.OperationID)
	// An unwrapped call returns the payload the contract put inside `data`, so the
	// type the UI sees is the envelope's inner type, not the envelope.
	if unwrap {
		if available[name+"ResponseBody"] {
			return name + `ResponseBody["data"]`
		}
		if available[name+"Response"] {
			return name + `Response["data"]`
		}
	}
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

// keyFromOperationID is how the app names an operation: the id split into
// namespaces, so SessionMessageList reads as session.message.list.
func keyFromOperationID(id string) string {
	var parts []string
	var current strings.Builder
	for _, r := range id {
		if r >= 'A' && r <= 'Z' {
			if current.Len() > 0 {
				parts = append(parts, current.String())
				current.Reset()
			}
			current.WriteRune(r + ('a' - 'A'))
			continue
		}
		current.WriteRune(r)
	}
	if current.Len() > 0 {
		parts = append(parts, current.String())
	}
	return strings.Join(parts, ".")
}

// checkParamBodyCollision rejects any operation whose flat adapter input would
// silently shadow a JSON body property with a path or query parameter.
func (d *document) checkParamBodyCollision(opID string, pathParams, queryParams []string, rawMedia json.RawMessage) error {
	var m struct {
		Schema map[string]any `json:"schema"`
	}
	if err := json.Unmarshal(rawMedia, &m); err != nil {
		return fmt.Errorf("routegen: decode requestBody media for %s: %w", opID, err)
	}
	if m.Schema == nil {
		return nil
	}
	resolved := d.resolve(m.Schema)
	props, _ := resolved["properties"].(map[string]any)
	if len(props) == 0 {
		return nil
	}
	reserved := make(map[string]string, len(pathParams)+len(queryParams))
	for _, p := range pathParams {
		reserved[p] = "path"
	}
	for _, q := range queryParams {
		reserved[q] = "query"
		if idx := strings.IndexByte(q, '['); idx > 0 {
			reserved[q[:idx]] = "query"
		}
	}
	for prop := range props {
		if source, conflict := reserved[prop]; conflict {
			return fmt.Errorf("routegen: operation %s has %s parameter %q colliding with JSON body property of the same name", opID, source, prop)
		}
	}
	return nil
}
