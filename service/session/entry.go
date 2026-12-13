package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"gorm.io/gorm"

	"auth/internal/host/idgen"
	"auth/model"
)

var (
	onAppendHookMu sync.RWMutex
	onAppendHook   func(sessionID string)
)

// SetOnAppendHook registers an optional observer invoked after entries commit.
func SetOnAppendHook(fn func(sessionID string)) {
	onAppendHookMu.Lock()
	onAppendHook = fn
	onAppendHookMu.Unlock()
}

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

	err := db.Transaction(func(tx *gorm.DB) error {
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
	if err != nil {
		return err
	}
	onAppendHookMu.RLock()
	hook := onAppendHook
	onAppendHookMu.RUnlock()
	if hook != nil {
		hook(sessionID)
	}
	return nil
}

// ListEntries walks the selected leaf's ancestry, not unrelated later turns.
//
// CROSS JOIN fixes the join order so SQLite drives from the tiny recursive path
// CTE into session_entry's primary key instead of full-table scanning the entire
// session_entry table across all sessions.
func ListEntries(db *gorm.DB, sessionID, order string, limit int) ([]model.SessionEntryModel, error) {
	direction := "ASC"
	desc := strings.EqualFold(order, "desc")
	if desc {
		direction = "DESC"
	}
	if limit <= 0 {
		limit = -1
	}
	var rows []model.SessionEntryModel
	if desc && limit > 0 {
		// path already walks leaf -> root in strictly descending seq order, so
		// bounding the CTE avoids traversing thousands of older ancestors.
		const branchDesc = `WITH RECURSIVE path(id,parent_id,seq) AS (
 SELECT id,parent_id,seq FROM session_entry WHERE session_id=? AND id=(SELECT COALESCE(leaf_id,(SELECT id FROM session_entry WHERE session_id=? ORDER BY seq DESC LIMIT 1)) FROM session WHERE id=?)
 UNION ALL SELECT p.id,p.parent_id,p.seq FROM session_entry p JOIN path c ON p.id=c.parent_id AND p.seq<c.seq WHERE p.session_id=?
 LIMIT ?
 ) SELECT e.* FROM path CROSS JOIN session_entry e ON e.id=path.id ORDER BY path.seq DESC`
		err := db.Raw(branchDesc, sessionID, sessionID, sessionID, sessionID, limit).Scan(&rows).Error
		return rows, err
	}
	const branch = `WITH RECURSIVE path(id,parent_id,seq) AS (
 SELECT id,parent_id,seq FROM session_entry WHERE session_id=? AND id=(SELECT COALESCE(leaf_id,(SELECT id FROM session_entry WHERE session_id=? ORDER BY seq DESC LIMIT 1)) FROM session WHERE id=?)
 UNION ALL SELECT p.id,p.parent_id,p.seq FROM session_entry p JOIN path c ON p.id=c.parent_id AND p.seq<c.seq WHERE p.session_id=?
 ) SELECT e.* FROM path CROSS JOIN session_entry e ON e.id=path.id ORDER BY path.seq `
	err := db.Raw(branch+direction+" LIMIT ?", sessionID, sessionID, sessionID, sessionID, limit).Scan(&rows).Error
	return rows, err
}

// EntryMeta carries lightweight branch metadata without loading multi-megabyte
// JSON data payloads into Go memory.
type EntryMeta struct {
	ID       string `gorm:"column:id"`
	ParentID string `gorm:"column:parent_id"`
	Seq      int64  `gorm:"column:seq"`
	Type     string `gorm:"column:type"`
	Created  int64  `gorm:"column:created"`
	Role     string `gorm:"column:role"`
}

// ListEntryMetas walks the active branch like ListEntries but selects only
// structural columns plus the JSON message role, avoiding transferring large
// tool/diff payloads when callers only inspect turn boundaries or IDs.
func ListEntryMetas(db *gorm.DB, sessionID, order string, limit int) ([]EntryMeta, error) {
	direction := "ASC"
	desc := strings.EqualFold(order, "desc")
	if desc {
		direction = "DESC"
	}
	if limit <= 0 {
		limit = -1
	}
	const selectCols = `SELECT e.id, e.parent_id, e.seq, e.type, e.created,
 CASE WHEN e.type='message' AND json_valid(e.data) THEN COALESCE(json_extract(e.data, '$.role'), '') ELSE '' END AS role
 FROM path CROSS JOIN session_entry e ON e.id=path.id `
	var rows []EntryMeta
	if desc && limit > 0 {
		const branchDesc = `WITH RECURSIVE path(id,parent_id,seq) AS (
 SELECT id,parent_id,seq FROM session_entry WHERE session_id=? AND id=(SELECT COALESCE(leaf_id,(SELECT id FROM session_entry WHERE session_id=? ORDER BY seq DESC LIMIT 1)) FROM session WHERE id=?)
 UNION ALL SELECT p.id,p.parent_id,p.seq FROM session_entry p JOIN path c ON p.id=c.parent_id AND p.seq<c.seq WHERE p.session_id=?
 LIMIT ?
 ) `
		err := db.Raw(branchDesc+selectCols+"ORDER BY path.seq DESC", sessionID, sessionID, sessionID, sessionID, limit).Scan(&rows).Error
		return rows, err
	}
	const branch = `WITH RECURSIVE path(id,parent_id,seq) AS (
 SELECT id,parent_id,seq FROM session_entry WHERE session_id=? AND id=(SELECT COALESCE(leaf_id,(SELECT id FROM session_entry WHERE session_id=? ORDER BY seq DESC LIMIT 1)) FROM session WHERE id=?)
 UNION ALL SELECT p.id,p.parent_id,p.seq FROM session_entry p JOIN path c ON p.id=c.parent_id AND p.seq<c.seq WHERE p.session_id=?
 ) `
	err := db.Raw(branch+selectCols+"ORDER BY path.seq "+direction+" LIMIT ?", sessionID, sessionID, sessionID, sessionID, limit).Scan(&rows).Error
	return rows, err
}

// ListEntriesTail returns up to limit newest entries on the active branch in
// ascending seq order, along with whether older entries exist before them.
func ListEntriesTail(db *gorm.DB, sessionID string, limit int) ([]model.SessionEntryModel, bool, error) {
	if limit <= 0 {
		rows, err := ListEntries(db, sessionID, "asc", 0)
		return rows, false, err
	}
	const query = `WITH RECURSIVE path(id,parent_id,seq) AS (
 SELECT id,parent_id,seq FROM session_entry WHERE session_id=? AND id=(SELECT COALESCE(leaf_id,(SELECT id FROM session_entry WHERE session_id=? ORDER BY seq DESC LIMIT 1)) FROM session WHERE id=?)
 UNION ALL SELECT p.id,p.parent_id,p.seq FROM session_entry p JOIN path c ON p.id=c.parent_id AND p.seq<c.seq WHERE p.session_id=?
 LIMIT ?
 ) SELECT e.* FROM path CROSS JOIN session_entry e ON e.id=path.id ORDER BY path.seq ASC`
	var rows []model.SessionEntryModel
	if err := db.Raw(query, sessionID, sessionID, sessionID, sessionID, limit+1).Scan(&rows).Error; err != nil {
		return nil, false, err
	}
	hasOlder := len(rows) > limit
	if hasOlder {
		rows = rows[len(rows)-limit:]
	}
	return rows, hasOlder, nil
}

// ListEntriesFromEntry returns the target entry on the active branch followed by
// up to limit-1 newer entries in ascending seq order. Returns nil when entryID
// does not exist in sessionID or is not on the active branch.
func ListEntriesFromEntry(db *gorm.DB, sessionID, entryID string, limit int) ([]model.SessionEntryModel, error) {
	var target struct {
		Seq int64
	}
	res := db.Model(&model.SessionEntryModel{}).
		Select("seq").
		Where("id = ? AND session_id = ?", entryID, sessionID).
		Limit(1).
		Scan(&target)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = -1
	}
	const query = `WITH RECURSIVE path(id,parent_id,seq) AS (
 SELECT id,parent_id,seq FROM session_entry WHERE session_id=? AND id=(SELECT COALESCE(leaf_id,(SELECT id FROM session_entry WHERE session_id=? ORDER BY seq DESC LIMIT 1)) FROM session WHERE id=?)
 UNION ALL SELECT p.id,p.parent_id,p.seq FROM session_entry p JOIN path c ON p.id=c.parent_id AND p.seq<c.seq WHERE p.session_id=? AND p.seq>=?
 ) SELECT e.* FROM path CROSS JOIN session_entry e ON e.id=path.id WHERE path.seq>=? ORDER BY path.seq ASC LIMIT ?`
	var rows []model.SessionEntryModel
	if err := db.Raw(query, sessionID, sessionID, sessionID, sessionID, target.Seq, target.Seq, limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 || rows[0].ID != entryID {
		return nil, nil
	}
	return rows, nil
}

// HasEntryType reports whether the session has at least one entry of the given type.
func HasEntryType(db *gorm.DB, sessionID, entryType string) (bool, error) {
	var exists int
	err := db.Raw("SELECT EXISTS(SELECT 1 FROM session_entry WHERE session_id=? AND type=?)", sessionID, entryType).Scan(&exists).Error
	return exists != 0, err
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
	id, err := idgen.NewPrefixedULID("ent_")
	if err != nil {
		return "", fmt.Errorf("generate entry id: %w", err)
	}
	return id, nil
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
