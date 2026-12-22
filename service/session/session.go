// Package session stores the conversations the web UI lists under a project.
//
// A session always belongs to a project: creating one resolves its location to
// a project row first, so the right-hand list can be filtered by project id.
package session

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"auth/internal/host/idgen"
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

	Team         string
	AgentID      string
	Model        json.RawMessage
	PrePlanModel string
	Metadata     json.RawMessage
	Permissions  json.RawMessage

	// Directory is where the session runs. It decides the project.
	Directory string
	Subpath   string
}

// ValidateID rejects session IDs that could escape a path segment or corrupt filesystem roots.
func ValidateID(id string) error {
	if id == "" || len(id) > 128 || id == "." || id == ".." {
		return errors.New("invalid session id")
	}
	for i := range len(id) {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return errors.New("invalid session id: only ASCII letters, digits, '_' and '-' are allowed")
	}
	return nil
}

// Create resolves the location's project and stores the session.
func Create(db *gorm.DB, in CreateInput) (*model.SessionModel, error) {
	if strings.TrimSpace(in.Directory) == "" {
		return nil, errors.New("create session: directory is required")
	}

	proj, err := project.Resolve(db, in.Directory)
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}

	id := in.ID
	if id != "" {
		if err := ValidateID(id); err != nil {
			return nil, fmt.Errorf("create session: %w", err)
		}
		if existing, getErr := Get(db, id); getErr == nil {
			return existing, nil
		}
	} else {
		generated, err := newID()
		if err != nil {
			return nil, err
		}
		id = generated
	}

	now := model.CurrentTimeMillis()
	row := model.SessionModel{
		ID:           id,
		ProjectID:    proj.ID,
		ParentID:     in.ParentID,
		Directory:    in.Directory,
		Subpath:      in.Subpath,
		Title:        in.Title,
		Slug:         slugFor(id),
		Version:      ContractVersion,
		Team:         in.Team,
		AgentID:      in.AgentID,
		Model:        jsonText(in.Model),
		PrePlanModel: in.PrePlanModel,
		Metadata:     jsonText(in.Metadata),
		Permissions:  jsonText(in.Permissions),
		// TimeIdle stays 0 until a turn actually finishes, so brand-new sessions
		// do not immediately appear unread in the sidebar.
		TimeCreated: now,
		TimeUpdated: now,
		TimeIdle:    0,
	}

	if in.ID != "" {
		res := db.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "id"}},
			DoNothing: true,
		}).Create(&row)
		if res.Error != nil {
			return nil, fmt.Errorf("create session %s: %w", id, res.Error)
		}
		if res.RowsAffected == 0 {
			return Get(db, id)
		}
		return &row, nil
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
	Cursor    string
}

type listCursor struct {
	TimeUpdated int64   `json:"t"`
	ID          string  `json:"i"`
	ProjectID   string  `json:"p,omitempty"`
	Directory   string  `json:"d,omitempty"`
	Subpath     string  `json:"sp,omitempty"`
	ParentID    *string `json:"pa,omitempty"`
	Search      string  `json:"s,omitempty"`
	Archived    *bool   `json:"a,omitempty"`
	Order       string  `json:"o,omitempty"`
}

func encodeCursor(row model.SessionModel, f Filter, order string) string {
	raw, err := json.Marshal(listCursor{
		TimeUpdated: row.TimeUpdated,
		ID:          row.ID,
		ProjectID:   f.ProjectID,
		Directory:   f.Directory,
		Subpath:     f.Subpath,
		ParentID:    f.ParentID,
		Search:      f.Search,
		Archived:    f.Archived,
		Order:       order,
	})
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(token string) (listCursor, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(token))
	if err != nil {
		return listCursor{}, false
	}
	var c listCursor
	if err := json.Unmarshal(raw, &c); err != nil || c.ID == "" {
		return listCursor{}, false
	}
	return c, true
}

// List returns the sessions matching the filter.
func List(db *gorm.DB, f Filter) ([]model.SessionModel, error) {
	rows, _, err := ListPage(db, f)
	return rows, err
}

// ListPage returns one page of sessions matching f and an opaque next-page cursor.
func ListPage(db *gorm.DB, f Filter) ([]model.SessionModel, string, error) {
	c, hasCursor := decodeCursor(f.Cursor)
	if hasCursor {
		if f.ProjectID == "" {
			f.ProjectID = c.ProjectID
		}
		if f.Directory == "" {
			f.Directory = c.Directory
		}
		if f.Subpath == "" {
			f.Subpath = c.Subpath
		}
		if f.ParentID == nil && c.ParentID != nil {
			parent := *c.ParentID
			f.ParentID = &parent
		}
		if f.Search == "" {
			f.Search = c.Search
		}
		if f.Archived == nil && c.Archived != nil {
			archived := *c.Archived
			f.Archived = &archived
		}
		if f.Order == "" {
			f.Order = c.Order
		}
	}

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
	if hasCursor {
		if order == "asc" {
			query = query.Where("(time_updated > ?) OR (time_updated = ? AND id > ?)", c.TimeUpdated, c.TimeUpdated, c.ID)
		} else {
			query = query.Where("(time_updated < ?) OR (time_updated = ? AND id > ?)", c.TimeUpdated, c.TimeUpdated, c.ID)
		}
	}

	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}

	var rows []model.SessionModel
	err := query.Order("time_updated " + order).Order("id ASC").Limit(limit + 1).Find(&rows).Error
	if err != nil {
		return nil, "", fmt.Errorf("list sessions: %w", err)
	}
	nextCursor := ""
	if len(rows) > limit {
		rows = rows[:limit]
		nextCursor = encodeCursor(rows[len(rows)-1], f, order)
	}
	return rows, nextCursor, nil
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
	id, err := idgen.NewPrefixedULID("ses_")
	if err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}
	return id, nil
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
