package contractimpl

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"auth/api/contract"
	"auth/model"
	"auth/service/session"

	"gorm.io/gorm"
)

// sessionSwitchModel records the model a session runs on.
//
// The composer keeps its own copy of the selection, but the turn is run by the
// server, so the choice has to reach the row: session.prompt reads it from
// there when it picks a provider.
func (d Deps) sessionSwitchModel(in any) (any, error) {
	req, ok := in.(*contract.SessionSwitchModelRequest)
	if !ok {
		return nil, humaBadRequest("invalid model request")
	}

	sessionID := string(req.SessionID)
	if strings.TrimSpace(req.Body.Model.ID) == "" {
		return nil, humaBadRequest("model id is required")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}
	if err := requireSession(db, sessionID); err != nil {
		return nil, err
	}

	encoded, err := json.Marshal(req.Body.Model)
	if err != nil {
		return nil, fmt.Errorf("encode model: %w", err)
	}
	persist := func() error {
		return db.Model(&model.SessionModel{}).Where("id = ?", sessionID).
			Updates(map[string]any{"model": string(encoded), "team": ""}).Error
	}
	if err := d.Runs.selectModel(sessionID, persist); err != nil {
		return nil, fmt.Errorf("store model: %w", err)
	}
	clearACPContextUsage(db, sessionID)

	contract.PublishTypedEvent("session.model.selected", map[string]any{
		"sessionID": sessionID,
		// The client stores this straight into a "model-switched" timeline entry
		// and reads model.providerID from it, so the event carries the whole
		// reference rather than the two halves of it.
		"model": req.Body.Model,
	})

	return &contract.SessionSwitchModelResponse{}, nil
}

// sessionSwitchAgent records the agent a session runs on.
func (d Deps) sessionSwitchAgent(in any) (any, error) {
	req, ok := in.(*contract.SessionSwitchAgentRequest)
	if !ok {
		return nil, humaBadRequest("invalid agent request")
	}

	sessionID := string(req.SessionID)
	if strings.TrimSpace(string(req.Body.Agent)) == "" {
		return nil, humaBadRequest("agent id is required")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}
	if err := requireSession(db, sessionID); err != nil {
		return nil, err
	}

	if err := db.Model(&model.SessionModel{}).Where("id = ?", sessionID).
		Update("agent", string(req.Body.Agent)).Error; err != nil {
		return nil, fmt.Errorf("store agent: %w", err)
	}

	contract.PublishTypedEvent("session.agent.selected", map[string]any{
		"sessionID": sessionID,
		"agent":     string(req.Body.Agent),
	})

	return &contract.SessionSwitchAgentResponse{}, nil
}

// requireSession rejects a switch for a session that does not exist, so a typo
// never writes a row nobody reads.
func requireSession(db *gorm.DB, sessionID string) error {
	_, err := session.Get(db, sessionID)
	if err == nil {
		return nil
	}
	if errors.Is(err, session.ErrNotFound) {
		return sessionNotFound(sessionID)
	}
	return err
}
