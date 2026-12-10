package contractimpl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"

	"auth/model"
	"auth/utils"

	"auth/api/contract"
	"auth/internal/hashline"
	"auth/service/project"
)

func (d Deps) worktreeList(ctx context.Context, in *contract.WorktreeListRequest) (any, error) {
	rows, err := d.listWorktrees(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	return &contract.WorktreeListResponse{Body: rows}, nil
}

func (d Deps) worktreeRefresh(ctx context.Context, in *contract.WorktreeRefreshRequest) (any, error) {
	if _, err := d.listWorktrees(ctx, in.Body.ProjectID); err != nil {
		return nil, err
	}
	contract.PublishTypedEvent("worktree.updated", map[string]any{"projectID": string(in.Body.ProjectID)})
	return &contract.WorktreeRefreshResponse{}, nil
}

func (d Deps) listWorktrees(ctx context.Context, id contract.ProjectID) (contract.WorktreeList, error) {
	db, err := d.rdb()
	if err != nil {
		return nil, err
	}
	row, err := project.Get(db, string(id))
	if errors.Is(err, project.ErrNotFound) {
		return nil, humaNotFound("project not found")
	}
	if err != nil {
		return nil, err
	}
	out := contract.WorktreeList{}
	if row.Vcs != "git" {
		return out, nil
	}
	dirs, err := project.Worktrees(ctx, row.Worktree)
	if err != nil {
		return nil, err
	}
	var owned []model.ManagedWorktree
	if err := db.Where("project_id = ?", row.ID).Find(&owned).Error; err != nil {
		return nil, err
	}
	tokens := map[string]string{}
	for _, item := range owned {
		tokens[item.Directory] = item.Token
	}
	for _, dir := range dirs {
		item := contract.WorktreeDirectory{Directory: contract.AbsolutePath(dir)}
		if token := tokens[dir]; token != "" && project.WorktreeOwned(ctx, row.Worktree, dir, token) {
			strategy := "git"
			item.Strategy = &strategy
		}
		out = append(out, item)
	}
	return out, nil
}

func (d Deps) worktreeCreate(ctx context.Context, in *contract.WorktreeCreateRequest) (any, error) {
	d.Runs.workspace.Lock()
	defer d.Runs.workspace.Unlock()
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	body := in.Body
	row, err := project.Get(db, string(body.ProjectID))
	if errors.Is(err, project.ErrNotFound) {
		return nil, humaNotFound("project not found")
	}
	if err != nil {
		return nil, err
	}
	if row.Vcs != "git" {
		return nil, humaBadRequest("worktrees require Git")
	}
	root, err := d.fileRoot(row.Worktree)
	if err != nil {
		return nil, err
	}
	root.Close()
	from := derefString(body.From)
	if from == "" {
		from = row.Worktree
	}
	dirs, err := project.Worktrees(ctx, row.Worktree)
	if err != nil {
		return nil, err
	}
	loc, err := project.ResolveDirectory(from)
	if err != nil || !slices.Contains(dirs, loc.Directory) {
		return nil, humaBadRequest("source is not a checkout of this project")
	}
	base := d.Directory
	if value := os.Getenv("PINECODE_FILE_ROOT"); value != "" {
		base = value
	}
	home, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer home.Close()
	if row.ID != project.ID(row.Worktree) {
		return nil, humaBadRequest("project root has changed")
	}
	prefix := filepath.Join(".pinecode", "worktrees", row.ID)
	if err := home.MkdirAll(prefix, 0700); err != nil {
		return nil, err
	}
	parent := filepath.Join(base, prefix)
	canonical, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return nil, err
	}
	baseCanonical, err := filepath.EvalSymlinks(base)
	if err != nil {
		return nil, err
	}
	if canonical != filepath.Join(baseCanonical, prefix) {
		return nil, humaBadRequest("managed worktree folder must not be a symlink")
	}
	token := utils.NewID()
	name := derefString(body.Name)
	if name == "" {
		name = "tree-" + token
	}
	dir := filepath.Join(canonical, name)
	if body.Directory != nil {
		dir = filepath.Clean(string(*body.Directory))
		name = filepath.Base(dir)
	}
	if !filepath.IsLocal(name) || name == "." || filepath.Base(name) != name || filepath.Dir(dir) != canonical {
		return nil, humaBadRequest("destination must be a child of the managed worktree folder")
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) { //nolint:gosec // dir is checked with filepath.IsLocal and against the managed root above
		return nil, huma.Error409Conflict("worktree destination already exists or is unavailable")
	}
	if err := project.AddWorktree(ctx, row.Worktree, loc.Directory, dir, derefString(body.Branch)); err != nil {
		return nil, humaBadRequest(err.Error())
	}
	marker, err := project.WorktreeMarker(ctx, row.Worktree, dir)
	if err == nil {
		err = os.WriteFile(marker, []byte(token), 0600) //nolint:gosec // marker is built from the checked worktree dir
	}
	if err == nil {
		err = db.Create(&model.ManagedWorktree{Directory: dir, ProjectID: row.ID, Token: token}).Error
	}
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		defer cancel()
		return nil, errors.Join(err, project.RemoveCleanWorktree(cleanup, row.Worktree, dir))
	}
	contract.PublishTypedEvent("worktree.updated", map[string]any{"projectID": row.ID})
	return &contract.WorktreeCreateResponse{Body: contract.WorktreeInfo{Directory: contract.AbsolutePath(dir)}}, nil
}

func (d Deps) worktreeRemove(ctx context.Context, in *contract.WorktreeRemoveRequest) (any, error) {
	d.Runs.workspace.Lock()
	defer d.Runs.workspace.Unlock()
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	dir := filepath.Clean(string(in.Body.Directory))
	if !filepath.IsAbs(dir) {
		return nil, humaBadRequest("invalid worktree directory")
	}
	row, err := project.Get(db, string(in.Body.ProjectID))
	if errors.Is(err, project.ErrNotFound) {
		return nil, humaNotFound("project not found")
	}
	if err != nil {
		return nil, err
	}
	var owner model.ManagedWorktree
	err = db.Where("directory = ? AND project_id = ?", dir, row.ID).First(&owner).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, huma.Error409Conflict("not a managed worktree")
	}
	if err != nil {
		return nil, err
	}
	if !project.WorktreeOwned(ctx, row.Worktree, dir, owner.Token) {
		return nil, huma.Error409Conflict("worktree registration has changed")
	}
	var sessions []model.SessionModel
	if err := db.Select("directory").Find(&sessions).Error; err != nil {
		return nil, err
	}
	for _, s := range sessions {
		path := s.Directory
		if canonical, e := filepath.EvalSymlinks(path); e == nil {
			path = canonical
		}
		if pathWithin(dir, path) {
			return nil, huma.Error409Conflict("worktree is used by a session")
		}
	}
	if err := project.RemoveWorktree(ctx, row.Worktree, dir, in.Body.Force); err != nil {
		return nil, huma.Error409Conflict(err.Error())
	}
	if err := db.Delete(&owner).Error; err != nil {
		return nil, err
	}
	contract.PublishTypedEvent("worktree.updated", map[string]any{"projectID": row.ID})
	return &contract.WorktreeRemoveResponse{}, nil
}

func (d Deps) sessionMove(ctx context.Context, in *contract.SessionMoveRequest) (any, error) {
	id := string(in.SessionID)
	select {
	case d.Runs.gateFor(id) <- struct{}{}:
		defer d.Runs.release(id)
	default:
		return nil, huma.Error409Conflict("session is running")
	}
	d.Runs.workspace.Lock()
	defer d.Runs.workspace.Unlock()
	d.Runs.admissions.Lock()
	defer d.Runs.admissions.Unlock()
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	s, err := d.sessionAt(db, id)
	if err != nil {
		return nil, err
	}
	var pending int64
	if err := db.Model(&model.SessionInboxModel{}).Where("session_id = ? AND status = ?", id, model.SessionInboxPending).Count(&pending).Error; err != nil {
		return nil, err
	}
	if pending > 0 {
		return nil, huma.Error409Conflict("session has pending input")
	}
	dest := string(in.Body.Directory)
	if !filepath.IsAbs(dest) {
		return nil, humaBadRequest("directory must be absolute")
	}
	loc, err := project.ResolveDirectory(dest)
	if err != nil {
		return nil, err
	}
	row, err := project.Get(db, s.ProjectID)
	if err != nil {
		return nil, err
	}
	if row.Vcs != "git" || loc.Canonical != row.Worktree {
		return nil, huma.Error409Conflict("destination is outside the session project")
	}
	dirs, err := project.Worktrees(ctx, row.Worktree)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(dirs, loc.Directory) {
		return nil, huma.Error409Conflict("destination is not a known checkout")
	}
	scope, err := d.fileRoot(loc.Directory)
	if err != nil {
		return nil, err
	}
	scope.Close()
	if err := db.Model(s).Updates(map[string]any{"directory": loc.Directory, "subpath": "", "time_updated": model.CurrentTimeMillis()}).Error; err != nil {
		return nil, err
	}
	hashline.Forget(id)
	contract.PublishTypedEvent("session.moved", map[string]any{"sessionID": id, "projectID": s.ProjectID, "location": map[string]string{"directory": loc.Directory}})
	return &contract.SessionMoveResponse{}, nil
}
