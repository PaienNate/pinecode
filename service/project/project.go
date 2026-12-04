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
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gorm.io/gorm"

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
	return Resolved{Directory: abs, Canonical: canonical, Vcs: vcs}, nil
}

// discoverRoot walks up from directory looking for a version control marker.
// The first one found becomes the canonical root.
func discoverRoot(directory string) (string, string) {
	for current := directory; ; {
		for marker, vcs := range vcsMarkers {
			if _, err := os.Stat(filepath.Join(current, marker)); err == nil {
				return current, vcs
			}
		}
		parent := filepath.Dir(current)
		if parent == current {
			return directory, ""
		}
		current = parent
	}
}

// vcsMarkers maps the marker a checkout leaves in its root to the VCS name the
// contract reports.
var vcsMarkers = map[string]string{
	".git": "git",
	".hg":  "hg",
}

// ID derives the project id from its canonical path, the way the reference
// implementation does, so the same directory is always the same project.
func ID(canonical string) string {
	sum := sha1.Sum([]byte("directory:" + canonical))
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

	var existing model.ProjectModel
	err := db.Where("id = ?", id).First(&existing).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		row := model.ProjectModel{
			ID:          id,
			Worktree:    resolved.Canonical,
			Vcs:         resolved.Vcs,
			TimeCreated: now,
			TimeUpdated: now,
			TimeActive:  now,
			Sandboxes:   "[]",
		}
		if err := db.Create(&row).Error; err != nil {
			return nil, fmt.Errorf("create project %s: %w", id, err)
		}
		return &row, nil
	case err != nil:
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
