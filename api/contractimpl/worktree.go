package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/host/platform"
	"auth/internal/workspace/hashline"
	"auth/model"
	"auth/service/project"
	"auth/utils"
)

const (
	worktreeStartScriptTimeout = 5 * time.Minute
	worktreeStartOutputMax     = 4 * 1024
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
		tokens[worktreePathKey(item.Directory)] = item.Token
	}
	for _, dir := range dirs {
		item := contract.WorktreeDirectory{Directory: contract.AbsolutePath(dir)}
		if token := tokens[worktreePathKey(dir)]; token != "" && project.WorktreeOwned(ctx, row.Worktree, dir, token) {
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
	if err != nil || !containsWorktreePath(dirs, loc.Directory) {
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
	if !project.SamePath(canonical, filepath.Join(baseCanonical, prefix)) {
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
	if !filepath.IsLocal(name) || name == "." || filepath.Base(name) != name || !project.SamePath(filepath.Dir(dir), canonical) {
		return nil, humaBadRequest("destination must be a child of the managed worktree folder")
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) { //nolint:gosec // dir is checked with filepath.IsLocal and against the managed root above
		return nil, huma.Error409Conflict("worktree destination already exists or is unavailable")
	}
	if err := project.AddWorktree(ctx, row.Worktree, loc.Directory, dir, derefString(body.Branch)); err != nil {
		return nil, humaBadRequest(err.Error())
	}

	rollback := func(cause error) error {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		defer cancel()
		return errors.Join(cause, project.RemoveWorktree(cleanup, row.Worktree, dir, true))
	}

	marker, err := project.WorktreeMarker(ctx, row.Worktree, dir)
	if err == nil {
		err = os.WriteFile(marker, []byte(project.EncodeWorktreeOwner(token)), 0o600) //nolint:gosec // marker is built from the checked worktree dir
	}
	if err != nil {
		return nil, rollback(err)
	}

	if startCmd := worktreeStartCommand(row.Commands); startCmd != "" {
		if err := runWorktreeStartScript(ctx, startCmd, loc.Directory, dir); err != nil {
			if rbErr := rollback(err); rbErr != nil {
				return nil, humaBadRequest(rbErr.Error())
			}
			return nil, humaBadRequest(err.Error())
		}
	}

	if err := db.Create(&model.ManagedWorktree{Directory: dir, ProjectID: row.ID, Token: token}).Error; err != nil {
		return nil, rollback(err)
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
	owner, err := findManagedWorktree(db, row.ID, dir)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, huma.Error409Conflict("not a managed worktree")
	}
	if err != nil {
		return nil, err
	}
	dir = owner.Directory
	if project.SamePath(dir, row.Worktree) {
		return nil, huma.Error409Conflict("cannot remove the main project checkout")
	}

	if !project.WorktreeOwned(ctx, row.Worktree, dir, owner.Token) {
		if !in.Body.Force {
			return nil, huma.Error409Conflict("worktree registration has changed")
		}
		// Under force=true, allow orphan cleanup when either the main repository
		// or the worktree folder no longer exists on disk. Only refuse if both
		// exist and the directory is now a live checkout not owned by this token.
		_, rootErr := os.Stat(row.Worktree)
		_, dirErr := os.Stat(dir)
		if rootErr == nil && dirErr == nil {
			if _, markerErr := project.WorktreeMarker(ctx, row.Worktree, dir); markerErr == nil {
				return nil, huma.Error409Conflict("worktree registration has changed")
			}
		}
	}

	if !in.Body.Force {
		var sessions []model.SessionModel
		if err := db.Select("directory").Where("time_archived = 0").Find(&sessions).Error; err != nil {
			return nil, err
		}
		for _, s := range sessions {
			path := s.Directory
			if canonical, e := filepath.EvalSymlinks(path); e == nil {
				path = canonical
			}
			if worktreePathWithin(dir, path) {
				return nil, huma.Error409Conflict("worktree is used by a session")
			}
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
	if row.Vcs != "git" || !project.SamePath(loc.Canonical, row.Worktree) {
		return nil, huma.Error409Conflict("destination is outside the session project")
	}
	dirs, err := project.Worktrees(ctx, row.Worktree)
	if err != nil {
		return nil, err
	}
	if !containsWorktreePath(dirs, loc.Directory) {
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

func worktreeStartCommand(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var cmds struct {
		Start string `json:"start"`
	}
	if err := json.Unmarshal([]byte(raw), &cmds); err != nil {
		return ""
	}
	return strings.TrimSpace(cmds.Start)
}

func runWorktreeStartScript(ctx context.Context, command, baseDir, worktreeDir string) error {
	runCtx, cancel := context.WithTimeout(ctx, worktreeStartScriptTimeout)
	defer cancel()

	resolvedShell := platform.ResolveShell(agentConfig().Shell.Command)
	executable, args := resolvedShell.Command(command)
	cmd := exec.CommandContext(runCtx, executable, args...) // #nosec G204 -- user-configured project worktree startup script executed via configured/detected shell
	cmd.Dir = worktreeDir
	env := append(os.Environ(),
		"OPENCODE_WORKTREE_BASE="+baseDir,
		"OPENCODE_WORKTREE_PATH="+worktreeDir,
		"PINECODE_WORKTREE_BASE="+baseDir,
		"PINECODE_WORKTREE_PATH="+worktreeDir,
	)
	cmd.Env = platform.ApplyShellEnv(env, resolvedShell)
	platform.DetachProcessGroup(cmd)
	cmd.Cancel = func() error {
		return platform.TerminateProcessGroup(cmd, 2*time.Second)
	}
	cmd.WaitDelay = 2 * time.Second

	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	trimmed := strings.TrimSpace(string(out))
	if len(trimmed) > worktreeStartOutputMax {
		trimmed = trimmed[len(trimmed)-worktreeStartOutputMax:]
	}
	if trimmed == "" {
		return fmt.Errorf("worktree startup script failed: %w", err)
	}
	return fmt.Errorf("worktree startup script failed: %w\n%s", err, trimmed)
}

func findManagedWorktree(db *gorm.DB, projectID, dir string) (model.ManagedWorktree, error) {
	var owner model.ManagedWorktree
	err := db.Where("directory = ? AND project_id = ?", dir, projectID).First(&owner).Error
	if err == nil || !errors.Is(err, gorm.ErrRecordNotFound) || runtime.GOOS != "windows" {
		return owner, err
	}
	var rows []model.ManagedWorktree
	if err := db.Where("project_id = ?", projectID).Find(&rows).Error; err != nil {
		return model.ManagedWorktree{}, err
	}
	for _, item := range rows {
		if project.SamePath(item.Directory, dir) {
			return item, nil
		}
	}
	return model.ManagedWorktree{}, gorm.ErrRecordNotFound
}

func worktreePathKey(p string) string {
	cleaned := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(cleaned)
	}
	return cleaned
}

func containsWorktreePath(dirs []string, target string) bool {
	for _, dir := range dirs {
		if project.SamePath(dir, target) {
			return true
		}
	}
	return false
}

func worktreePathWithin(root, path string) bool {
	if runtime.GOOS == "windows" {
		return pathWithin(strings.ToLower(filepath.Clean(root)), strings.ToLower(filepath.Clean(path)))
	}
	return pathWithin(root, path)
}
