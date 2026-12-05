// Package session stores the conversations the web UI lists under a project.
//
// A session always belongs to a project: creating one resolves its location to
// a project row first, so the right-hand list can be filtered by project id.
package session

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"auth/model"
	"auth/service/project"
)

// ErrNotFound is returned when a session id does not exist.
var ErrNotFound = errors.New("session not found")

// ContractVersion is the version written to rows created by this server.
const ContractVersion = "1"

// CreateInput is one new conversation.
type CreateInput struct {
	// ID is optional; the server generates one when empty.
	ID string
	// ParentID makes this a child session.
	ParentID string

	Title string

	Team        string
	AgentID     string
	Model       json.RawMessage
	Metadata    json.RawMessage
	Permissions json.RawMessage

	// Directory is where the session runs. It decides the project.
	Directory string
	Subpath   string
}

// Create resolves the location's project and stores the session.
func Create(db *gorm.DB, in CreateInput) (*model.SessionModel, error) {
	if strings.TrimSpace(in.Directory) == "" {
		return nil, fmt.Errorf("create session: directory is required")
	}

	proj, err := project.Resolve(db, in.Directory)
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}

	id := in.ID
	if id == "" {
		generated, err := newID()
		if err != nil {
			return nil, err
		}
		id = generated
	}

	now := model.CurrentTimeMillis()
	row := model.SessionModel{
		ID:        id,
		ProjectID: proj.ID,
		ParentID:  in.ParentID,
		Directory: in.Directory,
		Subpath:   in.Subpath,
		Title:     in.Title,
		Slug:      slugFor(id),
		Version:   ContractVersion,
		Team:      in.Team,
		AgentID:   in.AgentID,
		Model:     jsonText(in.Model),
		Metadata:  jsonText(in.Metadata),
		// A session that exists but has not run yet is idle from its creation.
		TimeCreated: now,
		TimeUpdated: now,
		TimeIdle:    now,
	}

	if err := db.Create(&row).Error; err != nil {
		return nil, fmt.Errorf("create session %s: %w", id, err)
	}
	return &row, nil
}

// Filter narrows the session list, mirroring the query parameters of
// session.list.
type Filter struct {
	ProjectID string
	Directory string
	Subpath   string
	ParentID  *string
	Search    string
	Archived  *bool
	Order     string // "asc" or "desc" by last update; desc when empty
	Limit     int
}

// List returns the sessions matching the filter.
func List(db *gorm.DB, f Filter) ([]model.SessionModel, error) {
	query := db.Model(&model.SessionModel{})

	if f.ProjectID != "" {
		query = query.Where("project_id = ?", f.ProjectID)
	}
	if f.Directory != "" {
		query = query.Where("directory = ?", f.Directory)
	}
	if f.Subpath != "" {
		query = query.Where("subpath = ?", f.Subpath)
	}
	if f.ParentID != nil {
		if *f.ParentID == "" {
			// An empty parent means root sessions only.
			query = query.Where("parent_id = '' OR parent_id IS NULL")
		} else {
			query = query.Where("parent_id = ?", *f.ParentID)
		}
	}
	if f.Search != "" {
		// The contract treats % and _ as wildcards in the search text.
		query = query.Where("title LIKE ?", "%"+f.Search+"%")
	}
	if f.Archived != nil {
		if *f.Archived {
			query = query.Where("time_archived != 0")
		} else {
			query = query.Where("time_archived = 0")
		}
	}

	order := "desc"
	if strings.EqualFold(f.Order, "asc") {
		order = "asc"
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}

	var rows []model.SessionModel
	err := query.Order("time_updated " + order).Order("id ASC").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	return rows, nil
}

// Get returns one session by id.
func Get(db *gorm.DB, id string) (*model.SessionModel, error) {
	var row model.SessionModel
	err := db.Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get session %s: %w", id, err)
	}
	return &row, nil
}

// newID returns an identifier of the shape the contract uses for sessions.
func newID() (string, error) {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}
	return "ses_" + hex.EncodeToString(buf[:]), nil
}

// slugFor derives the stable handle from the id, so two sessions never share
// one and no extra randomness is needed.
func slugFor(id string) string {
	return strings.ReplaceAll(id, "_", "-")
}

// jsonText stores a JSON document as text, treating nil and empty alike.
func jsonText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	return string(raw)
}
