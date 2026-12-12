// Package project resolves directories into the projects the web UI lists on
// its left sidebar.
//
// The semantics follow the reference implementation: a directory is resolved to
// its repository root when it lives in a checkout, the project id is derived
// from that canonical path rather than generated, and resolving a directory
// persists it. That is what makes "open a folder" work without a create
// endpoint: the UI resolves a location, and the project appears.
package project

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"auth/internal/host/platform"
	"auth/model"
)

// ErrNotFound is returned when an update names a project that does not exist.
var ErrNotFound = errors.New("project not found")

// Resolved is the outcome of resolving a directory.
type Resolved struct {
	Directory string // the directory that was asked for
	Canonical string // its repository root, or the directory itself
	Vcs       string // "git", "hg", or empty
}

// ResolveDirectory finds the project a directory belongs to without touching
// the database. It is cheap and safe to call on paths that may not exist.
func ResolveDirectory(directory string) (Resolved, error) {
	abs, err := filepath.Abs(directory)
	if err != nil {
		return Resolved{}, fmt.Errorf("resolve %q: %w", directory, err)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}

	canonical, vcs := discoverRoot(abs)
	if vcs == "git" {
		canonical = mainCheckout(canonical)
	}
	return Resolved{Directory: abs, Canonical: canonical, Vcs: vcs}, nil
}

// SamePath reports whether a and b refer to the same cleaned filesystem path,
// using case-insensitive matching on Windows.
func SamePath(a, b string) bool {
	return samePathForOS(a, b, runtime.GOOS)
}

func samePathForOS(a, b, goos string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if goos == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// mainCheckout only accepts Git-managed linked checkouts. A separate git dir
// (including a submodule) or a copied .git pointer is not a shared project.
func mainCheckout(root string) string {
	marker := filepath.Join(root, ".git")
	info, err := os.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return root
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	platform.HideWindow(cmd)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	output, err := cmd.Output()
	paths := strings.Split(strings.TrimRight(string(output), "\r\n"), "\n")
	if err != nil || len(paths) != 2 {
		return root
	}
	dir, common := filepath.Clean(strings.TrimSuffix(paths[0], "\r")), filepath.Clean(strings.TrimSuffix(paths[1], "\r"))
	if !filepath.IsAbs(common) || !SamePath(filepath.Base(common), ".git") || !SamePath(filepath.Dir(dir), filepath.Join(common, "worktrees")) {
		return root
	}
	if info, err := os.Lstat(common); err != nil || !info.IsDir() {
		return root
	}
	back := filepath.Join(dir, "gitdir")
	if info, err := os.Lstat(back); err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return root
	}
	raw, err := os.ReadFile(back)
	if err != nil {
		return root
	}
	target := strings.TrimSpace(string(raw))
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	if !SamePath(target, marker) {
		return root
	}
	return filepath.Dir(common)
}

// discoverRoot walks up from directory looking for a version control marker.
// The first one found becomes the canonical root.
func discoverRoot(directory string) (string, string) {
	for current := directory; ; {
		for _, entry := range vcsMarkers {
			if _, err := os.Stat(filepath.Join(current, entry.marker)); err == nil {
				return current, entry.vcs
			}
		}
		parent := filepath.Dir(current)
		if parent == current {
			return directory, ""
		}
		current = parent
	}
}

// vcsMarkers lists VCS markers in deterministic priority order.
var vcsMarkers = []struct {
	marker string
	vcs    string
}{
	{marker: ".git", vcs: "git"},
	{marker: ".hg", vcs: "hg"},
}

// ID derives the project id from its canonical path, the way the reference
// implementation does, so the same directory is always the same project.
func ID(canonical string) string {
	sum := sha1.Sum([]byte("directory:" + canonical)) //nolint:gosec // sha1 names a project, it is not a security primitive
	return hex.EncodeToString(sum[:])
}

// Resolve returns the project for a directory, creating or touching its row.
//
// Opening a directory marks it as used: time_active orders the sidebar, so the
// project the user just opened surfaces at the top.
func Resolve(db *gorm.DB, directory string) (*model.ProjectModel, error) {
	resolved, err := ResolveDirectory(directory)
	if err != nil {
		return nil, err
	}
	return persist(db, resolved)
}

func persist(db *gorm.DB, resolved Resolved) (*model.ProjectModel, error) {
	id := ID(resolved.Canonical)
	now := model.CurrentTimeMillis()

	row := model.ProjectModel{
		ID:          id,
		Worktree:    resolved.Canonical,
		Vcs:         resolved.Vcs,
		TimeCreated: now,
		TimeUpdated: now,
		TimeActive:  now,
		Sandboxes:   "[]",
	}
	res := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoNothing: true,
	}).Create(&row)
	if res.Error != nil {
		return nil, fmt.Errorf("create project %s: %w", id, res.Error)
	}
	if res.RowsAffected > 0 {
		return &row, nil
	}

	var existing model.ProjectModel
	if err := db.Where("id = ?", id).First(&existing).Error; err != nil {
		return nil, fmt.Errorf("load project %s: %w", id, err)
	}

	// Re-opening a project un-archives it and moves it to the top of the list.
	updates := map[string]any{
		"time_active":   now,
		"time_updated":  now,
		"time_archived": 0,
	}
	if resolved.Vcs != "" && resolved.Vcs != existing.Vcs {
		updates["vcs"] = resolved.Vcs
	}
	if err := db.Model(&model.ProjectModel{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return nil, fmt.Errorf("touch project %s: %w", id, err)
	}
	if err := db.Where("id = ?", id).First(&existing).Error; err != nil {
		return nil, fmt.Errorf("reload project %s: %w", id, err)
	}
	return &existing, nil
}

// List returns the projects the sidebar shows, most recently used first.
func List(db *gorm.DB, includeArchived bool) ([]model.ProjectModel, error) {
	query := db.Model(&model.ProjectModel{})
	if !includeArchived {
		query = query.Where("time_archived = 0")
	}
	var rows []model.ProjectModel
	if err := query.Order("time_active DESC").Order("id ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	return rows, nil
}

// Get returns one project by id.
func Get(db *gorm.DB, id string) (*model.ProjectModel, error) {
	var row model.ProjectModel
	err := db.Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get project %s: %w", id, err)
	}
	return &row, nil
}

// UpdateInput carries the fields the UI can change on a project.
type UpdateInput struct {
	ID        string
	Canonical *string
	Name      *string
	Icon      *IconUpdate
	Start     *string
}

// IconUpdate is the icon override the UI can set.
type IconUpdate struct {
	URL      *string
	Override *string
	Color    *string
}

// Update applies the editable fields and returns the stored row.
func Update(db *gorm.DB, input UpdateInput) (*model.ProjectModel, error) {
	if _, err := Get(db, input.ID); err != nil {
		return nil, err
	}

	updates := map[string]any{"time_updated": model.CurrentTimeMillis()}
	if input.Canonical != nil {
		updates["worktree"] = *input.Canonical
	}
	if input.Name != nil {
		updates["name"] = *input.Name
	}
	if input.Icon != nil {
		if input.Icon.URL != nil {
			updates["icon_url"] = *input.Icon.URL
		}
		if input.Icon.Override != nil {
			updates["icon_url_override"] = *input.Icon.Override
		}
		if input.Icon.Color != nil {
			updates["icon_color"] = *input.Icon.Color
		}
	}
	if input.Start != nil {
		// An empty start script clears the field, matching the reference.
		if *input.Start == "" {
			updates["commands"] = nil
		} else {
			updates["commands"] = fmt.Sprintf(`{"start":%q}`, *input.Start)
		}
	}

	if err := db.Model(&model.ProjectModel{}).Where("id = ?", input.ID).Updates(updates).Error; err != nil {
		return nil, fmt.Errorf("update project %s: %w", input.ID, err)
	}
	return Get(db, input.ID)
}
