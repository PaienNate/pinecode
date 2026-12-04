package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// opFile is one generated per-domain file.
type opFile struct {
	domain  string
	imports map[string]bool
	body    []string
	// count is the number of operations the file registers.
	registrations []string
}

// generateOps writes one ops_<domain>.go per OpenAPI tag. Splitting by tag is
// what makes the backend implementable feature by feature: a domain can be
// turned on, stubbed or left out without touching the others.
func (g *generator) generateOps(outDir string) error {
	files := map[string]*opFile{}
	g.files = files

	// Deterministic order: by tag, then by operation id.
	type located struct {
		path, method string
		op           *Operation
	}
	var all []located
	for path, methods := range g.doc.Paths {
		for method, op := range methods {
			if op == nil || op.OperationID == "" {
				continue
			}
			all = append(all, located{path: path, method: strings.ToUpper(method), op: op})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		di, dj := domainOf(all[i].op), domainOf(all[j].op)
		if di != dj {
			return di < dj
		}
		return all[i].op.OperationID < all[j].op.OperationID
	})

	for _, item := range all {
		domain := domainOf(item.op)
		f := files[domain]
		if f == nil {
			f = &opFile{domain: domain, imports: map[string]bool{
				"github.com/danielgtaylor/huma/v2": true,
				"net/http":                         true,
			}}
			files[domain] = f
		}
		g.emitOperation(f, item.path, item.method, item.op)
	}

	domains := make([]string, 0, len(files))
	for d := range files {
		domains = append(domains, d)
	}
	sort.Strings(domains)

	for _, d := range domains {
		f := files[d]
		target := filepath.Join(outDir, "ops_"+snake(d)+".go")
		if err := writeFormatted(target, g.opsFileContent(f)); err != nil {
			return err
		}
	}

	return g.writeRegistry(outDir, domains, files)
}

// emitOperation writes the Input/Output types, the huma.Operation value and the
// call in the domain's Register function for one operation.
func (g *generator) emitOperation(f *opFile, path, method string, op *Operation) {
	goID := typeName(op.OperationID)
	// SSE 操作交给 huma 的 sse 包注册：它负责事件类型映射与逐帧 flush，
	// 走通用的 huma.Register 只会把流当成普通响应。
	sseContentType, _, streamed := streamResponse(op)
	isSSE := streamed && sseContentType == "text/event-stream"
	// Component schemas already own names such as WorktreeCreateInput, so the
	// per-operation types use Request/Response and fall back to a suffix if a
	// component ever takes those too.
	inputName := g.reserveName(goID+"Request", op.OperationID)
	outputName := g.reserveName(goID+"Response", op.OperationID)

	// --- Input ---
	var in strings.Builder
	fmt.Fprintf(&in, "// %s is the request for %s %s.\ntype %s struct {\n", inputName, method, path, inputName)
	fieldCount := 0

	for _, p := range op.Parameters {
		if p == nil {
			continue
		}
		if p.In == "query" && isDeepObject(p.Schema) {
			// A deepObject such as location={directory} arrives as
			// location[directory], which huma binds when the tag spells the
			// bracketed name out (see bracket_probe_test.go).
			names := make([]string, 0, len(p.Schema.Properties))
			for name := range p.Schema.Properties {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				gt := g.paramType(p.Schema.Properties[name])
				fmt.Fprintf(&in, "\t%s %s `query:%q`\n",
					fieldName(p.Name)+fieldName(name), gt, p.Name+"["+name+"]")
				fieldCount++
			}
			continue
		}
		// huma rejects pointers for path/query/header parameters, and a parameter
		// arrives as text anyway, so parameters are always plain values: an
		// optional one simply stays at its zero value.
		gt := g.paramType(p.Schema)
		switch p.In {
		case "path":
			fmt.Fprintf(&in, "\t%s %s `path:%q required:\"true\"`\n", fieldName(p.Name), gt, p.Name)
		case "query":
			fmt.Fprintf(&in, "\t%s %s `query:%q`\n", fieldName(p.Name), gt, p.Name)
		case "header":
			fmt.Fprintf(&in, "\t%s %s `header:%q`\n", fieldName(p.Name), gt, p.Name)
		default:
			continue
		}
		fieldCount++
	}

	// huma reads the request body from a field named Body, the same convention
	// the response uses. A body flattened onto the input type is silently
	// ignored, so the body gets its own type and the input carries it.
	bodyDecl := ""
	if body := jsonBody(op); body != nil {
		switch {
		case body.Ref != "":
			refType := g.schemaTypes[refName(body.Ref)]
			fmt.Fprintf(&in, "\tBody %s\n", refType)
			fieldCount++
		case len(body.Properties) > 0:
			bodyName := g.reserveName(inputName+"Body", op.OperationID)
			required := map[string]bool{}
			for _, r := range body.Required {
				required[r] = true
			}
			props := make([]string, 0, len(body.Properties))
			for k := range body.Properties {
				props = append(props, k)
			}
			sort.Strings(props)

			var declared strings.Builder
			fmt.Fprintf(&declared, "// %s is the request body of %s.\ntype %s struct {\n", bodyName, op.OperationID, bodyName)
			for _, k := range props {
				ps := body.Properties[k]
				field := fieldName(k)
				hint := bodyName + field
				gt := g.typeOf(ps, hint, hint)
				optional := !required[k]
				if optional && needsPointer(gt) {
					gt = "*" + gt
				}
				tag := k
				if optional {
					tag = k + ",omitempty"
				}
				fmt.Fprintf(&declared, "\t%s %s `json:%q`\n", field, gt, tag)
			}
			declared.WriteString("}\n")
			bodyDecl = declared.String()

			fmt.Fprintf(&in, "\tBody %s\n", bodyName)
			fieldCount++
		}
	}
	if fieldCount == 0 {
		in.WriteString("\t_ struct{} `json:\"-\"`\n")
	}
	in.WriteString("}\n")
	if bodyDecl != "" {
		f.body = append(f.body, bodyDecl)
	}
	f.body = append(f.body, in.String())

	// --- Output ---
	if contentType, status, streamed := sseContentType, 200, streamed; streamed {
		// huma streams a response when the output carries a Body field that is a
		// func(huma.Context): it writes whatever the function writes. SSE and
		// binary files both arrive this way, and the contract documents them as
		// 200 rather than the 204 an empty struct would produce.
		f.body = append(f.body, fmt.Sprintf(
			"// %s streams the %d response for %s as %s.\n"+
				"// Body writes the response; huma streams whatever it writes.\n"+
				"type %s struct {\n\tBody func(huma.Context)\n}\n",
			outputName, status, op.OperationID, contentType, outputName))
	} else if outSchema, status := successSchema(op); outSchema != nil {
		// huma takes the response body from a field named Body; every other field
		// is a header or the status. So each operation gets a Body carrier, and a
		// bare JSON value such as an array becomes Body's type directly.
		bodyName := g.reserveName(outputName+"Body", op.OperationID)
		gt := g.typeOf(outSchema, bodyName, op.OperationID)
		if gt != bodyName {
			f.body = append(f.body, fmt.Sprintf("// %s is the %d body of %s.\ntype %s = %s\n", bodyName, status, op.OperationID, bodyName, gt))
		}
		f.body = append(f.body, fmt.Sprintf("// %s is the %d response for %s.\ntype %s struct {\n\tBody %s\n}\n", outputName, status, op.OperationID, outputName, bodyName))
	} else {
		f.body = append(f.body, fmt.Sprintf("// %s is the empty %s response.\ntype %s struct{}\n", outputName, op.OperationID, outputName))
	}

	// --- huma.Operation value ---
	// gin 要求通配符带名字（"%s" 不能是裸的 *），契约里的 /* 因此补成 /*path。
	ginPath := path
	if strings.HasSuffix(ginPath, "/*") {
		ginPath += "path"
	}

	var o strings.Builder
	fmt.Fprintf(&o, "var %sOp = huma.Operation{\n", goID)
	fmt.Fprintf(&o, "\tMethod:      http.Method%s,\n", goHTTPMethod(method))
	fmt.Fprintf(&o, "\tPath:        %q,\n", ginPath)
	fmt.Fprintf(&o, "\tOperationID: %q,\n", op.OperationID)
	if s := oneLine(op.Summary); s != "" {
		fmt.Fprintf(&o, "\tSummary:     %q,\n", s)
	}
	fmt.Fprintf(&o, "\tTags:        []string{%q},\n", domainOf(op))
	o.WriteString("}\n")
	f.body = append(f.body, o.String())

	if isSSE {
		f.registrations = append(f.registrations, fmt.Sprintf("\tregisterSSE(api, %sOp)", goID))
	} else {
		f.registrations = append(f.registrations, fmt.Sprintf(
			"\thuma.Register(api, %sOp, wrap[%s, %s](%q, h))", goID, inputName, outputName, op.OperationID))
	}
}

func (g *generator) opsFileContent(f *opFile) []byte {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("\nimport (\n")
	names := make([]string, 0, len(f.imports))
	for n := range f.imports {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(&b, "\t%q\n", n)
	}
	b.WriteString(")\n\n")

	fmt.Fprintf(&b, "// Register%s mounts the %s operations. Every handler goes through the\n", titleMethod(f.domain), f.domain)
	b.WriteString("// dispatcher, so an operation that is not implemented yet still answers with\n")
	b.WriteString("// a valid, empty body instead of a 404 the UI cannot render.\n")
	fmt.Fprintf(&b, "func Register%s(api huma.API, h Handler) {\n", titleMethod(f.domain))
	for _, r := range f.registrations {
		b.WriteString(r)
		b.WriteString("\n")
	}
	b.WriteString("}\n\n")
	b.WriteString(strings.Join(f.body, "\n"))
	return []byte(b.String())
}

// writeRegistry emits the domain list and RegisterAll, the single place that
// decides which features are live.
func (g *generator) writeRegistry(outDir string, domains []string, files map[string]*opFile) error {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("\nimport (\n\t\"github.com/danielgtaylor/huma/v2\"\n)\n\n")

	b.WriteString("// Feature is one domain of the frontend contract.\n")
	b.WriteString("// Enabled decides whether its routes are mounted. Disabled answers 404, which\n")
	b.WriteString("// nothing in the UI handles, so every domain is mounted by default and an\n")
	b.WriteString("// unimplemented one answers with the zero value of its response type.\n")
	b.WriteString("// Turn a domain off only to prove it is gone.\n")
	b.WriteString("type Feature struct {\n\tName    string\n\tEnabled bool\n\tRegister func(huma.API, Handler)\n}\n\n")

	b.WriteString("// Features lists every domain the UI can call, ordered by how much the\n")
	b.WriteString("// frontend depends on it: the head of the list is what makes the app boot,\n")
	b.WriteString("// the tail is optional surface that can wait.\nvar Features = []Feature{\n")
	for _, d := range orderByPriority(domains) {
		fmt.Fprintf(&b, "\t{Name: %q, Enabled: true, Register: Register%s}, // %d ops\n", d, titleMethod(d), len(files[d].registrations))
	}
	b.WriteString("}\n\n")

	b.WriteString("// RegisterAll mounts every enabled domain.\n")
	b.WriteString("func RegisterAll(api huma.API, h Handler) {\n\tfor _, f := range Features {\n\t\tif !f.Enabled {\n\t\t\tcontinue\n\t\t}\n\t\tf.Register(api, h)\n\t}\n}\n")
	return writeFormatted(filepath.Join(outDir, "features_gen.go"), []byte(b.String()))
}

func domainOf(op *Operation) string {
	if len(op.Tags) > 0 && op.Tags[0] != "" {
		return op.Tags[0]
	}
	return "misc"
}

func jsonBody(op *Operation) *Schema {
	if op.RequestBody == nil {
		return nil
	}
	mt := op.RequestBody.Content["application/json"]
	if mt == nil || mt.Schema == nil {
		return nil
	}
	return mt.Schema
}

// successSchema returns the first 2xx response that carries a JSON body.
func successSchema(op *Operation) (*Schema, int) {
	codes := make([]string, 0, len(op.Responses))
	for c := range op.Responses {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	for _, c := range codes {
		if !strings.HasPrefix(c, "2") {
			continue
		}
		r := op.Responses[c]
		if r == nil || r.Content == nil {
			continue
		}
		if mt := r.Content["application/json"]; mt != nil && mt.Schema != nil {
			var status int
			fmt.Sscanf(c, "%d", &status)
			return mt.Schema, status
		}
	}
	return nil, 0
}

// streamResponse reports whether the success response is a stream rather than
// JSON: server-sent events or a binary body. huma streams those through a Body
// func instead of a marshalled struct, and the contract documents them as 200.
func streamResponse(op *Operation) (string, int, bool) {
	codes := make([]string, 0, len(op.Responses))
	for c := range op.Responses {
		codes = append(codes, c)
	}
	sort.Strings(codes)

	for _, c := range codes {
		if !strings.HasPrefix(c, "2") {
			continue
		}
		r := op.Responses[c]
		if r == nil || len(r.Content) == 0 {
			continue
		}
		if _, ok := r.Content["application/json"]; ok {
			return "", 0, false
		}
		types := make([]string, 0, len(r.Content))
		for ct := range r.Content {
			types = append(types, ct)
		}
		sort.Strings(types)
		var status int
		fmt.Sscanf(c, "%d", &status)
		return types[0], status, true
	}
	return "", 0, false
}

func isDeepObject(s *Schema) bool {
	return s != nil && baseType(s) == "object" && len(s.Properties) > 0
}

func titleMethod(s string) string {
	if s == "" {
		return s
	}
	return upperFirst(s)
}

// domainPriority orders domains the way the frontend needs them: what the app
// loads on boot first, optional surface last. A domain missing from this list
// sorts after every listed one, alphabetically.
var domainPriority = []string{
	"server", "location", "project", "config", "model", "provider", "agent",
	"session", "form", "permission", "filesystem", "skill", "command",
	"reference", "vcs", "worktree", "shell", "integration", "mcp", "plugin",
	"event", "websearch", "usage", "flag", "credential", "rpc", "debug",
	"persistentPty", "experimental",
}

func orderByPriority(domains []string) []string {
	rank := make(map[string]int, len(domainPriority))
	for i, d := range domainPriority {
		rank[d] = i
	}
	out := append([]string(nil), domains...)
	sort.SliceStable(out, func(i, j int) bool {
		ri, iok := rank[out[i]]
		rj, jok := rank[out[j]]
		switch {
		case iok && jok:
			return ri < rj
		case iok:
			return true
		case jok:
			return false
		}
		return out[i] < out[j]
	})
	return out
}

// goHTTPMethod spells an HTTP method the way net/http exports it.
func goHTTPMethod(m string) string {
	switch strings.ToUpper(m) {
	case "GET":
		return "Get"
	case "POST":
		return "Post"
	case "PUT":
		return "Put"
	case "PATCH":
		return "Patch"
	case "DELETE":
		return "Delete"
	case "HEAD":
		return "Head"
	case "OPTIONS":
		return "Options"
	}
	return upperFirst(strings.ToLower(m))
}

// paramType picks a Go type huma accepts for a path, query or header parameter.
//
// huma refuses pointers here, and the wire value is text, so anything that is
// not a scalar becomes a string rather than an object. A repeated parameter
// (a union that offers an array branch) becomes a slice, which also accepts the
// single-value form the UI sends when one type is selected.
func (g *generator) paramType(s *Schema) string {
	if s == nil {
		return "string"
	}

	if s.Ref != "" {
		name := refName(s.Ref)
		target := g.doc.Components.Schemas[name]
		if target != nil && baseType(target) == "string" {
			return g.schemaTypes[name]
		}
		return "string"
	}

	for _, branch := range append(append([]*Schema{}, s.AnyOf...), s.OneOf...) {
		if baseType(branch) == "null" {
			continue
		}
		if gt := g.paramType(branch); gt != "string" || baseType(branch) == "string" {
			return gt
		}
	}

	switch baseType(s) {
	case "string":
		return "string"
	case "integer":
		return "int64"
	case "number":
		return "float64"
	case "boolean":
		return "bool"
	case "array":
		return "[]" + g.paramType(s.Items)
	}
	return "string"
}

// reserveName hands out a Go type name that is free of component schemas and
// previously generated types, so an operation can never redeclare a DTO.
func (g *generator) reserveName(prefix, origin string) string {
	name := prefix
	for n := 2; g.origins[name] != "" || g.declared[name] || g.shapes[name] != ""; n++ {
		name = fmt.Sprintf("%s%d", prefix, n)
	}
	g.origins[name] = origin
	return name
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// snake makes a file-name-safe slug out of a tag such as persistentPty.
func snake(s string) string {
	var b strings.Builder
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r + ('a' - 'A'))
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('_')
	}
	return b.String()
}

func writeFormatted(target string, src []byte) error {
	formatted, err := formatSource(src)
	if err != nil {
		return fmt.Errorf("format %s: %w", target, err)
	}
	if err := os.WriteFile(target, formatted, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", target, err)
	}
	return nil
}
