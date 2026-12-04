package contractimpl

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/llm"
	"auth/internal/piagent"
	"auth/internal/piagentcoddy"
	"auth/model"
	"auth/service/provider"
	"auth/service/session"
)

// defaultSystemPrompt is what the agent is told about itself.
//
// pi's whole thesis is that a frontier model already knows what a coding agent
// is, so this stays short on purpose. The coddy prompt package is not wired yet;
// when it is, this is the place it replaces.
const defaultSystemPrompt = "You are a coding agent working in the user's project directory. " +
	"Be brief. Use tools when they help, and answer in the language the user writes in."

// replayLimit bounds how much history a prompt replays into the agent.
const replayLimit = 2000

// sessionPrompt runs a turn: it replays the log, calls the model, and appends
// what the agent produced.
//
// The turn is synchronous. The caller is the composer, which shows a working
// indicator until the request settles and then reads the transcript again, so
// returning once the turn is finished is exactly what it expects.
func (d Deps) sessionPrompt(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.SessionPromptRequest)
	if !ok {
		return nil, humaBadRequest("invalid prompt request")
	}

	sessionID := string(req.SessionID)
	text := strings.TrimSpace(req.Body.Text)
	if text == "" {
		return nil, humaBadRequest("prompt text is required")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	row, err := session.Get(db, sessionID)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return nil, humaNotFound(fmt.Sprintf("session not found: %s", sessionID))
		}
		return nil, err
	}

	providers, err := provider.List(db)
	if err != nil {
		return nil, err
	}
	providerRow, modelID, err := pickProviderModel(providers, row.Model)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}

	streamProvider, err := llm.NewProvider(llm.ProviderInput{
		Name:    providerRow.Name,
		Type:    providerRow.Type,
		Model:   modelID,
		APIKey:  providerRow.APIKey,
		BaseURL: providerRow.BaseURL,
	})
	if err != nil {
		return nil, humaBadRequest(fmt.Sprintf("provider %s: %v", providerRow.Name, err))
	}

	replayed, err := replayMessages(db, sessionID)
	if err != nil {
		return nil, err
	}

	// The composer renders the prompt optimistically under an id it mints, then
	// reconciles that row with the durable echo. The row it reconciles against is
	// this prompt's own log entry, so the entry carries the client's id: written
	// under a fresh id the placeholder and the stored message are two rows, and
	// the reader sees their own message twice while it still looks unsent.
	userID := newMessageID()
	if req.Body.ID != nil {
		if given := strings.TrimSpace(string(*req.Body.ID)); given != "" {
			userID = given
		}
	}
	delivery := contract.SessionInboxDeliverySteer
	if req.Body.Delivery != nil && *req.Body.Delivery != "" {
		delivery = *req.Body.Delivery
	}
	userMessage := piagent.UserMessage{
		Content:   piagent.UserText(text),
		Timestamp: time.Now().UnixMilli(),
	}
	encodedUser, err := piagent.EncodeAgentMessage(userMessage)
	if err != nil {
		return nil, fmt.Errorf("encode prompt: %w", err)
	}
	if err := session.Append(db, sessionID, session.Entry{
		ID:      userID,
		Type:    "message",
		Data:    json.RawMessage(encodedUser),
		Created: userMessage.Timestamp,
	}); err != nil {
		return nil, fmt.Errorf("persist prompt: %w", err)
	}

	contract.PublishTypedEvent("session.inbox.enqueued", map[string]any{
		"sessionID": sessionID,
		"inboxID":   userID,
		"item": map[string]any{
			"type":     "user",
			"delivery": string(delivery),
			"payload":  map[string]any{"text": text},
		},
	})
	// The turn runs from here, so the prompt is no longer waiting on admission.
	// Without this the composer keeps the row in its waiting state for the whole
	// turn, beside the message it was reconciled with.
	contract.PublishTypedEvent("session.inbox.delivered", map[string]any{
		"sessionID": sessionID,
		"inboxID":   userID,
	})

	agent := piagent.NewAgent(piagent.AgentOptions{
		SessionID: sessionID,
		// The adapter is handed the one provider this turn resolved to. Resolving
		// per turn is what lets a session switch models without a restart.
		StreamFn: piagentcoddy.NewStreamFn(func(piagent.ModelRef) (llm.Provider, error) {
			return streamProvider, nil
		}),
		InitialState: &piagent.AgentInitialState{
			SystemPrompt: defaultSystemPrompt,
			Model: piagent.ModelRef{
				ID:       modelID,
				Provider: providerRow.ID,
				API:      providerRow.Type,
				BaseURL:  providerRow.BaseURL,
			},
			Messages: replayed,
		},
	})

	// The turn streams to the client as it is produced: one step per assistant
	// message, with the text, reasoning and tool blocks inside it, and one log
	// entry at the end under the same id the stream used. A reload therefore
	// reads the row the stream already built instead of a second copy of it.
	turn := &streamTurn{
		sessionID: sessionID,
		agent:     contract.AgentID(row.AgentID),
		model:     contract.ModelRef{ID: modelID, ProviderID: contract.ProviderID(providerRow.ID)},
	}

	appendErrors := make([]error, 0, 1)
	agent.Subscribe(func(_ context.Context, event piagent.AgentEvent) error {
		switch event.Type {
		case piagent.EventMessageStart:
			if event.Message == nil || event.Message.Role() == "user" {
				return nil
			}
			turn.start()
			return nil

		case piagent.EventMessageUpdate:
			if event.AssistantMessageEvent != nil {
				turn.stream(*event.AssistantMessageEvent)
			}
			return nil

		case piagent.EventToolExecutionUpdate:
			contract.PublishTypedEvent("session.tool.progress", map[string]any{
				"sessionID":          sessionID,
				"assistantMessageID": turn.id,
				"id":                 event.ToolCallID,
				"metadata":           objectOf(event.PartialResult),
			})
			return nil

		case piagent.EventToolExecutionEnd:
			// The tool's own content is the answer the reader wants, so a failed
			// execution still publishes what it produced alongside the error.
			if event.IsError {
				contract.PublishTypedEvent("session.tool.failed", map[string]any{
					"sessionID":          sessionID,
					"assistantMessageID": turn.id,
					"id":                 event.ToolCallID,
					"error":              map[string]any{"type": "tool.execution", "message": string(event.Result)},
					"executed":           true,
				})
				return nil
			}
			contract.PublishTypedEvent("session.tool.success", map[string]any{
				"sessionID":          sessionID,
				"assistantMessageID": turn.id,
				"id":                 event.ToolCallID,
				"metadata":           map[string]any{},
				"content":            toolContentOf(event.Result),
				"executed":           true,
			})
			return nil

		case piagent.EventMessageEnd:
			// The prompt row was written above, under the id the composer knows.
			if event.Message == nil || event.Message.Role() == "user" {
				return nil
			}

			turn.end(event.Message)

			encoded, err := piagent.EncodeAgentMessage(event.Message)
			if err != nil {
				appendErrors = append(appendErrors, err)
				return nil
			}

			if err := session.Append(db, sessionID, session.Entry{
				// The entry carries the id the stream used, so a transcript read
				// after the turn returns the row the client already built.
				ID:      turn.id,
				Type:    "message",
				Data:    turn.stamped(encoded),
				Created: time.Now().UnixMilli(),
			}); err != nil {
				appendErrors = append(appendErrors, err)
				return nil
			}

			contract.PublishTypedEvent("message.updated", map[string]any{
				"sessionID": sessionID,
				"role":      event.Message.Role(),
			})
			return nil
		}
		return nil
	})

	contract.PublishTypedEvent("session.execution.started", map[string]any{"sessionID": sessionID})

	runErr := agent.PromptText(ctx, text)

	if len(appendErrors) > 0 {
		contract.PublishTypedEvent("session.execution.failed", map[string]any{
			"sessionID": sessionID,
			"error":     appendErrors[0].Error(),
		})
		return nil, fmt.Errorf("persist turn: %w", appendErrors[0])
	}
	if runErr != nil {
		contract.PublishTypedEvent("session.execution.failed", map[string]any{
			"sessionID": sessionID,
			"error":     runErr.Error(),
		})
		return nil, humaBadRequest(runErr.Error())
	}

	// A failed turn is recorded as a message rather than returned, which is what
	// lets the UI show it in the transcript instead of losing it in a toast.
	if state := agent.State(); state.ErrorMessage != "" {
		contract.PublishTypedEvent("session.execution.failed", map[string]any{
			"sessionID": sessionID,
			"error":     state.ErrorMessage,
		})
	} else {
		contract.PublishTypedEvent("session.execution.succeeded", map[string]any{"sessionID": sessionID})
	}

	// The turn closes with a stored idle marker. It is what tells a reader where
	// one turn ends and the next begins, so a turn's duration and token rate are
	// measured from its own prompt instead of drifting back to the first one in
	// the conversation. Idle entries are not replayed into the agent.
	idleOutcome := "succeeded"
	if runErr != nil || agent.State().ErrorMessage != "" {
		idleOutcome = "failed"
	}
	if err := session.Append(db, sessionID, session.Entry{
		ID:      newMessageID(),
		Type:    "idle",
		Data:    map[string]any{"outcome": idleOutcome},
		Created: time.Now().UnixMilli(),
	}); err != nil {
		appendErrors = append(appendErrors, fmt.Errorf("persist idle marker: %w", err))
	}

	out := &contract.SessionPromptResponse{}
	out.Body.Data = contract.SessionInboxUser{
		ID:        contract.SessionMessageID(userID),
		Type:      "user",
		SessionID: req.SessionID,
		Delivery:  delivery,
		Payload:   contract.SessionInboxUserPayload{Text: text},
		Time:      contract.SessionInboxUserTime{Created: float64(userMessage.Timestamp)},
	}
	return out, nil
}

// replayMessages turns the stored log back into agent messages.
//
// Only message entries replay; a compaction or a model change is state about
// the log, not something a model reads.
func replayMessages(db *gorm.DB, sessionID string) ([]piagent.AgentMessage, error) {
	rows, err := session.ListEntries(db, sessionID, "asc", replayLimit)
	if err != nil {
		return nil, err
	}

	messages := make([]piagent.AgentMessage, 0, len(rows))
	for _, row := range rows {
		if row.Type != "message" {
			continue
		}
		message, decodeErr := piagent.DecodeAgentMessage(json.RawMessage(row.Data))
		if decodeErr != nil {
			// One unreadable row must not refuse the turn: skip it and let the
			// rest of the conversation carry on.
			continue
		}
		messages = append(messages, message)
	}
	return messages, nil
}

// pickProviderModel chooses the provider row and model a turn runs on.
//
// The order is the session's own choice, then the row's default model, then the
// first model the user kept. It fails loudly rather than guessing a model the
// provider may not serve.
func pickProviderModel(rows []model.ProviderModel, sessionModel string) (model.ProviderModel, string, error) {
	// The contract stores the model as {id, providerID}; the composer talks about
	// a modelID. Both spellings are accepted so a row written by either works.
	var selected struct {
		ProviderID string `json:"providerID"`
		ModelID    string `json:"modelID"`
		ID         string `json:"id"`
	}
	if strings.TrimSpace(sessionModel) != "" {
		_ = json.Unmarshal([]byte(sessionModel), &selected)
	}

	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		if selected.ProviderID != "" && row.ID != selected.ProviderID {
			continue
		}

		modelID := selected.ModelID
		if modelID == "" {
			modelID = selected.ID
		}
		// The picker and the stored row may spell the model as
		// "providerID/modelID"; the provider wants the bare name.
		if slash := strings.LastIndex(modelID, "/"); slash >= 0 {
			modelID = modelID[slash+1:]
		}
		if modelID == "" {
			modelID = row.DefaultModel
		}
		if modelID == "" {
			if kept := provider.KeptModels(row); len(kept) > 0 {
				modelID = kept[0].ID
			}
		}
		if modelID == "" {
			continue
		}
		return row, modelID, nil
	}

	return model.ProviderModel{}, "", errors.New("no model available: add a provider and pick a model in settings")
}

// newMessageID mints the id of one stored message.
//
// The transcript's schema keys on the msg_ prefix, and the entry store's own ids
// are generic, so the prompt assigns the message id itself.
func newMessageID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("msg_%d", time.Now().UnixNano())
	}
	return "msg_" + hex.EncodeToString(buf)
}
