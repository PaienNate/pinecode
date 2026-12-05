package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"auth/api/contract"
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
		if err := regenerateSessionTitle(ctx, db, *row); err != nil {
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

// sessionFork copies a session's transcript into a new session.
//
// A fork is a new conversation the reader can take somewhere else without
// losing the answers they already have, so the copy carries the messages up to
// the point they chose and nothing else: the parent keeps its own future.
func (d Deps) sessionFork(in any) (any, error) {
	req, ok := in.(*contract.SessionForkRequest)
	if !ok {
		return nil, humaBadRequest("invalid session fork request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	sessionID := string(req.SessionID)
	parent, err := d.sessionAt(db, sessionID)
	if err != nil {
		return nil, err
	}

	// A fork stops before the message the reader picked; without one it copies
	// the whole transcript.
	before := ""
	if req.Body.Before != nil {
		before = strings.TrimSpace(string(*req.Body.Before))
	}

	rows, err := session.ListEntries(db, sessionID, "asc", forkEntryLimit)
	if err != nil {
		return nil, err
	}

	created, err := session.Create(db, session.CreateInput{
		ParentID:    parent.ParentID,
		Title:       forkTitle(parent.Title),
		AgentID:     parent.AgentID,
		Directory:   parent.Directory,
		Model:       json.RawMessage(parent.Model),
		Metadata:    json.RawMessage(parent.Metadata),
		Permissions: json.RawMessage(parent.Permissions),
	})
	if err != nil {
		return nil, err
	}

	entries := make([]session.Entry, 0, len(rows))
	for _, row := range rows {
		if before != "" && row.ID == before {
			break
		}
		// Only conversation replays; a model switch or a compaction is state
		// about the parent's log, not something the fork should inherit.
		if row.Type != "message" {
			continue
		}
		entries = append(entries, session.Entry{
			// The entry id is a global primary key, so a fork cannot reuse the
			// parent's: the row would collide with the very entry it copies. The
			// transcript content is what a fork keeps; ids are per session.
			Type:    row.Type,
			Created: row.Created,
			Data:    json.RawMessage(row.Data),
		})
	}

	if len(entries) > 0 {
		if err := session.Append(db, created.ID, entries...); err != nil {
			return nil, err
		}
	}

	contract.PublishTypedEvent("session.forked", map[string]any{
		"sessionID": created.ID,
		"parentID":  sessionID,
	})

	out := &contract.SessionForkResponse{}
	out.Body = contract.SessionForkResponseBody{Data: sessionDTO(*created)}
	return out, nil
}

// forkEntryLimit bounds how much of a transcript a fork copies.
const forkEntryLimit = 100000

func forkTitle(title string) string {
	if strings.TrimSpace(title) == "" {
		return ""
	}
	return title + " (fork)"
}

// sessionRevertStage marks the message a confirmed revert would cut back to.
//
// Staging is separate from committing because the reader picks the point first
// and confirms after: nothing of their transcript changes until they do.
func (d Deps) sessionRevertStage(in any) (any, error) {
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

	if _, err := d.sessionAt(db, sessionID); err != nil {
		return nil, err
	}

	if err := db.Model(&model.SessionModel{}).
		Where("id = ?", sessionID).
		Updates(map[string]any{
			"revert_message_id": messageID,
			"time_updated":      time.Now().UnixMilli(),
		}).Error; err != nil {
		return nil, err
	}

	contract.PublishTypedEvent("session.revert.staged", map[string]any{
		"sessionID": sessionID,
		"revert":    map[string]any{"messageID": messageID},
	})

	out := &contract.SessionRevertStageResponse{}
	out.Body = contract.SessionRevertStageResponseBody{
		Data: contract.SessionRevert{MessageID: contract.SessionMessageID(messageID)},
	}
	return out, nil
}

// sessionRevertClear drops a staged revert without touching the transcript.
func (d Deps) sessionRevertClear(in any) (any, error) {
	req, ok := in.(*contract.SessionRevertClearRequest)
	if !ok {
		return nil, humaBadRequest("invalid revert request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	sessionID := string(req.SessionID)
	if _, err := d.sessionAt(db, sessionID); err != nil {
		return nil, err
	}

	if err := db.Model(&model.SessionModel{}).
		Where("id = ?", sessionID).
		Updates(map[string]any{"revert_message_id": ""}).Error; err != nil {
		return nil, err
	}

	contract.PublishTypedEvent("session.revert.cleared", map[string]any{"sessionID": sessionID})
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
		if err := deleteEntriesFrom(tx, sessionID, boundary); err != nil {
			return err
		}
		return tx.Model(&model.SessionModel{}).Where("id = ?", sessionID).Updates(map[string]any{"revert_message_id": "", "time_updated": time.Now().UnixMilli()}).Error
	}); err != nil {
		return nil, err
	}
	contract.PublishTypedEvent("session.revert.committed", map[string]any{"sessionID": sessionID, "to": boundary})
	return &contract.SessionRevertCommitResponse{}, nil
}

// deleteEntriesFrom removes the boundary entry and everything after it.
func deleteEntriesFrom(db *gorm.DB, sessionID, boundaryID string) error {
	var boundary model.SessionEntryModel
	// The client names a message, the log stores an entry: a generated entry is
	// `ent_…` while the client sees it as `msg_…`, and a prompt admitted under
	// the composer's own id keeps that id verbatim. Both spellings have to find
	// the same row or a commit silently deletes nothing.
	candidates := []string{boundaryID}
	if bare := strings.TrimPrefix(boundaryID, "msg_"); bare != boundaryID {
		candidates = append(candidates, bare, "ent_"+bare)
	}

	err := db.Where("session_id = ? AND id IN ?", sessionID, candidates).First(&boundary).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// The boundary no longer exists, which a previous commit explains.
			// Nothing to cut back to, so nothing is deleted.
			return nil
		}
		return err
	}

	// Admission order is authoritative even when several inputs share a millisecond.
	var admitted model.SessionInboxModel
	q := db.Where("session_id = ? AND id = ?", sessionID, boundary.ID).Limit(1).Find(&admitted)
	if q.Error != nil {
		return q.Error
	}
	pending := db.Where("session_id = ?", sessionID)
	if q.RowsAffected > 0 {
		pending = pending.Where("row_id >= ?", admitted.RowID)
	} else {
		pending = pending.Where("created >= ?", boundary.Created)
	}
	if err := pending.Delete(&model.SessionInboxModel{}).Error; err != nil {
		return err
	}
	return db.Where("session_id = ? AND seq >= ?", sessionID, boundary.Seq).
		Delete(&model.SessionEntryModel{}).Error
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

	summarizer, modelID, err := d.summarizerFor(db, *row)
	if err != nil {
		return nil, err
	}

	settings := compactionSettings{force: true, model: modelID}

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
