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
)

// Entry is one append to a session log.
type Entry struct {
	// ID is optional; the store generates one when empty.
	ID string
	// ParentID links to the entry this one follows; empty means "after the last".
	ParentID string
	// Type is the entry kind, matching pi's names: message, model_change, ...
	Type string
	// Created is a millisecond timestamp; zero means now.
	Created int64
	// Data is the payload. Anything JSON-marshalable is accepted.
	Data any
}

// Append writes entries to the end of a session log.
//
// The append is a single transaction, so a reader never sees a half-written
// turn, and the sequence numbers stay dense even when callers append
// concurrently.
func Append(db *gorm.DB, sessionID string, entries ...Entry) error {
	if strings.TrimSpace(sessionID) == "" {
		return errors.New("append entries: session id is required")
	}
	if len(entries) == 0 {
		return nil
	}

	return db.Transaction(func(tx *gorm.DB) error {
		var last model.SessionEntryModel
		err := tx.Where("session_id = ?", sessionID).Order("seq DESC").Limit(1).Find(&last).Error
		if err != nil {
			return fmt.Errorf("append entries: read tail: %w", err)
		}

		seq := last.Seq
		row, err := Get(tx, sessionID)
		if err != nil {
			return err
		}
		parent := last.ID
		if row.LeafID != nil {
			parent = *row.LeafID
		}
		now := model.CurrentTimeMillis()

		for _, entry := range entries {
			id := entry.ID
			if id == "" {
				generated, genErr := newEntryID()
				if genErr != nil {
					return genErr
				}
				id = generated
			}

			created := entry.Created
			if created == 0 {
				created = now
			}

			parentID := entry.ParentID
			if parentID == "" {
				parentID = parent
			}

			payload, marshalErr := marshalEntryData(entry.Data)
			if marshalErr != nil {
				return marshalErr
			}

			seq++
			row := model.SessionEntryModel{
				ID:        id,
				SessionID: sessionID,
				ParentID:  parentID,
				Seq:       seq,
				Type:      entry.Type,
				Created:   created,
				Data:      payload,
			}
			if err := tx.Create(&row).Error; err != nil {
				return fmt.Errorf("append entry %s: %w", id, err)
			}
			parent = id
		}

		// Touching the session keeps its position in the sidebar honest.
		if err := tx.Model(&model.SessionModel{}).
			Where("id = ?", sessionID).
			Updates(map[string]any{"time_updated": now, "leaf_id": parent}).Error; err != nil {
			return fmt.Errorf("append entries: touch session: %w", err)
		}
		return nil
	})
}

// ListEntries walks the selected leaf's ancestry, not unrelated later turns.
func ListEntries(db *gorm.DB, sessionID, order string, limit int) ([]model.SessionEntryModel, error) {
	direction := "ASC"
	if strings.EqualFold(order, "desc") {
		direction = "DESC"
	}
	if limit <= 0 {
		limit = -1
	}
	const branch = `WITH RECURSIVE path(id,parent_id,seq) AS (
 SELECT id,parent_id,seq FROM session_entry WHERE session_id=? AND id=(SELECT COALESCE(leaf_id,(SELECT id FROM session_entry WHERE session_id=? ORDER BY seq DESC LIMIT 1)) FROM session WHERE id=?)
 UNION ALL SELECT p.id,p.parent_id,p.seq FROM session_entry p JOIN path c ON p.id=c.parent_id AND p.seq<c.seq WHERE p.session_id=?
 ) SELECT e.* FROM path JOIN session_entry e ON e.id=path.id ORDER BY path.seq `
	var rows []model.SessionEntryModel
	err := db.Raw(branch+direction+" LIMIT ?", sessionID, sessionID, sessionID, sessionID, limit).Scan(&rows).Error
	return rows, err
}

// CountEntries reports how many entries a session has.
func CountEntries(db *gorm.DB, sessionID string) (int64, error) {
	var count int64
	err := db.Model(&model.SessionEntryModel{}).Where("session_id = ?", sessionID).Count(&count).Error
	if err != nil {
		return 0, fmt.Errorf("count entries for %s: %w", sessionID, err)
	}
	return count, nil
}

// newEntryID returns an identifier for one log entry.
func newEntryID() (string, error) {
	var buf [10]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate entry id: %w", err)
	}
	return "ent_" + hex.EncodeToString(buf[:]), nil
}

// marshalEntryData stores an entry payload as JSON text.
func marshalEntryData(data any) (string, error) {
	switch value := data.(type) {
	case nil:
		return "", nil
	case json.RawMessage:
		return string(value), nil
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return "", fmt.Errorf("encode entry data: %w", err)
	}
	return string(encoded), nil
}
