// Package form holds the questions a turn asks the reader and waits for.
//
// It mirrors internal/permission: a tool call blocks, an HTTP handler on another
// goroutine answers it, and the session UI learns about both ends through the
// event stream. A form is wider than a permission prompt — it carries fields a
// reader fills in — which is why it is a type of its own rather than another
// decision.
package form

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"auth/api/contract"
)

// ErrNotFound reports a reply to a form this server never issued.
var ErrNotFound = errors.New("form not found")

// ErrSettled reports a reply to a form that was answered, cancelled, or withdrawn
// with its turn. The two are told apart because the UI reacts differently: a form
// that is already settled is a no-op, while an unknown id is a fault.
var ErrSettled = errors.New("form already settled")

// settledLimit caps the ids remembered to make that distinction. It only matters
// while a client might retry an answer, so a small window is enough.
const settledLimit = 256

// Option is one choice a reader picks.
type Option struct {
	Value       string
	Label       string
	Description string
}

// Field is one question or input in a form.
//
// Kind is one of "string", "multiselect", "boolean", "number", "integer", or
// "external". Question docks use "string" and "multiselect"; elicitation docks
// render all six.
type Field struct {
	Key         string
	Title       string
	Description string
	Kind        string
	Options     []Option
	Custom      bool
	Required    *bool
	Format      string
	Default     any
	URL         string
}

// Form is a batch of questions one tool call asks.
type Form struct {
	ID        string
	SessionID string
	Title     string
	Fields    []Field
	Metadata  map[string]any
}

// Result is what the reader did.
type Result struct {
	// Answer maps a field key to the labels chosen for it. A single-choice
	// question holds at most one value.
	Answer map[string][]string
	// RawAnswer holds the typed JSON answer values (string, []string, bool,
	// float64) for callers that consume general elicitation schemas.
	RawAnswer map[string]any
	// Cancelled reports that the reader dismissed the form instead of answering.
	Cancelled bool
	// Message carries the reader's note on a cancellation, when one was sent.
	Message string
}

type pending struct {
	form   Form
	answer chan Result
}

// Service holds the forms waiting for an answer.
type Service struct {
	mu      sync.Mutex
	pending map[string]*pending
	// settled remembers the ids this server issued and no longer waits for, with
	// the session each belonged to. It is bounded by settledLimit.
	settled      map[string]string
	settledOrder []string
}

// New returns a service with nothing waiting.
func New() *Service {
	return &Service{pending: map[string]*pending{}, settled: map[string]string{}}
}

// recordSettledLocked remembers that formID was issued and no longer waits.
// The caller holds the lock.
func (s *Service) recordSettledLocked(formID, sessionID string) {
	if formID == "" {
		return
	}
	if _, exists := s.settled[formID]; !exists {
		s.settledOrder = append(s.settledOrder, formID)
	}
	s.settled[formID] = sessionID
	for len(s.settledOrder) > settledLimit {
		oldest := s.settledOrder[0]
		s.settledOrder = s.settledOrder[1:]
		delete(s.settled, oldest)
	}
}

// Ask registers the form, tells the client, and blocks until answered.
//
// A cancelled turn ends the wait: the reader cannot answer a question whose tool
// call is already gone, so the form is withdrawn from the client's list instead
// of hanging on screen.
func (s *Service) Ask(ctx context.Context, f Form) Result {
	if f.ID == "" {
		f.ID = NewID()
	}
	slot := &pending{form: f, answer: make(chan Result, 1)}

	s.mu.Lock()
	s.pending[f.ID] = slot
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if current, ok := s.pending[f.ID]; ok && current == slot {
			delete(s.pending, f.ID)
		}
		s.recordSettledLocked(f.ID, f.SessionID)
		s.mu.Unlock()
	}()

	publishCreated(f)

	select {
	case result := <-slot.answer:
		return result
	case <-ctx.Done():
		publishCancelled(f.SessionID, f.ID)
		return Result{Cancelled: true}
	}
}

// Reply answers a waiting form.
func (s *Service) Reply(sessionID, formID string, answer map[string][]string) error {
	return s.ReplyTyped(sessionID, formID, answer, nil)
}

// ReplyTyped answers a waiting form with both string-slice answers (for
// question docks) and raw typed JSON values (for general elicitation forms).
func (s *Service) ReplyTyped(sessionID, formID string, answer map[string][]string, raw map[string]any) error {
	slot, err := s.take(sessionID, formID)
	if err != nil {
		return err
	}

	normalized := normalize(slot.form, answer)
	normalizedRaw := normalizeRaw(slot.form, raw)
	slot.answer <- Result{Answer: normalized, RawAnswer: normalizedRaw}
	publishReplied(slot.form, normalized)

	return nil
}

// Cancel withdraws a waiting form without answering it.
//
// A message makes the cancellation model-facing: the model is told the reader
// declined, and continues instead of treating the turn as ended.
func (s *Service) Cancel(sessionID, formID, message string) error {
	slot, err := s.take(sessionID, formID)
	if err != nil {
		return err
	}

	slot.answer <- Result{Cancelled: true, Message: message}
	publishCancelled(slot.form.SessionID, formID)

	return nil
}

// take removes a waiting form and returns it.
func (s *Service) take(sessionID, formID string) (*pending, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	slot, ok := s.pending[formID]
	if !ok {
		if _, wasSettled := s.settled[formID]; wasSettled {
			return nil, ErrSettled
		}
		return nil, ErrNotFound
	}
	if sessionID != "" && slot.form.SessionID != sessionID {
		return nil, ErrNotFound
	}

	delete(s.pending, formID)
	s.recordSettledLocked(formID, slot.form.SessionID)
	return slot, nil
}

// Pending lists the forms waiting for an answer. An empty sessionID lists every
// session's forms.
func (s *Service) Pending(sessionID string) []Form {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]Form, 0, len(s.pending))
	for _, slot := range s.pending {
		if sessionID != "" && slot.form.SessionID != sessionID {
			continue
		}
		out = append(out, slot.form)
	}

	return out
}

// CancelSession drops every form of a session without answering it.
func (s *Service) CancelSession(sessionID string) {
	s.mu.Lock()
	var cancelled []*pending
	for id, slot := range s.pending {
		if slot.form.SessionID == sessionID {
			delete(s.pending, id)
			s.recordSettledLocked(id, sessionID)
			cancelled = append(cancelled, slot)
		}
	}
	s.mu.Unlock()
	for _, slot := range cancelled {
		select {
		case slot.answer <- Result{Cancelled: true}:
		default:
		}
		publishCancelled(sessionID, slot.form.ID)
	}
}

// normalize keeps only the fields the form declared, so a client cannot invent
// a key the tool never asked about.
func normalize(f Form, answer map[string][]string) map[string][]string {
	out := make(map[string][]string, len(f.Fields))
	for _, field := range f.Fields {
		if values, ok := answer[field.Key]; ok {
			out[field.Key] = values
		}
	}

	return out
}

func normalizeRaw(f Form, raw map[string]any) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]any, len(f.Fields))
	for _, field := range f.Fields {
		if val, ok := raw[field.Key]; ok {
			out[field.Key] = val
		}
	}
	return out
}

// NewID mints the frm_ id the contract's form schema requires.
func NewID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("frm_%d", time.Now().UnixNano())
	}

	return "frm_" + hex.EncodeToString(buf)
}

// Info is the wire shape of a form, matching the contract's Form.Info.
func (f Form) Info() map[string]any {
	fields := make([]any, 0, len(f.Fields))
	for _, field := range f.Fields {
		kind := field.Kind
		if kind == "" {
			kind = "string"
		}
		required := true
		if field.Required != nil {
			required = *field.Required
		}
		entry := map[string]any{
			"key":         field.Key,
			"title":       field.Title,
			"description": field.Description,
			"type":        kind,
		}
		switch kind {
		case "external":
			entry["url"] = field.URL
		case "boolean", "number", "integer":
			entry["required"] = required
			if field.Default != nil {
				entry["default"] = field.Default
			}
		default:
			options := make([]any, 0, len(field.Options))
			for _, option := range field.Options {
				val := option.Value
				if val == "" {
					val = option.Label
				}
				opt := map[string]any{"label": option.Label, "value": val}
				if option.Description != "" {
					opt["description"] = option.Description
				}
				options = append(options, opt)
			}
			entry["required"] = required
			entry["custom"] = field.Custom
			if len(options) > 0 || kind == "multiselect" {
				entry["options"] = options
			}
			if field.Format != "" {
				entry["format"] = field.Format
			}
			if field.Default != nil {
				entry["default"] = field.Default
			}
		}
		fields = append(fields, entry)
	}

	info := map[string]any{
		"id":        f.ID,
		"sessionID": f.SessionID,
		"title":     f.Title,
		"fields":    fields,
	}
	if len(f.Metadata) > 0 {
		info["metadata"] = f.Metadata
	}

	return info
}

// publishCreated tells the client to show the form.
func publishCreated(f Form) {
	contract.PublishTypedEvent("form.created", map[string]any{"form": f.Info()})
}

// publishReplied tells the client the form was answered.
func publishReplied(f Form, answer map[string][]string) {
	kinds := make(map[string]string, len(f.Fields))
	for _, field := range f.Fields {
		kinds[field.Key] = field.Kind
	}
	flat := make(map[string]any, len(answer))
	for key, values := range answer {
		if kinds[key] == "multiselect" {
			flat[key] = values
			continue
		}
		if len(values) == 1 {
			flat[key] = values[0]
			continue
		}
		flat[key] = values
	}

	contract.PublishTypedEvent("form.replied", map[string]any{
		"id":        f.ID,
		"sessionID": f.SessionID,
		"answer":    flat,
	})
}

// publishCancelled tells the client the form is gone.
func publishCancelled(sessionID, formID string) {
	contract.PublishTypedEvent("form.cancelled", map[string]any{
		"id":        formID,
		"sessionID": sessionID,
	})
}
