package contractimpl

import (
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/workspace/snapshot"
	"auth/model"
	"auth/service/session"
)

const (
	snapshotSweepGrace = time.Hour
)

var (
	fallbackSnapshotMu    sync.Mutex
	fallbackSnapshotStore *snapshot.Store
)

func (d Deps) snapshotStore() *snapshot.Store {
	if d.Snapshots != nil {
		return d.Snapshots
	}
	fallbackSnapshotMu.Lock()
	defer fallbackSnapshotMu.Unlock()
	if fallbackSnapshotStore == nil {
		if st, err := snapshot.NewStore(filepath.Join("data", "snapshots")); err == nil {
			fallbackSnapshotStore = st
		}
	}
	return fallbackSnapshotStore
}

// SweepSnapshotBlobs deletes unreferenced snapshot blobs older than the grace
// window based on all TurnSnapshot rows and active SessionModel restore points.
func (d Deps) SweepSnapshotBlobs() {
	d.sweepSnapshotBlobs()
}

// sweepSnapshotBlobs deletes unreferenced snapshot blobs older than the grace
// window based on all TurnSnapshot rows and active SessionModel restore points.
func (d Deps) sweepSnapshotBlobs() {
	if d.Lifetime != nil && d.Lifetime.Err() != nil {
		return
	}
	store := d.snapshotStore()
	if store == nil {
		return
	}
	db, err := d.rdb()
	if err != nil {
		return
	}
	refs := make(map[string]struct{})

	var turns []model.TurnSnapshot
	if err := db.Select("before", "after").Find(&turns).Error; err == nil {
		for _, turn := range turns {
			snapshot.CollectReferencedHashes(refs, turn.Before, turn.After)
		}
	}
	var sessions []model.SessionModel
	if err := db.Select("revert_restore_snapshot").Where("revert_restore_snapshot IS NOT NULL").Find(&sessions).Error; err == nil {
		for _, row := range sessions {
			snapshot.CollectReferencedHashes(refs, row.RevertRestoreSnapshot)
		}
	}
	if removed, err := store.Sweep(refs, snapshotSweepGrace); err != nil {
		log.Printf("snapshot blob sweep failed: %v", err)
	} else if removed > 0 {
		log.Printf("snapshot blob sweep removed %d unreferenced blobs", removed)
	}
}

func (d Deps) latestSessionManifest(sessionID string) *snapshot.Manifest {
	if sessionID == "" {
		return nil
	}
	db, err := d.rdb()
	if err != nil {
		return nil
	}
	var last model.TurnSnapshot
	if err := db.Select("after").Where("session_id = ?", sessionID).Order("idle_id DESC").Limit(1).Find(&last).Error; err != nil || len(last.After) == 0 {
		return nil
	}
	m, _ := snapshot.DecodeManifest(last.After)
	return m
}

func (d Deps) captureTurn(ctx context.Context, dir string, prev *snapshot.Manifest) ([]byte, *snapshot.Manifest) {
	store := d.snapshotStore()
	if store == nil {
		return nil, nil
	}
	root, err := d.fileRoot(dir)
	if err != nil {
		return nil, nil
	}
	defer func() { _ = root.Close() }()

	capCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	instanceData, err := filepath.Abs("data")
	if err != nil {
		return nil, nil
	}
	if canonical, symErr := filepath.EvalSymlinks(instanceData); symErr == nil {
		instanceData = canonical
	}
	manifest, err := store.Capture(capCtx, root, dir, prev, func(rel string) bool {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if pathWithin(instanceData, full) {
			return true
		}
		canonical, symErr := filepath.EvalSymlinks(full)
		return symErr == nil && (canonical != full || pathWithin(instanceData, canonical))
	})
	if err != nil {
		log.Printf("turn snapshot unavailable: %v", err)
		return nil, nil
	}
	raw, err := snapshot.EncodeManifest(manifest)
	if err != nil {
		log.Printf("encode turn snapshot: %v", err)
		return nil, nil
	}
	return raw, manifest
}

func convertFileDiffs(diffs []snapshot.FileDiff) []contract.FileDiffInfo {
	out := make([]contract.FileDiffInfo, 0, len(diffs))
	for _, d := range diffs {
		item := contract.FileDiffInfo{
			File:      d.File,
			Status:    d.Status,
			Additions: d.Additions,
			Deletions: d.Deletions,
			Patch:     d.Patch,
		}
		if d.More {
			more := true
			item.More = &more
		}
		out = append(out, item)
	}
	return out
}

func (d Deps) sessionDiff(req *contract.SessionDiffRequest) (any, error) {
	db, err := d.rdb()
	if err != nil {
		return nil, err
	}
	id := string(req.SessionID)
	if _, err := d.sessionAt(db, id); err != nil {
		return nil, err
	}
	lines := 3
	if req.Context != "" {
		lines, err = strconv.Atoi(req.Context)
		if err != nil || lines < 0 || lines > 10000 {
			return nil, humaBadRequest("invalid diff context")
		}
	}
	entries, err := session.ListEntries(db, id, "asc", 0)
	if err != nil {
		return nil, err
	}
	out := &contract.SessionDiffResponse{}
	out.Body.Data = []contract.FileDiffInfo{}
	type boundary struct{ end string }
	var turns []*boundary
	byPrompt := map[contract.SessionMessageID]int{}
	var current *boundary
	for _, row := range entries {
		switch row.Type {
		case "idle":
			if current != nil {
				current.end = row.ID
				current = nil
			}
		case "message":
			var msg struct {
				Role string `json:"role"`
			}
			if json.Unmarshal([]byte(row.Data), &msg) != nil || msg.Role != "user" {
				continue
			}
			if current == nil {
				current = &boundary{}
				turns = append(turns, current)
			}
			byPrompt[messageID(row.ID)] = len(turns) - 1
		}
	}
	if len(turns) == 0 && req.From == "" && req.To == "" {
		return out, nil
	}
	first := len(turns) - 1
	if req.From != "" {
		n, ok := byPrompt[req.From]
		if !ok {
			return nil, messageNotFound(id, string(req.From))
		}
		first = n
	}
	last := first
	if req.To != "" {
		n, ok := byPrompt[req.To]
		if !ok {
			return nil, messageNotFound(id, string(req.To))
		}
		last = n
	}
	if first < 0 || last < first {
		return nil, humaBadRequest("invalid turn range")
	}
	if turns[last].end == "" {
		// In-progress turn has no completed snapshot yet; return an empty list
		// instead of 409 so live UI diff panels stay quiet.
		return out, nil
	}
	ids := make([]string, 0, last-first+1)
	for _, turn := range turns[first : last+1] {
		ids = append(ids, turn.end)
	}
	var captures []model.TurnSnapshot
	if err := db.Select("idle_id", "directory").Where("session_id = ? AND idle_id IN ?", id, ids).Find(&captures).Error; err != nil {
		return nil, err
	}
	if len(captures) != len(ids) {
		// Pre-snapshot turns have no captured snapshots; return empty diff list.
		return out, nil
	}
	byID := map[string]model.TurnSnapshot{}
	for _, capture := range captures {
		byID[capture.IdleID] = capture
	}
	start, end := byID[ids[0]], byID[ids[len(ids)-1]]
	for _, capture := range captures {
		if capture.Directory != start.Directory {
			return nil, huma.Error409Conflict("turn range spans a workspace move")
		}
	}
	if err := db.Select("before").Where("session_id = ? AND idle_id = ?", id, start.IdleID).Take(&start).Error; err != nil {
		return nil, err
	}
	if err := db.Select("after").Where("session_id = ? AND idle_id = ?", id, end.IdleID).Take(&end).Error; err != nil {
		return nil, err
	}
	diffs, err := d.snapshotStore().DiffSnapshots(start.Before, end.After, nil, lines)
	if err != nil {
		return nil, err
	}
	out.Body.Data = convertFileDiffs(diffs)
	return out, nil
}

// latestUserEntryID finds the most recent user message entry ID on the active branch.
func latestUserEntryID(db *gorm.DB, sessionID string) string {
	entries, err := session.ListEntries(db, sessionID, "desc", 0)
	if err != nil {
		return ""
	}
	for _, row := range entries {
		if row.Type != "message" {
			continue
		}
		var msg struct {
			Role string `json:"role"`
		}
		if json.Unmarshal([]byte(row.Data), &msg) == nil && msg.Role == "user" {
			return row.ID
		}
	}
	return ""
}

// changedFilesFromCaptures returns the sorted relative paths whose contents
// changed between two serialized turn snapshots.
func changedFilesFromCaptures(beforeRaw, afterRaw []byte) []string {
	return snapshot.ChangedPaths(beforeRaw, afterRaw)
}
