package mcp

import "context"

// Resource is one resource a server lists.
type Resource struct {
	Server      string
	URI         string
	Name        string
	Title       string
	Description string
	MIMEType    string
}

// ResourceTemplate is one parameterized resource a server lists.
type ResourceTemplate struct {
	Server      string
	URITemplate string
	Name        string
	Title       string
	Description string
	MIMEType    string
}

// ResourceCatalog is what one directory's servers offer.
type ResourceCatalog struct {
	Resources []Resource
	Templates []ResourceTemplate
}

// Resources reads the resource catalog of the directory's connected servers.
//
// A server that does not implement resources answers `resources/list` with an
// error, and that is the normal case rather than a failure: GoLand's MCP server,
// for one, offers tools only. So a refused listing contributes nothing and the
// rest of the catalog is still returned — a catalog that failed whole because one
// server does not speak that part of the protocol would be a worse answer than a
// partial one.
func (p *Pool) Resources(ctx context.Context, dir string) ResourceCatalog {
	p.mu.Lock()
	type live struct {
		name string
		conn *conn
	}
	connected := make([]live, 0, len(p.entries))
	for _, current := range p.entries {
		if current.dir != dir || current.conn == nil {
			continue
		}
		connected = append(connected, live{name: current.declaration.Name, conn: current.conn})
	}
	p.mu.Unlock()

	var out ResourceCatalog
	for _, entry := range connected {
		catalogCtx, cancel := context.WithTimeout(ctx, catalogTimeout)

		resources, err := entry.conn.session.ListResources(catalogCtx, nil)
		if err == nil && resources != nil {
			for _, resource := range resources.Resources {
				if resource == nil {
					continue
				}
				out.Resources = append(out.Resources, Resource{
					Server:      entry.name,
					URI:         resource.URI,
					Name:        resource.Name,
					Title:       resource.Title,
					Description: resource.Description,
					MIMEType:    resource.MIMEType,
				})
			}
		}

		// A server may implement resources/list and not templates/list, which is
		// allowed; asking anyway costs one round trip and yields nothing.
		templates, err := entry.conn.session.ListResourceTemplates(catalogCtx, nil)
		if err == nil && templates != nil {
			for _, template := range templates.ResourceTemplates {
				if template == nil {
					continue
				}
				out.Templates = append(out.Templates, ResourceTemplate{
					Server:      entry.name,
					URITemplate: template.URITemplate,
					Name:        template.Name,
					Title:       template.Title,
					Description: template.Description,
					MIMEType:    template.MIMEType,
				})
			}
		}

		cancel()
	}

	return out
}
