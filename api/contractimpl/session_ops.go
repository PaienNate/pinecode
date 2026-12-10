package contractimpl

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/hashline"
	"auth/internal/llm"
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

	// TODO(snapshot): Workspace file rollback (`req.Body.Files`) is not backed by
	// a snapshot store yet. Revert currently rewinds the session conversation tree
	// (`leaf_id`) only; the UI copy explicitly informs the user of this boundary.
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
		return tx.Model(&model.SessionModel{}).Where("id = ?", sessionID).Updates(map[string]any{"revert_message_id": "", "time_updated": time.Now().UnixMilli()}).Error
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
