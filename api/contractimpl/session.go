package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/hashline"
	hookspkg "auth/internal/hooks"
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
	}

	rows, err := session.List(rdb, filter)
	if err != nil {
		return nil, err
	}

	out := &contract.SessionListResponse{}
	out.Body = contract.SessionsResponse{
		Data:   make([]contract.SessionInfo, 0, len(rows)),
		Cursor: contract.SessionsResponseCursor{},
	}
	for _, row := range rows {
		out.Body.Data = append(out.Body.Data, sessionDTO(row))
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

	input := session.CreateInput{
		Team:        strings.TrimSpace(req.Body.Team),
		ID:          derefString(req.Body.ID),
		ParentID:    derefString(req.Body.ParentID),
		Title:       derefString(req.Body.Title),
		AgentID:     derefString(req.Body.Agent),
		Directory:   directory,
		Model:       marshalJSON(req.Body.Model),
		Metadata:    marshalJSON(req.Body.Metadata),
		Permissions: marshalJSON(req.Body.Permissions),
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
		if configured := agentConfig().Model; strings.TrimSpace(configured.ID) != "" {
			input.Model = json.RawMessage(fmt.Sprintf(
				`{"id":%q,"providerID":%q}`, configured.ID, configured.ProviderID,
			))
		}
	}

	d.Runs.workspace.Lock()
	defer d.Runs.workspace.Unlock()
	row, err := session.Create(db, input)
	if err != nil {
		return nil, err
	}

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

	out := &contract.SessionGetResponse{}
	out.Body = contract.SessionGetResponseBody{Data: sessionDTO(*row)}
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
	gate := d.Runs.gateFor(id)
	select {
	case gate <- struct{}{}:
		defer d.Runs.release(id)
	default:
		return nil, huma.Error409Conflict("session is running")
	}
	d.Runs.admissions.Lock()
	defer d.Runs.admissions.Unlock()
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := requireSession(tx, id); err != nil {
			return err
		}
		var children int64
		if err := tx.Model(&model.SessionModel{}).Where("parent_id = ?", id).Count(&children).Error; err != nil {
			return err
		}
		if children > 0 {
			return huma.Error409Conflict("remove child sessions before their parent")
		}
		for _, table := range []any{&model.SessionInboxModel{}, &model.SessionEntryModel{}, &model.TurnSnapshot{}} {
			if err := tx.Where("session_id = ?", id).Delete(table).Error; err != nil {
				return err
			}
		}
		return tx.Where("id = ?", id).Delete(&model.SessionModel{}).Error
	})
	if err != nil {
		return nil, err
	}
	hashline.Forget(id)
	d.Runs.forgetPrewalk(id)
	contract.PublishTypedEvent("session.deleted", map[string]any{"sessionID": id})

	// SessionEnd is observational: the session is already gone, so a hook cannot
	// refuse anything. It exists for the deployment that keeps its own record —
	// closing a ticket, archiving a transcript, releasing a lease.
	if hooks := turnHooks(); !hooks.Empty() && hooks.Count(hookspkg.EventSessionEnd) > 0 {
		hooks.Dispatch(context.WithoutCancel(context.Background()), hookspkg.EventSessionEnd, hookspkg.Input{
			SessionID: id,
			Reason:    "removed",
		})
	}

	return &contract.SessionRemoveResponse{}, nil
}
