package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"

	"auth/api/contract"
	hookspkg "auth/internal/core/hooks"
	"auth/internal/core/planmode"
	"auth/internal/workspace/hashline"
	"auth/model"
	"auth/service/session"
)

// sessionList answers the right-hand panel: the sessions of the selected
// project, most recently updated first unless the request asks otherwise.
func (d Deps) sessionList(in any) (any, error) {
	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}

	filter := session.Filter{}
	if req, ok := in.(*contract.SessionListRequest); ok {
		filter.ProjectID = string(req.Project)
		filter.Directory = string(req.Directory)
		filter.Subpath = string(req.Subpath)
		filter.Search = req.Search
		filter.Order = req.Order

		switch req.ParentID {
		case "null":
			// The contract spells "root sessions only" as the literal null.
			root := ""
			filter.ParentID = &root
		case "":
		default:
			parent := string(req.ParentID)
			filter.ParentID = &parent
		}

		switch req.Archived {
		case "true":
			archived := true
			filter.Archived = &archived
		case "false":
			archived := false
			filter.Archived = &archived
		}

		if limit, convErr := strconv.Atoi(req.Limit); convErr == nil && limit > 0 {
			filter.Limit = limit
		}
		filter.Cursor = strings.TrimSpace(string(req.Cursor))
	}

	rows, nextCursor, err := session.ListPage(rdb, filter)
	if err != nil {
		return nil, err
	}

	cursor := contract.SessionsResponseCursor{}
	if nextCursor != "" {
		next := contract.SessionsCursor(nextCursor)
		cursor.Next = &next
	}
	out := &contract.SessionListResponse{}
	out.Body = contract.SessionsResponse{
		Data:   make([]contract.SessionInfo, 0, len(rows)),
		Cursor: cursor,
	}
	for _, row := range rows {
		dto := sessionDTO(row)
		overlayAgySubagentSessionInfo(row, &dto)
		out.Body.Data = append(out.Body.Data, dto)
	}
	return out, nil
}

// sessionCreate opens a conversation. Its location decides the project, which is
// how a new conversation shows up under the folder the user picked.
func (d Deps) sessionCreate(in any) (any, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}

	req, ok := in.(*contract.SessionCreateRequest)
	if !ok {
		return nil, humaBadRequest("invalid session create request")
	}

	directory := ""
	if req.Body.Location != nil {
		directory = string(req.Body.Location.Directory)
	}
	if directory == "" {
		directory = d.Directory
	}
	if directory == "" {
		return nil, humaBadRequest("a directory is required to create a session")
	}

	customID := derefString(req.Body.ID)
	if customID != "" {
		if err := session.ValidateID(customID); err != nil {
			return nil, humaBadRequest(err.Error())
		}
	}
	agentID := derefString(req.Body.Agent)
	if strings.TrimSpace(agentID) == "" {
		agentID = planmode.DefaultAgent(agentConfig().PlanMode.Enabled)
	}
	input := session.CreateInput{
		Team:        strings.TrimSpace(req.Body.Team),
		ID:          customID,
		ParentID:    derefString(req.Body.ParentID),
		Title:       derefString(req.Body.Title),
		AgentID:     agentID,
		Directory:   directory,
		Model:       marshalJSON(req.Body.Model),
		Metadata:    marshalJSON(req.Body.Metadata),
		Permissions: marshalJSON(req.Body.Permissions),
	}
	if planmode.Active(agentID) {
		input.PrePlanModel = configuredDefaultModelJSON()
	}

	if input.Team != "" {
		lead, err := teamLeadModel(db, input.Team)
		if err != nil {
			return nil, err
		}
		input.Model = marshalJSON(&lead)
	}

	// A session created without a model runs on the one the settings page
	// configured, so changing it there decides what new conversations start on.
	if len(strings.TrimSpace(string(input.Model))) == 0 {
		if planmode.Active(agentID) {
			if ref := planModelRef(); ref != nil {
				input.Model = marshalJSON(ref)
			}
		}
		if len(strings.TrimSpace(string(input.Model))) == 0 {
			if configured := agentConfig().Model; strings.TrimSpace(configured.ID) != "" {
				ref := contract.ModelRef{
					ID:         configured.ID,
					ProviderID: contract.ProviderID(configured.ProviderID),
					Variant:    variantPtr(configured.Variant),
				}
				input.Model = marshalJSON(&ref)
			}
		}
	}

	d.Runs.workspace.Lock()
	defer d.Runs.workspace.Unlock()
	row, err := session.Create(db, input)
	if err != nil {
		return nil, err
	}
	if row.ParentID != "" {
		seedChildACPForkSource(db, row.ParentID, row.ID, row.Directory)
	}
	contract.PublishTypedEvent("session.created", map[string]any{"sessionID": row.ID})

	out := &contract.SessionCreateResponse{}
	out.Body = contract.SessionCreateResponseBody{Data: sessionDTO(*row)}
	return out, nil
}

// sessionGet returns one conversation.
func (d Deps) sessionGet(in any) (any, error) {
	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}

	id, _ := requestedString(in, "SessionID")
	row, err := session.Get(rdb, id)
	if errors.Is(err, session.ErrNotFound) {
		return nil, sessionNotFound(id)
	}
	if err != nil {
		return nil, err
	}

	dto := sessionDTO(*row)
	overlayAgySubagentSessionInfo(*row, &dto)
	out := &contract.SessionGetResponse{}
	out.Body = contract.SessionGetResponseBody{Data: dto}
	return out, nil
}

// derefString reads an optional string-typed value from a request.
func derefString[T ~string](value *T) string {
	if value == nil {
		return ""
	}
	return string(*value)
}

// marshalJSON stores an optional request document as the row's text column.
func marshalJSON[T any](value *T) json.RawMessage {
	if value == nil {
		return nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return encoded
}

func (d Deps) sessionRemove(req *contract.SessionRemoveRequest) (any, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	id := string(req.SessionID)
	if !d.Runs.tryAcquire(id) {
		return nil, huma.Error409Conflict("session is running")
	}
	heldGates := []string{id}
	defer func() {
		for i := len(heldGates) - 1; i >= 0; i-- {
			d.Runs.release(heldGates[i])
		}
	}()
	d.Runs.admissions.Lock()
	defer d.Runs.admissions.Unlock()
	var removedIDs []string
	var removedSnapshots int64
	var sessionDir string
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := requireSession(tx, id); err != nil {
			return err
		}
		_ = tx.Model(&model.SessionModel{}).Where("id = ?", id).Select("directory").Scan(&sessionDir).Error
		// Cascade-delete descendants alongside the parent session (matching OpenCode),
		// refusing only if a descendant is actively running or holds its execution gate.
		queue := []string{id}
		seen := map[string]bool{id: true}
		for len(queue) > 0 {
			curr := queue[0]
			queue = queue[1:]
			removedIDs = append(removedIDs, curr)
			var children []string
			if err := tx.Model(&model.SessionModel{}).Where("parent_id = ?", curr).Pluck("id", &children).Error; err != nil {
				return err
			}
			for _, childID := range children {
				if seen[childID] {
					continue
				}
				if d.Runs.active(childID) != nil || !d.Runs.tryAcquire(childID) {
					return huma.Error409Conflict("child session is running")
				}
				heldGates = append(heldGates, childID)
				seen[childID] = true
				queue = append(queue, childID)
			}
		}
		for _, table := range []any{&model.SessionInboxModel{}, &model.SessionEntryModel{}, &model.TurnSnapshot{}} {
			res := tx.Where("session_id IN ?", removedIDs).Delete(table)
			if res.Error != nil {
				return res.Error
			}
			if _, ok := table.(*model.TurnSnapshot); ok {
				removedSnapshots = res.RowsAffected
			}
		}
		return tx.Where("id IN ?", removedIDs).Delete(&model.SessionModel{}).Error
	})
	if err != nil {
		return nil, err
	}
	for _, rid := range removedIDs {
		hashline.Forget(rid)
		if d.Jobs != nil {
			d.Jobs.CancelSession(rid)
		}
		if d.ShellSnapshots != nil {
			d.ShellSnapshots.Cleanup(rid)
		}
		d.Runs.forgetSession(rid)
		forms.CancelSession(rid)
		permissions.CancelSession(rid)
		_ = os.RemoveAll(localRoot(rid))
		if d.Search != nil {
			d.Search.NotifySessionDeleted(rid)
		}
		contract.PublishTypedEvent("session.deleted", map[string]any{"sessionID": rid})
	}
	if removedSnapshots > 0 {
		go d.sweepSnapshotBlobs()
	}

	// SessionEnd is observational: the session is already gone, so a hook cannot
	// refuse anything. It exists for the deployment that keeps its own record —
	// closing a ticket, archiving a transcript, releasing a lease.
	if hooks := turnHooks(sessionDir); !hooks.Empty() && hooks.Count(hookspkg.EventSessionEnd) > 0 {
		hooks.Dispatch(context.WithoutCancel(context.Background()), hookspkg.EventSessionEnd, hookspkg.Input{
			SessionID:  id,
			ProjectDir: sessionDir,
			Reason:     "removed",
		})
	}

	for _, removedID := range removedIDs {
		d.MsgCache.InvalidateSession(removedID)
	}
	return &contract.SessionRemoveResponse{}, nil
}
