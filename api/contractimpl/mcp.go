package contractimpl

import (
	"context"

	"auth/api/contract"
	"auth/internal/mcp"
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

	servers := mcp.Shared().Servers(dir)

	data := make([]contract.McpServer, 0, len(servers))
	for _, server := range servers {
		data = append(data, contract.McpServer{
			Name:   server.Name,
			Title:  textPointer(server.Title),
			Status: mcpStatus(server.Status),
		})
	}

	return &contract.McpListResponse{Body: contract.McpListResponseBody{Data: data}}, nil
}

// mcpResourceCatalog answers GET /api/mcp/resource.
func (d Deps) mcpResourceCatalog(ctx context.Context, in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	catalog := mcp.Shared().Resources(ctx, dir)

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
			Data: contract.McpResourceCatalog{Resources: resources, Templates: templates},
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

	if err := mcp.Shared().Connect(ctx, dir, name); err != nil {
		return nil, humaNotFound(err.Error())
	}

	contract.PublishTypedEvent("mcp.status.changed", map[string]any{"server": name})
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

	if err := mcp.Shared().Disconnect(ctx, dir, name); err != nil {
		return nil, humaNotFound(err.Error())
	}

	contract.PublishTypedEvent("mcp.status.changed", map[string]any{"server": name})
	return &contract.ExperimentalMcpDisconnectResponse{}, nil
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
