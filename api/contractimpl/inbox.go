package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/model"
)

// This file is the session inbox: the queue the composer shows.
//
// It exists because the two queues in the picture are not the same queue. pi's
// steering and follow-up queues are a pipe into the next model call: they hold
// bare messages, have no ids, and cannot be re-ordered or cancelled. The
// composer needs the opposite — a row per prompt, with an id the reader can
// point at, an order they can change, and a delivery they can switch. So the
// inbox is the authority and pi's queues are only where a decided item is handed
// off. Collapsing the two would either lose the reader's affordances or invent
// them in a library that has no business knowing about a UI.

// inboxItem is one pending prompt as the planner sees it.
type inboxItem struct {
	SessionID string
	ID        string
	Type      string
	Delivery  contract.SessionInboxDelivery
	Created   int64
	Payload   map[string]any
}

// isInboxPrompt reports whether the item carries text a model reads. A
// compaction or a move is control work the runner handles itself.
func (item inboxItem) isPrompt() bool {
	return item.Type == "user" || item.Type == "synthetic"
}

// inboxBoundary is what one drain boundary decides to do.
type inboxBoundary struct {
	// Control is the control item to handle first, if one is chosen.
	Control *inboxItem
	// Prompts are the prompts to deliver at this boundary, in order.
	Prompts []inboxItem
	// Parked means items are pending but this boundary may not take them.
	Parked bool
	// Empty means nothing is pending.
	Empty bool
}

// plan decides what one boundary takes from the pending inbox.
//
// The rules are the ones opencode settled on, and each fixes a failure that is
// easy to reproduce:
//
//   - steers go before anything else, because a steer means "before the next
//     model call" and the reader typed it expecting that;
//   - a move changes the Location the turn runs in, so a compaction is never
//     pulled across it — the summary would describe the wrong directory;
//   - within a boundary a compaction runs before the steers ahead of it, so
//     their text stays verbatim after the checkpoint instead of inside the
//     summary that was meant to precede them;
//   - a queued prompt is taken one at a time, and only at an input boundary, so
//     queued work cannot overtake the turn it waits behind.
func plan(pending []inboxItem, reach string) inboxBoundary {
	if len(pending) == 0 {
		return inboxBoundary{Empty: true}
	}

	steers := make([]inboxItem, 0, len(pending))
	for _, item := range pending {
		if item.Delivery == contract.SessionInboxDeliverySteer {
			steers = append(steers, item)
		}
	}

	prompts := make([]inboxItem, 0, len(steers))
	var control *inboxItem
	for index := range steers {
		item := steers[index]
		if !item.isPrompt() {
			chosen := item
			control = &chosen
			break
		}
		prompts = append(prompts, item)
	}

	if control != nil && (len(prompts) == 0 || control.Type == "compaction") {
		return inboxBoundary{Control: control}
	}
	if len(prompts) > 0 {
		return inboxBoundary{Prompts: prompts}
	}

	var queued *inboxItem
	for index := range pending {
		if pending[index].Delivery != contract.SessionInboxDeliveryQueue {
			continue
		}
		chosen := pending[index]
		queued = &chosen
		break
	}
	if queued == nil {
		return inboxBoundary{Empty: true}
	}

	if queued.isPrompt() {
		if reach != "input" {
			return inboxBoundary{Parked: true}
		}
		return inboxBoundary{Prompts: []inboxItem{*queued}}
	}

	if reach == "steer" {
		return inboxBoundary{Parked: true}
	}
	return inboxBoundary{Control: queued}
}

// inboxPending lists the items still waiting, in admission order.
func inboxPending(db *gorm.DB, sessionID string) ([]inboxItem, error) {
	var rows []model.SessionInboxModel
	err := db.
		Where("session_id = ? AND status = ?", sessionID, model.SessionInboxPending).
		Order("row_id asc").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}

	out := make([]inboxItem, 0, len(rows))
	for _, row := range rows {
		out = append(out, inboxItemOf(row))
	}
	return out, nil
}

func inboxItemOf(row model.SessionInboxModel) inboxItem {
	payload := map[string]any{}
	if trimmed := strings.TrimSpace(row.Payload); trimmed != "" {
		_ = json.Unmarshal([]byte(trimmed), &payload)
	}

	return inboxItem{
		SessionID: row.SessionID,
		ID:        row.ID,
		Type:      row.Type,
		Delivery:  contract.SessionInboxDelivery(row.Delivery),
		Created:   row.Created,
		Payload:   payload,
	}
}

// inboxAdmit records a waiting prompt and tells every client about it.
//
// The row comes first and the event second, so a client that reacts to the
// event can read the item back: an event that arrives before its row is
// visible makes the composer render a row it cannot inspect.
func inboxAdmit(db *gorm.DB, sessionID, id, kind string, delivery contract.SessionInboxDelivery, created int64, payload map[string]any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	row := model.SessionInboxModel{
		ID:        id,
		SessionID: sessionID,
		Type:      kind,
		Delivery:  string(delivery),
		Status:    model.SessionInboxPending,
		Created:   created,
		Payload:   string(encoded),
	}
	if err := db.Create(&row).Error; err != nil {
		return err
	}

	contract.PublishTypedEvent("session.inbox.enqueued", map[string]any{
		"sessionID": sessionID,
		"inboxID":   id,
		"item": map[string]any{
			"type":     kind,
			"delivery": string(delivery),
			"payload":  payload,
		},
	})
	return nil
}

// inboxSettle moves an item out of the waiting list.
func inboxSettle(db *gorm.DB, sessionID, id, status string) error {
	result := db.Model(&model.SessionInboxModel{}).
		Where("id = ? AND session_id = ? AND status = ?", id, sessionID, model.SessionInboxPending).
		Update("status", status)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return humaNotFound(errInboxItemGone.Error())
	}

	switch status {
	case model.SessionInboxDelivered:
		contract.PublishTypedEvent("session.inbox.delivered", map[string]any{
			"sessionID": sessionID,
			"inboxID":   id,
		})
	case model.SessionInboxCancelled:
		contract.PublishTypedEvent("session.inbox.cancelled", map[string]any{
			"sessionID": sessionID,
			"inboxID":   id,
		})
	}
	return nil
}

// inboxSetDelivery switches how a waiting item is delivered.
func inboxSetDelivery(db *gorm.DB, sessionID, id string, delivery contract.SessionInboxDelivery) error {
	result := db.Model(&model.SessionInboxModel{}).
		Where("id = ? AND session_id = ? AND status = ?", id, sessionID, model.SessionInboxPending).
		Update("delivery", string(delivery))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return humaNotFound(errInboxItemGone.Error())
	}

	contract.PublishTypedEvent("session.inbox.delivery.changed", map[string]any{
		"sessionID": sessionID,
		"inboxID":   id,
		"delivery":  string(delivery),
	})
	return nil
}

// sessionInboxList answers with the prompts still waiting.
func (d Deps) sessionInboxList(in any) (any, error) {
	req, ok := in.(*contract.SessionInboxListRequest)
	if !ok {
		return nil, humaBadRequest("invalid inbox request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	items, err := inboxPending(db, string(req.SessionID))
	if err != nil {
		return nil, err
	}

	out := &contract.SessionInboxListResponse{}
	out.Body = contract.SessionInboxListResponseBody{Data: make([]contract.SessionInboxInfo, 0, len(items))}
	for _, item := range items {
		out.Body.Data = append(out.Body.Data, inboxInfoOf(item))
	}
	return out, nil
}

// inboxInfoOf projects a waiting item onto the wire.
func inboxInfoOf(item inboxItem) contract.SessionInboxInfo {
	switch item.Type {
	case "user":
		payload := contract.SessionInboxUserPayload{}
		if raw, err := json.Marshal(item.Payload); err == nil {
			_ = json.Unmarshal(raw, &payload)
		}
		return contract.SessionInboxInfo{Value: contract.SessionInboxUser{
			ID:        contract.SessionMessageID(item.ID),
			SessionID: contract.SessionID(item.SessionID),
			Type:      "user",
			Delivery:  item.Delivery,
			Payload:   payload,
			Time:      contract.SessionInboxUserTime{Created: float64(item.Created)},
		}}
	case "synthetic":
		payload := contract.SessionInboxSyntheticPayload{}
		if raw, err := json.Marshal(item.Payload); err == nil {
			_ = json.Unmarshal(raw, &payload)
		}
		return contract.SessionInboxInfo{Value: contract.SessionInboxSynthetic{
			ID:        contract.SessionMessageID(item.ID),
			SessionID: contract.SessionID(item.SessionID),
			Type:      "synthetic",
			Delivery:  item.Delivery,
			Payload:   payload,
			Time:      contract.SessionInboxSyntheticTime{Created: float64(item.Created)},
		}}
	default:
		// A kind this server does not produce is reported as a generic item so
		// the list stays length-stable, but it carries no payload the client can
		// act on.
		return contract.SessionInboxInfo{Value: map[string]any{
			"id":        item.ID,
			"sessionID": item.SessionID,
			"type":      item.Type,
			"delivery":  string(item.Delivery),
			"payload":   item.Payload,
			"time":      map[string]any{"created": item.Created},
		}}
	}
}

// sessionInboxCancel drops a waiting prompt.
//
// A cancelled item is marked, not deleted: the row is what a reconnecting client
// compares its optimistic list against, and a missing row cannot be told apart
// from one that was never admitted.
func (d Deps) sessionInboxCancel(in any) (any, error) {
	req, ok := in.(*contract.SessionInboxCancelRequest)
	if !ok {
		return nil, humaBadRequest("invalid inbox request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	sessionID := string(req.SessionID)
	inboxID := string(req.InboxID)

	if err := inboxSettle(db, sessionID, inboxID, model.SessionInboxCancelled); err != nil {
		return nil, err
	}

	// The item may already have been handed to pi's queue for this turn. Marking
	// the row is what the list reads; the queued copy is dropped with the turn's
	// queues when the reader asks for it, because pi has no way to remove one.
	return &contract.SessionInboxCancelResponse{}, nil
}

// sessionInboxUpdate changes how a waiting prompt is delivered.
func (d Deps) sessionInboxUpdate(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.SessionInboxUpdateRequest)
	if !ok {
		return nil, humaBadRequest("invalid inbox request")
	}

	delivery := req.Body.Delivery
	if delivery != contract.SessionInboxDeliverySteer && delivery != contract.SessionInboxDeliveryQueue {
		return nil, humaBadRequest("invalid delivery: " + string(delivery))
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	if err := inboxSetDelivery(db, string(req.SessionID), string(req.InboxID), delivery); err != nil {
		return nil, err
	}
	if delivery == contract.SessionInboxDeliverySteer && d.Runs != nil {
		d.wakePrompts(context.WithoutCancel(ctx), db, string(req.SessionID))
	}

	return &contract.SessionInboxUpdateResponse{}, nil
}

// errInboxItemGone reports an item that is no longer waiting, which a racing
// cancel or delivery explains.
var errInboxItemGone = errors.New("inbox item is no longer pending")
