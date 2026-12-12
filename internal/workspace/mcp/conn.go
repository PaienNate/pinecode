package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"auth/internal/host/version"
	"auth/internal/workspace/tooling"
)

const (
	maxMCPToolsPerServer  = 128
	maxMCPToolDescBytes   = 4 * 1024
	maxMCPToolSchemaBytes = 16 * 1024
)

// sanitizeMCPSchema normalizes a server-provided JSON Schema into a valid
// object schema with non-nil properties and without top-level keywords
// ($schema, oneOf, anyOf, allOf) rejected by strict LLM providers.
func sanitizeMCPSchema(raw any) json.RawMessage {
	encoded, err := json.Marshal(raw)
	if err != nil || len(encoded) == 0 || string(encoded) == "null" || len(encoded) > maxMCPToolSchemaBytes {
		return emptyObjectSchema
	}
	var obj map[string]any
	if err := json.Unmarshal(encoded, &obj); err != nil || obj == nil {
		return emptyObjectSchema
	}
	obj["type"] = "object"
	if _, ok := obj["properties"]; !ok || obj["properties"] == nil {
		obj["properties"] = map[string]any{}
	}
	delete(obj, "$schema")
	delete(obj, "$id")
	delete(obj, "oneOf")
	delete(obj, "anyOf")
	delete(obj, "allOf")
	cleaned, err := json.Marshal(obj)
	if err != nil || len(cleaned) > maxMCPToolSchemaBytes {
		return emptyObjectSchema
	}
	return cleaned
}

// Part kinds a tool result can carry.
//
// They are our own enum rather than the protocol's types so the adapter that
// builds an AgentToolResult never imports a protocol library, and so a server
// sending something we have not taught this package about still arrives as
// readable text instead of vanishing.
const (
	partText = iota
	partImage
	partBinary
)

// part is one piece of a tool result.
type part struct {
	kind int
	text string
	// data is the decoded bytes of an image or a binary resource.
	data []byte
	// mime is what the server said the data is.
	mime string
	// uri names a resource, for a message about one that was saved.
	uri string
}

// reply is what one tool call produced.
type reply struct {
	parts   []part
	isError bool
	// structured is the machine-readable result, when the server sent one.
	// It is kept for the transcript's Details and not for the model.
	structured json.RawMessage
}

// conn is one live connection to a server.
type conn struct {
	session *sdk.ClientSession
	process *stdioServer
	// info is what the server said at handshake.
	info *sdk.InitializeResult
}

// Close ends the connection and reaps the process group.
func (c *conn) Close() error {
	if c == nil {
		return nil
	}

	var firstErr error
	if c.session != nil {
		if err := c.session.Close(); err != nil {
			firstErr = err
		}
	}
	// Unconditional: the SDK's polite shutdown has run, so what is left is the
	// process group it does not know about.
	c.process.stop()

	return firstErr
}

// dialFunc opens one connection. The production one spawns a command; a test
// connects an in-memory server, which is why this is a field on the pool and not
// a package function.
type dialFunc func(ctx context.Context, declaration Declaration, dir string, onToolsChanged func()) (*conn, error)

// dialServer dispatches to stdio, streamable HTTP, or legacy SSE based on the
// declaration's normalized transport.
func dialServer(ctx context.Context, declaration Declaration, dir string, onToolsChanged func()) (*conn, error) {
	switch declaration.Type {
	case TransportHTTP:
		return dialRemote(ctx, declaration, &sdk.StreamableClientTransport{
			Endpoint:   declaration.URL,
			HTTPClient: remoteHTTPClient(declaration.Headers),
		}, onToolsChanged)
	case TransportSSE:
		return dialRemote(ctx, declaration, &sdk.SSEClientTransport{
			Endpoint:   declaration.URL,
			HTTPClient: remoteHTTPClient(declaration.Headers),
		}, onToolsChanged)
	default:
		return dialStdio(ctx, declaration, dir, onToolsChanged)
	}
}

type headerRoundTripper struct {
	base    http.RoundTripper
	headers map[string]string
}

func (h headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	for k, v := range h.headers {
		cloned.Header.Set(k, v)
	}
	base := h.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(cloned)
}

func remoteHTTPClient(headers map[string]string) *http.Client {
	if len(headers) == 0 {
		return nil
	}
	copied := make(map[string]string, len(headers))
	for k, v := range headers {
		copied[k] = v
	}
	return &http.Client{
		Transport: headerRoundTripper{headers: copied},
	}
}

func dialRemote(ctx context.Context, declaration Declaration, transport sdk.Transport, onToolsChanged func()) (*conn, error) {
	options := &sdk.ClientOptions{}
	if onToolsChanged != nil {
		options.ToolListChangedHandler = func(context.Context, *sdk.ToolListChangedRequest) {
			onToolsChanged()
		}
	}

	client := sdk.NewClient(&sdk.Implementation{
		Name:    "pinecode",
		Title:   "PineCode",
		Version: version.Token(),
	}, options)

	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("connect %s (%s): %w", declaration.Name, declaration.Type, err)
	}

	return &conn{session: session, info: session.InitializeResult()}, nil
}

// dialStdio starts the declared command and completes the handshake.
func dialStdio(ctx context.Context, declaration Declaration, dir string, onToolsChanged func()) (*conn, error) {
	process, err := startStdio(declaration, dir)
	if err != nil {
		return nil, err
	}

	options := &sdk.ClientOptions{}
	if onToolsChanged != nil {
		// The handler only marks the catalog stale; the catalog is re-read on the
		// next Flush. No I/O happens on the SDK's read loop, because a server
		// that announces tools while we call it back would be waiting on itself.
		options.ToolListChangedHandler = func(context.Context, *sdk.ToolListChangedRequest) {
			onToolsChanged()
		}
	}

	client := sdk.NewClient(&sdk.Implementation{
		Name:    "pinecode",
		Title:   "PineCode",
		Version: version.Token(),
	}, options)

	session, err := client.Connect(ctx, process.transport, nil)
	if err != nil {
		// A failed start must leave nothing behind, and the server's own stderr is
		// the only place that says why it refused to come up.
		process.stop()
		return nil, fmt.Errorf("start %s: %w%s", declaration.Name, err, stderrSuffix(process.stderrText()))
	}
	process.attachJob()

	return &conn{session: session, process: process, info: session.InitializeResult()}, nil
}

// stderrSuffix renders what the server said on stderr as an error detail.
func stderrSuffix(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	// The tail can be several lines of a stack trace; the last line names the
	// cause far more often than the first.
	lines := strings.Split(text, "\n")
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	return ": " + strings.Join(lines, " | ")
}

// catalog lists everything the server offers.
//
// It reads every page: a server with more tools than fit one response would
// otherwise lose the rest silently, and a tool nobody can see is a tool the model
// is told it does not have.
func (c *conn) catalog(ctx context.Context, server string) (*Catalog, error) {
	out := &Catalog{}
	if c.info != nil {
		out.Instructions = strings.TrimSpace(c.info.Instructions)
	}

	for tool, err := range c.session.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		if tool == nil {
			continue
		}
		if len(out.Tools) >= maxMCPToolsPerServer {
			break
		}

		desc := tool.Description
		if len(desc) > maxMCPToolDescBytes {
			cut := tooling.SafeUTF8Prefix(desc, maxMCPToolDescBytes)
			desc = strings.TrimRight(desc[:cut], "\r\n") + " ...[truncated]"
		}

		info := ToolInfo{
			Server:      server,
			Name:        tool.Name,
			Description: desc,
			Schema:      sanitizeMCPSchema(tool.InputSchema),
		}
		if !info.Allows() {
			continue
		}

		// Annotations are optional, and a real server omits them entirely
		// (GoLand's MCP server sends none), so nothing may assume otherwise.
		if annotations := tool.Annotations; annotations != nil {
			info.ReadOnly = annotations.ReadOnlyHint
			info.Idempotent = annotations.IdempotentHint
		}

		out.Tools = append(out.Tools, info)
	}

	return out, nil
}

// call runs one tool and converts its result.
func (c *conn) call(ctx context.Context, name string, args json.RawMessage) (reply, error) {
	var arguments any
	if len(args) > 0 {
		if err := json.Unmarshal(args, &arguments); err != nil {
			return reply{}, fmt.Errorf("arguments are not JSON: %w", err)
		}
	}

	result, err := c.session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		return reply{}, err
	}
	if result == nil {
		return reply{isError: true, parts: []part{{kind: partText, text: "the server returned no result"}}}, nil
	}

	out := reply{isError: result.IsError}
	if result.StructuredContent != nil {
		if encoded, err := json.Marshal(result.StructuredContent); err == nil {
			out.structured = encoded
		}
	}

	for _, content := range result.Content {
		out.parts = append(out.parts, convertContent(content))
	}

	return out, nil
}

// convertContent turns one protocol content block into ours.
//
// Text and images are handed over as themselves; audio and a binary resource are
// kept as bytes so the adapter can save them and name the path; a resource link
// becomes the line that says what the server pointed at. A block we do not know
// is rendered as its JSON, because a model that is told "the server sent
// something I cannot show you" is better off than one told nothing.
func convertContent(content sdk.Content) part {
	switch typed := content.(type) {
	case *sdk.TextContent:
		return part{kind: partText, text: typed.Text}

	case *sdk.ImageContent:
		return part{kind: partImage, data: typed.Data, mime: typed.MIMEType}

	case *sdk.AudioContent:
		return part{kind: partBinary, data: typed.Data, mime: typed.MIMEType}

	case *sdk.EmbeddedResource:
		if typed.Resource == nil {
			return part{kind: partText, text: "[an embedded resource with no content]"}
		}
		if typed.Resource.Blob != nil {
			return part{kind: partBinary, data: typed.Resource.Blob, mime: typed.Resource.MIMEType, uri: typed.Resource.URI}
		}
		// A textual resource is text the model can read directly.
		return part{kind: partText, text: typed.Resource.Text}

	case *sdk.ResourceLink:
		size := ""
		if typed.Size != nil {
			size = fmt.Sprintf(", %d bytes", *typed.Size)
		}
		return part{kind: partText, text: fmt.Sprintf("[resource %s (%s%s)]", orUnknown(typed.URI), orUnknown(typed.MIMEType), size)}
	}

	encoded, err := json.Marshal(content)
	if err != nil {
		return part{kind: partText, text: fmt.Sprintf("[%T]", content)}
	}
	return part{kind: partText, text: string(encoded)}
}
