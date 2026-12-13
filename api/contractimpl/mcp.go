package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/workspace/mcp"
)

// This file serves the four MCP operations the contract declares.
//
// Every one of them is a read of the pool's state or a request to change it; none
// of them spawns a process on the request path, so a settings page that lists
// twelve servers opens none of them.

// mcpList answers GET /api/mcp.
//
// It reports a server the workspace has not approved as pending rather than
// hiding it: a reader who put a row in mcp.json must be able to see that it is
// waiting for an approval, and where to give it.
func (d Deps) mcpList(in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	servers := d.mcpPool().Servers(dir)

	data := make([]contract.McpServer, 0, len(servers))
	for _, server := range servers {
		scope := contract.McpScope(server.Scope)
		var scopePtr *contract.McpScope
		if scope != "" {
			scopePtr = &scope
		}
		data = append(data, contract.McpServer{
			Name:   server.Name,
			Scope:  scopePtr,
			Title:  textPointer(server.Title),
			Status: mcpStatus(server.Status),
		})
	}

	// The location must come back, not just the rows: the client files what it
	// receives under the location the response names, and a client that looks up
	// the directory it asked for would miss a response that named none. That is
	// what made the MCP page render an empty list while this endpoint answered
	// with the server.
	return &contract.McpListResponse{Body: contract.McpListResponseBody{
		Data:     data,
		Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)},
	}}, nil
}

// mcpResourceCatalog answers GET /api/mcp/resource.
func (d Deps) mcpResourceCatalog(ctx context.Context, in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	catalog := d.mcpPool().Resources(ctx, dir)

	resources := make([]contract.McpResource, 0, len(catalog.Resources))
	for _, resource := range catalog.Resources {
		resources = append(resources, contract.McpResource{
			Name:        resource.Name,
			Server:      resource.Server,
			URI:         resource.URI,
			Description: textPointer(resource.Description),
			MimeType:    textPointer(resource.MIMEType),
		})
	}

	templates := make([]contract.McpResourceTemplate, 0, len(catalog.Templates))
	for _, template := range catalog.Templates {
		templates = append(templates, contract.McpResourceTemplate{
			Name:        template.Name,
			Server:      template.Server,
			URITemplate: template.URITemplate,
			Description: textPointer(template.Description),
			MimeType:    textPointer(template.MIMEType),
		})
	}

	return &contract.McpResourceCatalogResponse{
		Body: contract.McpResourceCatalogResponseBody{
			Data:     contract.McpResourceCatalog{Resources: resources, Templates: templates},
			Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)},
		},
	}, nil
}

// mcpConnect answers POST /api/experimental/mcp/{server}/connect.
//
// For a workspace declaration that is still waiting, connecting it by name is the
// approval: the reader asked for this server. The receipt it writes covers
// exactly the declaration that starts.
func (d Deps) mcpConnect(ctx context.Context, in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	name, ok := requestedString(in, "Server")
	if !ok || name == "" {
		return nil, humaBadRequest("no server was named")
	}

	if err := d.mcpPool().Connect(ctx, dir, name); err != nil {
		contract.PublishLocatedEvent("mcp.status.changed", dir, map[string]any{"server": name})
		if strings.Contains(err.Error(), "not declared") {
			return nil, humaNotFound(err.Error())
		}
		return nil, huma.Error502BadGateway(err.Error())
	}

	contract.PublishLocatedEvent("mcp.status.changed", dir, map[string]any{"server": name})
	contract.PublishLocatedEvent("mcp.resources.changed", dir, map[string]any{"server": name})
	return &contract.ExperimentalMcpConnectResponse{}, nil
}

// mcpDisconnect answers POST /api/experimental/mcp/{server}/disconnect.
//
// The server stops and keeps its tools: the model was told they exist, and the
// next call is what reopens the connection.
func (d Deps) mcpDisconnect(ctx context.Context, in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	name, ok := requestedString(in, "Server")
	if !ok || name == "" {
		return nil, humaBadRequest("no server was named")
	}

	if err := d.mcpPool().Disconnect(ctx, dir, name); err != nil {
		return nil, humaNotFound(err.Error())
	}

	contract.PublishLocatedEvent("mcp.status.changed", dir, map[string]any{"server": name})
	contract.PublishLocatedEvent("mcp.resources.changed", dir, map[string]any{"server": name})
	return &contract.ExperimentalMcpDisconnectResponse{}, nil
}

// mcpPool is the pool these operations talk to.
func (d Deps) mcpPool() *mcp.Pool {
	var pool *mcp.Pool
	if d.MCP != nil {
		pool = d.MCP
	} else {
		pool = mcp.Shared()
	}
	pool.SetOnChange(func(dir, server string) {
		contract.PublishLocatedEvent("mcp.status.changed", dir, map[string]any{"server": server})
		contract.PublishLocatedEvent("mcp.resources.changed", dir, map[string]any{"server": server})
	})
	pool.SetExtraDeclarations(d.pluginsManager().MCPDeclarations)
	return pool
}

// mcpStatus maps the pool's phase to the contract's tagged union.
func mcpStatus(status mcp.Status) contract.McpStatus {
	switch status.Status {
	case mcp.StatusConnected:
		return contract.McpStatus{Value: contract.McpStatusConnected{Status: "connected"}}
	case mcp.StatusDisabled:
		return contract.McpStatus{Value: contract.McpStatusDisabled{Status: "disabled"}}
	case mcp.StatusNeedsAuth:
		return contract.McpStatus{Value: contract.McpStatusNeedsAuth{Status: "needs_auth", Error: status.Error}}
	case mcp.StatusFailed:
		return contract.McpStatus{Value: contract.McpStatusFailed{Status: "failed", Error: status.Error}}
	default:
		return contract.McpStatus{Value: contract.McpStatusPending{Status: "pending"}}
	}
}

// textPointer turns an optional text into the pointer the contract uses for one,
// so an empty title is omitted instead of sent as "".
func textPointer(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// mcpServerGet answers GET /api/mcp/server/{server}.
//
// Reading a declaration also starts its server when nothing holds it yet, so the
// editor can list the tools it offers. Without this the tool list would only appear
// after a turn had run.
func (d Deps) mcpServerGet(ctx context.Context, in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	name, ok := requestedString(in, "Server")
	if !ok || strings.TrimSpace(name) == "" {
		return nil, humaBadRequest("no server was named")
	}

	// Ensure the server is declared before starting it, then start it BEFORE
	// building the detail payload so the first open returns its live tools.
	if _, found := d.resolveDetail(dir, name); !found {
		return nil, humaNotFound("MCP server " + name + " is not declared")
	}

	d.mcpPool().EnsureStarted(ctx, dir, name)

	detail, found := d.resolveDetail(dir, name)
	if !found {
		return nil, humaNotFound("MCP server " + name + " is not declared")
	}

	return &contract.McpServerGetResponse{Body: contract.McpServerDetailResponseBody{
		Data:     detail,
		Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)},
	}}, nil
}

// mcpServerSet answers PUT /api/mcp/server/{server}: create or replace one
// declaration, and return it as a read would.
func (d Deps) mcpServerSet(ctx context.Context, in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	name, ok := requestedString(in, "Server")
	if !ok || strings.TrimSpace(name) == "" {
		return nil, humaBadRequest("no server was named")
	}

	scope, err := requestedScope(in)
	if err != nil {
		return nil, err
	}

	fingerprint, _ := requestedString(in, "Fingerprint")

	body, ok := requestedBody[contract.McpServerSetBody](in)
	if !ok {
		return nil, humaBadRequest("the request has no body")
	}

	declaration := mcp.Declaration{
		Name:          strings.TrimSpace(name),
		Type:          mcp.Transport(inferTransport(body.Transport, body.Command, body.URL)),
		Command:       body.Command,
		Args:          body.Args,
		Env:           body.Environment,
		URL:           body.URL,
		Headers:       body.Headers,
		Disabled:      body.Disabled,
		DisabledTools: body.DisabledTools,
		Project:       scope == mcp.ScopeProject,
	}

	if err := d.mcpPool().Save(dir, scope, name, declaration, fingerprint); err != nil {
		return nil, mcpWriteError(err)
	}

	contract.PublishLocatedEvent("mcp.status.changed", dir, map[string]any{"server": name})
	contract.PublishLocatedEvent("mcp.resources.changed", dir, map[string]any{"server": name})

	detail, found := d.mcpDetail(dir, name, scope)
	if !found {
		// The write succeeded, so this cannot happen; reporting it as a 500 would
		// at least name the contradiction instead of answering with an empty body.
		return nil, huma.Error500InternalServerError("the server was saved but cannot be read back")
	}

	return &contract.McpServerSetResponse{Body: contract.McpServerDetailResponseBody{
		Data:     detail,
		Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)},
	}}, nil
}

// mcpServerRemove answers DELETE /api/mcp/server/{server}.
func (d Deps) mcpServerRemove(_ context.Context, in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	name, ok := requestedString(in, "Server")
	if !ok || strings.TrimSpace(name) == "" {
		return nil, humaBadRequest("no server was named")
	}

	scope, err := requestedScope(in)
	if err != nil {
		return nil, err
	}

	if err := d.mcpPool().Delete(dir, scope, name); err != nil {
		return nil, mcpWriteError(err)
	}

	contract.PublishLocatedEvent("mcp.status.changed", dir, map[string]any{"server": name})
	contract.PublishLocatedEvent("mcp.resources.changed", dir, map[string]any{"server": name})
	return &contract.McpServerRemoveResponse{}, nil
}

// mcpDetail assembles one server as the editor reads it: the declaration from its
// file, the status from the pool, and the tools the server most recently listed.
func (d Deps) mcpDetail(dir, name string, scope mcp.Scope) (contract.McpServerDetail, bool) {
	pool := d.mcpPool()

	read, found := pool.Read(dir, scope, name)
	if !found {
		return contract.McpServerDetail{}, false
	}

	detail := contract.McpServerDetail{
		Name:      name,
		Scope:     contract.McpScope(scope),
		Transport: string(read.Type),
		Command:   read.Command,
		// The contract declares these as arrays and maps, so a nil must be sent as
		// an empty one: a client that reads .map on null crashes the page.
		Args:          emptyStrings(read.Args),
		Environment:   emptyMap(read.Env),
		URL:           read.URL,
		Headers:       emptyMap(read.Headers),
		Disabled:      read.Disabled,
		DisabledTools: emptyStrings(read.DisabledTools),
		Tools:         []contract.McpToolInfo{},
		Fingerprint:   read.Fingerprint,
		Status:        mcpStatus(mcp.Status{Status: mcp.StatusPending}),
	}

	for _, server := range pool.Servers(dir) {
		if server.Name != name {
			continue
		}
		detail.Status = mcpStatus(server.Status)
		if server.Status.Error != "" {
			message := server.Status.Error
			detail.Error = &message
		}
		break
	}

	off := make(map[string]bool, len(read.DisabledTools))
	for _, tool := range read.DisabledTools {
		off[tool] = true
	}
	// The unfiltered list: a switched-off tool keeps its switch here, which is the
	// only way to switch it back on.
	for _, info := range pool.AllTools(dir) {
		if info.Server != name {
			continue
		}
		entry := contract.McpToolInfo{
			Name:        info.Name,
			Description: textPointer(info.Description),
			Enabled:     !off[info.Name],
		}
		// A schema the server sent is passed on as it is; one that cannot be decoded
		// costs the preview its argument block, not the tool its row.
		if len(info.Schema) > 0 {
			var schema any
			if err := json.Unmarshal(info.Schema, &schema); err == nil {
				entry.Schema = &contract.JSONValue{Value: schema}
			}
		}
		detail.Tools = append(detail.Tools, entry)
	}

	return detail, true
}

// resolveDetail finds one declaration in either scope, project first.
func (d Deps) resolveDetail(dir, name string) (contract.McpServerDetail, bool) {
	for _, scope := range []mcp.Scope{mcp.ScopeProject, mcp.ScopeGlobal} {
		if detail, found := d.mcpDetail(dir, name, scope); found {
			return detail, true
		}
	}
	return contract.McpServerDetail{}, false
}

// requestedScope reads the scope every write requires.
//
// There is no default: a request that cannot name its file must not have one
// guessed for it, because the two files differ in whether they belong to a
// repository.
func requestedScope(in any) (mcp.Scope, error) {
	value, ok := requestedString(in, "Scope")
	if !ok || strings.TrimSpace(value) == "" {
		return "", humaBadRequest("scope is required: project or global")
	}

	switch scope := mcp.Scope(value); scope {
	case mcp.ScopeProject, mcp.ScopeGlobal:
		return scope, nil
	default:
		return "", humaBadRequest("scope must be project or global")
	}
}

// mcpWriteError maps a refused write onto the status its cause deserves.
func mcpWriteError(err error) error {
	switch {
	case errors.Is(err, mcp.ErrDeclarationChanged):
		// 409 rather than 400: the request was well formed and the file moved
		// underneath it, which the reader resolves by reopening the declaration.
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, mcp.ErrNoSuchServer):
		return humaNotFound(err.Error())
	case errors.Is(err, mcp.ErrInvalidName),
		errors.Is(err, mcp.ErrInvalidDeclaration),
		errors.Is(err, mcp.ErrNoStoredValue):
		return humaBadRequest(err.Error())
	default:
		return huma.Error500InternalServerError(err.Error())
	}
}

// inferTransport resolves a body that names no transport, so a caller that only
// fills in the fields it has is not punished for it.
func inferTransport(transport, command, url string) string {
	if strings.TrimSpace(transport) != "" {
		return transport
	}
	if strings.TrimSpace(command) != "" {
		return string(mcp.TransportStdio)
	}
	if strings.TrimSpace(url) != "" {
		return string(mcp.TransportHTTP)
	}
	return ""
}

// emptyStrings turns a nil slice into an empty one.
func emptyStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// emptyMap turns a nil map into an empty one.
func emptyMap(values map[string]string) map[string]string {
	if values == nil {
		return map[string]string{}
	}
	return values
}

// requestedBody reads the Body field of any generated request type.
func requestedBody[T any](in any) (T, bool) {
	var zero T
	if in == nil {
		return zero, false
	}

	value := reflect.ValueOf(in)
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return zero, false
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return zero, false
	}

	field := value.FieldByName("Body")
	if !field.IsValid() {
		return zero, false
	}
	body, ok := field.Interface().(T)
	return body, ok
}
