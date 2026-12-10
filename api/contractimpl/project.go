package contractimpl

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"auth/api/contract"
	"auth/service/project"
)

// locationGet resolves a directory and registers it as a project.
//
// This is what makes "open a folder" work: the contract has no project create
// endpoint, so resolving a location is what puts a project in the sidebar (the
// reference implementation behaves the same way).
func (d Deps) locationGet(in any) (any, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}

	requested := requestedDirectory(in)
	if requested == "" {
		requested = d.Directory
	}
	if requested == "" {
		return nil, locationNotFound("", "no location available")
	}

	resolved, err := project.ResolveDirectory(requested)
	if err != nil {
		return nil, locationNotFound(requested, err.Error())
	}
	info, statErr := os.Stat(resolved.Directory)
	if statErr != nil || !info.IsDir() {
		return nil, locationNotFound(requested, fmt.Sprintf("location %q is not a directory", requested))
	}

	row, err := project.Resolve(db, resolved.Directory)
	if err != nil {
		return nil, err
	}

	out := &contract.LocationGetResponse{}
	out.Body = contract.LocationPublicInfo{
		Directory: contract.AbsolutePath(resolved.Directory),
		Project: contract.LocationPublicInfoProject{
			Canonical: contract.AbsolutePath(row.Worktree),
			Directory: contract.AbsolutePath(resolved.Directory),
			ID:        contract.ProjectID(row.ID),
		},
	}
	return out, nil
}

// projectList answers the sidebar: the projects this server has seen, most
// recently used first.
func (d Deps) projectList(in any) (any, error) {
	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}

	includeArchived := false
	if value, ok := requestedString(in, "Archived"); ok && value == "true" {
		includeArchived = true
	}

	rows, err := project.List(rdb, includeArchived)
	if err != nil {
		return nil, err
	}

	out := &contract.ProjectListResponse{}
	out.Body = make([]contract.Project, 0, len(rows))
	for _, row := range rows {
		out.Body = append(out.Body, projectDTO(row))
	}
	return out, nil
}

// projectUpdate applies the settings the UI can change on one project.
func (d Deps) projectUpdate(in any) (any, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}

	req, ok := in.(*contract.ProjectUpdateRequest)
	if !ok {
		return nil, humaBadRequest("invalid project update request")
	}

	input := project.UpdateInput{ID: string(req.ProjectID)}
	if req.Body.Canonical != nil {
		value := string(*req.Body.Canonical)
		input.Canonical = &value
	}
	if req.Body.Name != nil {
		input.Name = req.Body.Name
	}
	if req.Body.Icon != nil {
		input.Icon = &project.IconUpdate{URL: req.Body.Icon.URL, Override: req.Body.Icon.Override, Color: req.Body.Icon.Color}
	}
	if req.Body.Commands != nil {
		input.Start = req.Body.Commands.Start
	}

	row, err := project.Update(db, input)
	if err != nil {
		if errors.Is(err, project.ErrNotFound) {
			return nil, humaNotFound(fmt.Sprintf("project not found: %s", req.ProjectID))
		}
		return nil, err
	}

	dto := projectDTO(*row)
	if encoded, err := json.Marshal(dto); err == nil {
		var payload map[string]any
		if json.Unmarshal(encoded, &payload) == nil {
			contract.PublishTypedEvent("project.updated", payload)
		}
	}

	out := &contract.ProjectUpdateResponse{}
	out.Body = dto
	return out, nil
}
