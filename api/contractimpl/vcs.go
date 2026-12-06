package contractimpl

import (
	"context"
	"os"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/service/project"
)

func (d Deps) vcsDirectory(requested string) (project.Resolved, error) {
	dir, err := d.resolve(requested)
	if err != nil {
		return project.Resolved{}, err
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return project.Resolved{}, locationNotFound(dir, "directory not found")
	}
	return project.ResolveDirectory(dir)
}

func (d Deps) vcsGet(ctx context.Context, in *contract.VcsGetRequest) (any, error) {
	dir, err := d.vcsDirectory(in.LocationDirectory)
	if err != nil {
		return nil, err
	}
	out := &contract.VcsGetResponse{}
	out.Body.Location.Directory = contract.AbsolutePath(dir.Directory)
	if dir.Vcs != "" {
		out.Body.Data.Provider = &dir.Vcs
	}
	if dir.Vcs != "git" {
		return out, nil
	}
	current, def, err := project.Branch(ctx, dir.Directory)
	if err != nil {
		return nil, err
	}
	if current != "" {
		out.Body.Data.Branch.Current = &current
	}
	if def != "" {
		out.Body.Data.Branch.Default = &def
	}
	return out, nil
}

func (d Deps) vcsBranches(ctx context.Context, in *contract.VcsBranchListRequest) (any, error) {
	dir, err := d.vcsDirectory(in.LocationDirectory)
	if err != nil {
		return nil, err
	}
	limit := 50
	if in.Limit != "" {
		limit, err = strconv.Atoi(in.Limit)
		if err != nil || limit < 1 {
			return nil, humaBadRequest("invalid branch limit")
		}
		limit = min(limit, 100)
	}
	out := &contract.VcsBranchListResponse{}
	out.Body.Location.Directory = contract.AbsolutePath(dir.Directory)
	out.Body.Data = contract.VcsBranchList{}
	if dir.Vcs != "git" {
		return out, nil
	}
	out.Body.Data, err = project.Branches(ctx, dir.Directory, in.Search, limit)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (d Deps) vcsInit(ctx context.Context, in *contract.VcsInitRequest) (any, error) {
	if in.Provider != "" && in.Provider != "git" {
		return nil, humaBadRequest("unsupported VCS provider")
	}
	dir, err := d.vcsDirectory(in.LocationDirectory)
	if err != nil {
		return nil, err
	}
	root, err := d.fileRoot(dir.Directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if dir.Vcs != "" {
		return nil, huma.Error409Conflict("directory already has version control")
	}
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	if err = project.InitGit(ctx, dir.Directory); err != nil {
		return nil, err
	}
	row, err := project.Resolve(db, dir.Directory)
	if err != nil {
		return nil, err
	}
	contract.PublishTypedEvent("worktree.updated", map[string]any{"projectID": row.ID})
	return &contract.VcsInitResponse{}, nil
}

func (d Deps) vcsStatus(ctx context.Context, in *contract.VcsStatusRequest) (any, error) {
	dir, err := d.vcsDirectory(in.LocationDirectory)
	if err != nil {
		return nil, err
	}
	out := &contract.VcsStatusResponse{}
	out.Body.Location.Directory = contract.AbsolutePath(dir.Directory)
	out.Body.Data = []contract.VcsFileStatus{}
	if dir.Vcs != "git" {
		return out, nil
	}
	root, err := d.fileRoot(dir.Directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	changes, err := project.Changes(ctx, dir.Directory, "working", "", 3, false, false)
	if err != nil {
		return nil, err
	}
	for _, c := range changes {
		out.Body.Data = append(out.Body.Data, contract.VcsFileStatus{File: c.File, Status: c.Status, Additions: c.Additions, Deletions: c.Deletions})
	}
	return out, nil
}

func (d Deps) vcsDiff(ctx context.Context, in *contract.VcsDiffRequest) (any, error) {
	dir, err := d.vcsDirectory(in.LocationDirectory)
	if err != nil {
		return nil, err
	}
	mode := in.Mode
	if mode == "" {
		mode = contract.VcsModeWorking
	}
	if mode != contract.VcsModeWorking && mode != contract.VcsModeBranch && mode != contract.VcsModeCommitted {
		return nil, humaBadRequest("invalid diff mode")
	}
	lines := 3
	if in.Context != "" {
		lines, err = strconv.Atoi(in.Context)
		if err != nil || lines < 0 || lines > 10000 {
			return nil, humaBadRequest("invalid diff context")
		}
	}
	out := &contract.VcsDiffResponse{}
	out.Body.Location.Directory = contract.AbsolutePath(dir.Directory)
	out.Body.Data = []contract.FileDiffInfo{}
	if dir.Vcs != "git" {
		return out, nil
	}
	root, err := d.fileRoot(dir.Directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	changes, err := project.Changes(ctx, dir.Directory, string(mode), in.Base, lines, true, in.Untracked == contract.VcsUntrackedFolders)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	for _, c := range changes {
		entry := contract.FileDiffInfo{File: c.File, Status: c.Status, Additions: c.Additions, Deletions: c.Deletions, Patch: c.Patch}
		if c.More {
			entry.More = &c.More
		}
		out.Body.Data = append(out.Body.Data, entry)
	}
	return out, nil
}
