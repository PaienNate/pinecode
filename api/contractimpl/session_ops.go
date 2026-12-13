package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/llm"
	"auth/internal/workspace/hashline"
	"auth/internal/workspace/snapshot"
	"auth/model"
	"auth/service/session"
)

// This file holds the session operations the composer's commands reach for:
// rename, archive, fork, undo/redo and compaction. They are all edits to the
// append-only log or to the session row, so each one publishes the event the
// client uses to rebuild that part of the transcript instead of leaving it to
// the next full read.

// sessionUpdate renames, archives or reconfigures a session.
func (d Deps) sessionUpdate(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.SessionUpdateRequest)
	if !ok {
		return nil, humaBadRequest("invalid session update request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	sessionID := string(req.SessionID)
	row, err := d.sessionAt(db, sessionID)
	if err != nil {
		return nil, err
	}

	updates := map[string]any{"time_updated": time.Now().UnixMilli()}
	regenerate := req.Body.Title != nil && strings.TrimSpace(*req.Body.Title) == ""
	if regenerate {
		if err := regenerateSessionTitle(ctx, db, *row, d.Statistics); err != nil {
			return nil, err
		}
	}
	if req.Body.Title != nil && !regenerate {
		updates["title"] = strings.TrimSpace(*req.Body.Title)
	}
	if req.Body.Archived != nil {
		// Archiving is a timestamp, not a flag: the list orders by when a session
		// was put away, and zero is how "not archived" is stored everywhere else.
		var archived int64
		if *req.Body.Archived {
			archived = time.Now().UnixMilli()
		}
		updates["time_archived"] = archived
	}
	if req.Body.Metadata != nil {
		updates["metadata"] = string(marshalJSON(req.Body.Metadata))
	}
	if req.Body.Permissions != nil {
		updates["permission"] = string(marshalJSON(req.Body.Permissions))
	}

	if err := db.Model(&model.SessionModel{}).Where("id = ?", sessionID).Updates(updates).Error; err != nil {
		return nil, err
	}

	if req.Body.Title != nil && !regenerate {
		if d.Search != nil {
			d.Search.NotifySessionTitleChanged(sessionID)
		}
		contract.PublishTypedEvent("session.renamed", map[string]any{"sessionID": sessionID, "title": updates["title"]})
	}
	if req.Body.Archived != nil {
		kind := "session.unarchived"
		if *req.Body.Archived {
			kind = "session.archived"
		}
		contract.PublishTypedEvent(kind, map[string]any{"sessionID": sessionID})
	}
	if req.Body.Metadata != nil {
		contract.PublishTypedEvent("session.metadata.updated", map[string]any{"sessionID": sessionID, "metadata": req.Body.Metadata})
	}
	if req.Body.Permissions != nil {
		contract.PublishTypedEvent("session.permissions", map[string]any{"sessionID": sessionID, "permissions": req.Body.Permissions})
	}
	return &contract.SessionUpdateResponse{}, nil
}

// sessionRevertStage marks the message a confirmed revert would cut back to
// and (unless req.Body.Files is explicitly false) surgically restores files
// modified by the reverted turns back to their pre-turn snapshots.
//
// Staging is separate from committing because the reader picks the point first
// and confirms after: nothing of their transcript changes until they do, and
// clearing the revert restores the workspace to its pre-stage state.
func (d Deps) sessionRevertStage(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.SessionRevertStageRequest)
	if !ok {
		return nil, humaBadRequest("invalid revert request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	sessionID := string(req.SessionID)
	messageID := strings.TrimSpace(string(req.Body.MessageID))
	if messageID == "" {
		return nil, humaBadRequest("a messageID is required to stage a revert")
	}

	if d.Runs != nil {
		if err := d.tryExecution(sessionID); err != nil {
			return nil, err
		}
		defer d.Runs.release(sessionID)
		d.Runs.admissions.Lock()
		defer d.Runs.admissions.Unlock()
	}

	row, err := d.sessionAt(db, sessionID)
	if err != nil {
		return nil, err
	}

	wantFiles := req.Body.Files == nil || *req.Body.Files
	revertResult, updates, err := d.applyRevertStage(ctx, db, row, messageID, wantFiles)
	if err != nil {
		return nil, err
	}
	updates["revert_message_id"] = messageID
	updates["time_updated"] = time.Now().UnixMilli()

	if err := db.Model(&model.SessionModel{}).
		Where("id = ?", sessionID).
		Updates(updates).Error; err != nil {
		return nil, err
	}

	revertPayload := map[string]any{"messageID": messageID}
	if revertResult.Snapshot != nil && *revertResult.Snapshot != "" {
		revertPayload["snapshot"] = *revertResult.Snapshot
	}
	if len(revertResult.Files) > 0 {
		revertPayload["files"] = revertResult.Files
	}
	contract.PublishLocatedEvent("session.revert.staged", row.Directory, map[string]any{
		"sessionID": sessionID,
		"revert":    revertPayload,
	})

	out := &contract.SessionRevertStageResponse{}
	out.Body = contract.SessionRevertStageResponseBody{
		Data: revertResult,
	}
	return out, nil
}

// applyRevertStage computes the OpenCode-compatible per-file restore map across
// turns at or after messageID, restores workspace files through os.Root, and
// returns the contract SessionRevert plus DB column updates.
func (d Deps) applyRevertStage(
	ctx context.Context,
	db *gorm.DB,
	row *model.SessionModel,
	boundaryMsgID string,
	wantFiles bool,
) (contract.SessionRevert, map[string]any, error) {
	result := contract.SessionRevert{
		MessageID: contract.SessionMessageID(boundaryMsgID),
	}
	updates := map[string]any{}

	store := d.snapshotStore()
	if store == nil || row.Directory == "" {
		return result, updates, nil
	}

	// Previously reverted paths (when switching target point inside an active
	// revert session, e.g. Undo -> Undo -> Undo-Rewind).
	prevPaths := decodeRevertFilePaths(row.RevertFiles)
	var originalRaw []byte
	var originalManifest *snapshot.Manifest
	snapshotID := strings.TrimSpace(row.RevertSnapshotID)

	if row.RevertFilesApplied && len(row.RevertRestoreSnapshot) > 0 {
		originalRaw = row.RevertRestoreSnapshot
		originalManifest, _ = snapshot.DecodeManifest(originalRaw)
	}

	// If switching to files=false while files were previously reverted, undo
	// the previously applied file rollback back to originalManifest.
	if !wantFiles {
		if originalManifest != nil && len(prevPaths) > 0 {
			if err := d.restorePathsToManifest(ctx, store, row.ID, row.Directory, prevPaths, originalManifest); err != nil {
				return result, nil, err
			}
		}
		updates["revert_snapshot_id"] = ""
		updates["revert_restore_snapshot"] = nil
		updates["revert_files"] = ""
		updates["revert_files_applied"] = false
		return result, updates, nil
	}

	// Collect turn snapshots for every turn at or after boundaryMsgID on the active branch.
	turnSnaps, err := d.turnSnapshotsFromBoundary(db, row.ID, boundaryMsgID)
	if err != nil {
		return result, nil, err
	}
	for _, snap := range turnSnaps {
		if snap.Directory != "" && snap.Directory != row.Directory {
			return result, nil, huma.Error409Conflict("revert target spans a workspace move")
		}
	}

	// Compute surgical per-file targets: for every file changed by any reverted
	// turn, record the earliest Before entry (first turn wins). Untouched files
	// (such as manual edits by the user in an IDE) are never added to targets.
	targetFiles := make(map[string]*snapshot.Entry)
	for _, snap := range turnSnaps {
		beforeM, okB := snapshot.DecodeManifest(snap.Before)
		afterM, okA := snapshot.DecodeManifest(snap.After)
		if !okB || !okA {
			continue
		}
		for _, rel := range snapshot.ChangedPathsManifest(beforeM, afterM) {
			if _, already := targetFiles[rel]; already {
				continue
			}
			if entry, exists := beforeM.Files[rel]; exists {
				copied := entry
				targetFiles[rel] = &copied
			} else {
				targetFiles[rel] = nil
			}
		}
	}

	// If nothing was captured or no files were touched by the reverted turns
	// (e.g. legacy session without v2 snapshots, or pure-chat turns), gracefully
	// unwind any prior staged file rollback and keep conversation-only revert.
	if len(targetFiles) == 0 && len(prevPaths) == 0 {
		return result, updates, nil
	}

	// Capture the original pre-revert workspace once on first file-reverting stage.
	if originalManifest == nil {
		originalRaw, originalManifest = d.captureTurn(ctx, row.Directory, d.latestSessionManifest(row.ID))
		if originalManifest == nil {
			log.Printf("revert snapshot capture unavailable for session %s; rewinding conversation only", row.ID)
			return result, updates, nil
		}
		if snapshotID == "" {
			snapshotID = "snp_" + strings.TrimPrefix(newMessageID(), "msg_")
		}
	}

	// Combine previous revert cleanup (restore prevPaths -> originalManifest)
	// with the new targetFiles overlay, matching OpenCode's SessionRevert.plan.
	restoreMap := make(map[string]*snapshot.Entry, len(prevPaths)+len(targetFiles))
	for _, rel := range prevPaths {
		if entry, exists := originalManifest.Files[rel]; exists {
			copied := entry
			restoreMap[rel] = &copied
		} else {
			restoreMap[rel] = nil
		}
	}
	for rel, entry := range targetFiles {
		restoreMap[rel] = entry
	}

	if len(restoreMap) > 0 {
		root, rootErr := d.fileRoot(row.Directory)
		if rootErr != nil {
			return result, nil, rootErr
		}
		_, restoreErr := store.Restore(ctx, root, row.Directory, restoreMap)
		_ = root.Close()
		if restoreErr != nil {
			return result, nil, huma.Error409Conflict(fmt.Sprintf("failed to restore workspace files: %v", restoreErr))
		}
		hashline.Forget(row.ID)
	}

	// Compute diffs for the UI between original (pre-undo) and current disk state.
	var diffs []contract.FileDiffInfo
	if len(targetFiles) > 0 {
		targetPaths := make([]string, 0, len(targetFiles))
		for rel := range targetFiles {
			targetPaths = append(targetPaths, rel)
		}
		sort.Strings(targetPaths)
		if afterRestoreRaw, _ := d.captureTurn(ctx, row.Directory, originalManifest); len(afterRestoreRaw) > 0 {
			if rawDiffs, diffErr := store.DiffSnapshots(originalRaw, afterRestoreRaw, targetPaths, 3); diffErr == nil {
				diffs = convertFileDiffs(rawDiffs)
			}
		}
	}

	if len(diffs) > 0 {
		sid := contract.SnapshotID(snapshotID)
		result.Snapshot = &sid
		result.Files = diffs
		diffsJSON, _ := json.Marshal(diffs)
		updates["revert_snapshot_id"] = snapshotID
		updates["revert_restore_snapshot"] = originalRaw
		updates["revert_files"] = string(diffsJSON)
		updates["revert_files_applied"] = true
	} else {
		updates["revert_snapshot_id"] = ""
		updates["revert_restore_snapshot"] = nil
		updates["revert_files"] = ""
		updates["revert_files_applied"] = false
	}

	return result, updates, nil
}

func (d Deps) restorePathsToManifest(
	ctx context.Context,
	store *snapshot.Store,
	sessionID string,
	dir string,
	paths []string,
	target *snapshot.Manifest,
) error {
	if store == nil || target == nil || len(paths) == 0 {
		return nil
	}
	restoreMap := make(map[string]*snapshot.Entry, len(paths))
	for _, rel := range paths {
		if entry, exists := target.Files[rel]; exists {
			copied := entry
			restoreMap[rel] = &copied
		} else {
			restoreMap[rel] = nil
		}
	}
	root, err := d.fileRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if _, err := store.Restore(ctx, root, dir, restoreMap); err != nil {
		return huma.Error409Conflict(fmt.Sprintf("failed to restore workspace files: %v", err))
	}
	hashline.Forget(sessionID)
	return nil
}

func (d Deps) turnSnapshotsFromBoundary(db *gorm.DB, sessionID, boundaryMsgID string) ([]model.TurnSnapshot, error) {
	entries, err := session.ListEntries(db, sessionID, "asc", 0)
	if err != nil {
		return nil, err
	}
	type turnSpan struct {
		prompts []string
		idleID  string
	}
	var turns []*turnSpan
	var current *turnSpan
	startTurn := -1

	for _, entry := range entries {
		switch entry.Type {
		case "idle":
			if current != nil {
				current.idleID = entry.ID
				current = nil
			}
		case "message":
			var msg struct {
				Role string `json:"role"`
			}
			if json.Unmarshal([]byte(entry.Data), &msg) != nil || msg.Role != "user" {
				continue
			}
			if current == nil {
				current = &turnSpan{}
				turns = append(turns, current)
			}
			current.prompts = append(current.prompts, entry.ID)
			if startTurn == -1 && (entry.ID == boundaryMsgID || string(messageID(entry.ID)) == boundaryMsgID) {
				startTurn = len(turns) - 1
			}
		}
	}
	if startTurn < 0 {
		return nil, nil
	}

	idleIDs := make([]string, 0, len(turns)-startTurn)
	for _, turn := range turns[startTurn:] {
		if turn.idleID != "" {
			idleIDs = append(idleIDs, turn.idleID)
		}
	}
	if len(idleIDs) == 0 {
		return nil, nil
	}

	var rows []model.TurnSnapshot
	if err := db.Where("session_id = ? AND idle_id IN ?", sessionID, idleIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	byID := make(map[string]model.TurnSnapshot, len(rows))
	for _, r := range rows {
		byID[r.IdleID] = r
	}
	ordered := make([]model.TurnSnapshot, 0, len(idleIDs))
	for _, id := range idleIDs {
		if r, ok := byID[id]; ok {
			ordered = append(ordered, r)
		}
	}
	return ordered, nil
}

func decodeRevertFilePaths(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var diffs []contract.FileDiffInfo
	if json.Unmarshal([]byte(raw), &diffs) != nil {
		return nil
	}
	paths := make([]string, 0, len(diffs))
	seen := make(map[string]bool, len(diffs))
	for _, d := range diffs {
		if d.File != "" && !seen[d.File] {
			seen[d.File] = true
			paths = append(paths, d.File)
		}
	}
	return paths
}

// sessionRevertClear drops a staged revert and restores any reverted workspace
// files back to the pre-stage snapshot (Redo).
func (d Deps) sessionRevertClear(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.SessionRevertClearRequest)
	if !ok {
		return nil, humaBadRequest("invalid revert request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	sessionID := string(req.SessionID)
	if d.Runs != nil {
		if err := d.tryExecution(sessionID); err != nil {
			return nil, err
		}
		defer d.Runs.release(sessionID)
		d.Runs.admissions.Lock()
		defer d.Runs.admissions.Unlock()
	}

	row, err := d.sessionAt(db, sessionID)
	if err != nil {
		return nil, err
	}

	if row.RevertFilesApplied && len(row.RevertRestoreSnapshot) > 0 {
		if originalManifest, ok := snapshot.DecodeManifest(row.RevertRestoreSnapshot); ok {
			prevPaths := decodeRevertFilePaths(row.RevertFiles)
			if err := d.restorePathsToManifest(ctx, d.snapshotStore(), sessionID, row.Directory, prevPaths, originalManifest); err != nil {
				return nil, err
			}
		}
	}

	if err := db.Model(&model.SessionModel{}).
		Where("id = ?", sessionID).
		Updates(map[string]any{
			"revert_message_id":       "",
			"revert_snapshot_id":      "",
			"revert_restore_snapshot": nil,
			"revert_files":            "",
			"revert_files_applied":    false,
			"time_updated":            time.Now().UnixMilli(),
		}).Error; err != nil {
		return nil, err
	}

	contract.PublishLocatedEvent("session.revert.cleared", row.Directory, map[string]any{"sessionID": sessionID})
	return &contract.SessionRevertClearResponse{}, nil
}

// sessionRevertCommit cuts the transcript back to the staged boundary.
//
// Everything from the staged message on is removed, which is what makes an undo
// an undo: the reader gets their prompt back in the composer and the answer it
// produced is gone from the log, so the next turn does not see it.
func (d Deps) sessionRevertCommit(in any) (any, error) {
	req, ok := in.(*contract.SessionRevertCommitRequest)
	if !ok {
		return nil, humaBadRequest("invalid revert request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	sessionID := string(req.SessionID)
	if d.Runs != nil {
		if err := d.tryExecution(sessionID); err != nil {
			return nil, err
		}
		defer d.Runs.release(sessionID)
		d.Runs.admissions.Lock()
		defer d.Runs.admissions.Unlock()
	}

	row, err := d.sessionAt(db, sessionID)
	if err != nil {
		return nil, err
	}

	boundary := strings.TrimSpace(row.RevertMessageID)
	if boundary == "" {
		// Committing nothing is a no-op, not an error: the composer calls it
		// before a prompt whenever a revert might be staged.
		return &contract.SessionRevertCommitResponse{}, nil
	}

	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := rewindLeaf(tx, sessionID, boundary); err != nil {
			return err
		}
		return tx.Model(&model.SessionModel{}).Where("id = ?", sessionID).Updates(map[string]any{
			"revert_message_id":       "",
			"revert_snapshot_id":      "",
			"revert_restore_snapshot": nil,
			"revert_files":            "",
			"revert_files_applied":    false,
			"time_updated":            time.Now().UnixMilli(),
		}).Error
	}); err != nil {
		return nil, err
	}
	hashline.Forget(sessionID)
	llm.ForgetACPConversation(sessionID)
	if updated, rerr := d.sessionAt(db, sessionID); rerr == nil && updated.LeafID != nil {
		switchACPBranchBinding(db, sessionID, *updated.LeafID)
	} else {
		switchACPBranchBinding(db, sessionID, "")
	}
	if d.Runs != nil {
		d.Runs.forgetPrewalk(sessionID)
	}
	contract.PublishTypedEvent("session.revert.committed", map[string]any{"sessionID": sessionID, "to": boundary})
	return &contract.SessionRevertCommitResponse{}, nil
}

// Rewind only the selected path. Old descendants remain navigable in the tree.
func rewindLeaf(db *gorm.DB, sessionID, boundaryID string) error {
	rows, err := session.ListEntries(db, sessionID, "desc", 0)
	if err != nil {
		return err
	}
	for _, boundary := range rows {
		if boundary.ID != boundaryID && string(messageID(boundary.ID)) != boundaryID {
			continue
		}
		pending := db.Where("session_id = ? AND status = ?", sessionID, model.SessionInboxPending)
		var admitted model.SessionInboxModel
		q := db.Where("session_id=? AND id=?", sessionID, boundary.ID).Limit(1).Find(&admitted)
		if q.Error != nil {
			return q.Error
		}
		if q.RowsAffected != 0 {
			pending = pending.Where("row_id >= ?", admitted.RowID)
		} else {
			pending = pending.Where("created >= ?", boundary.Created)
		}
		if err := pending.Delete(&model.SessionInboxModel{}).Error; err != nil {
			return err
		}
		return db.Model(&model.SessionModel{}).Where("id=?", sessionID).UpdateColumn("leaf_id", boundary.ParentID).Error
	}
	return humaBadRequest("revert boundary is not on the current branch")
}

// sessionCompact folds the conversation on the reader's request.
//
// Unlike the automatic trigger this never declines for a short session: a
// manual /compact folds everything and keeps nothing verbatim, so a reader can
// reclaim the window whenever they want to.
func (d Deps) sessionCompact(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.SessionCompactRequest)
	if !ok {
		return nil, humaBadRequest("invalid compact request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	sessionID := string(req.SessionID)
	row, err := d.sessionAt(db, sessionID)
	if err != nil {
		return nil, err
	}

	// When the session runs on an ACP agent that advertises a native `/compact`
	// command (e.g. agy acp), forward compaction directly to the agent instead of
	// rejecting it. Minimal ACP agents that do not advertise `compact` get a clear
	// capability error without sending an unsupported command.
	if acpProv, isACP := sessionACPProvider(db, row.Model); isACP {
		if !llm.HasACPCommandFor(acpProv.Name, "compact") {
			return nil, humaBadRequest("当前 ACP 代理未提供原生 /compact 命令，上下文由代理自行管理")
		}
		delivery := contract.SessionInboxDeliverySteer
		if req.Body.Delivery != nil && *req.Body.Delivery != "" {
			delivery = *req.Body.Delivery
		}
		admitted, admitErr := d.admitUserPrompt(ctx, db, row, contract.SessionPromptRequestBody{
			ID:       req.Body.ID,
			Text:     "/compact",
			Delivery: &delivery,
		})
		if admitErr != nil {
			return nil, admitErr
		}
		out := &contract.SessionCompactResponse{}
		out.Body = contract.SessionCompactResponseBody{Data: contract.SessionInboxCompaction{
			ID:        admitted.Body.Data.ID,
			SessionID: req.SessionID,
			Type:      "compaction",
			Delivery:  delivery,
			Payload: map[string]any{
				"acpNative": true,
				"command":   "/compact",
			},
			Time: contract.SessionInboxCompactionTime{Created: float64(time.Now().UnixMilli())},
		}}
		return out, nil
	}

	if err := d.tryExecution(sessionID); err != nil {
		return nil, err
	}
	defer d.Runs.release(sessionID)
	summarizer, providerID, modelID, err := d.summarizerFor(db, *row)
	if err != nil {
		return nil, err
	}

	settings := compactionSettings{
		force:         true,
		contextWindow: sessionContextWindow(db, *row),
		model:         modelID,
		providerID:    providerID,
		jobs:          d.Jobs,
	}

	if req.Body.ID != nil {
		settings.inputID = string(*req.Body.ID)
	}
	settings.reason = "manual"
	result, err := runCompaction(ctx, db, sessionID, summarizer, settings)
	if err != nil {
		if errors.Is(err, errNothingToCompact) {
			return nil, humaBadRequest("nothing to compact")
		}
		return nil, err
	}
	if result.EntryID == "" {
		if settings.inputID != "" {
			contract.PublishTypedEvent("session.inbox.cancelled", map[string]any{
				"sessionID": sessionID,
				"inboxID":   settings.inputID,
			})
		}
		return nil, huma.Error409Conflict("compaction refused by hook")
	}

	delivery := contract.SessionInboxDeliverySteer
	if req.Body.Delivery != nil && *req.Body.Delivery != "" {
		delivery = *req.Body.Delivery
	}

	out := &contract.SessionCompactResponse{}
	out.Body = contract.SessionCompactResponseBody{Data: contract.SessionInboxCompaction{
		ID:        contract.SessionMessageID(result.EntryID),
		SessionID: req.SessionID,
		Type:      "compaction",
		Delivery:  delivery,
		Payload: map[string]any{
			"summary":      result.Summary,
			"tokensBefore": result.TokensBefore,
			"folded":       result.Folded,
		},
		Time: contract.SessionInboxCompactionTime{Created: float64(time.Now().UnixMilli())},
	}}

	return out, nil
}
