package permission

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

// ErrNotFound reports a reply to a request that is no longer waiting: the reader
// answered twice, or the turn that asked has already left.
var ErrNotFound = errors.New("permission request not found")

// Source names the tool call that asked, so the reader can jump to it.
type Source struct {
	Type      string
	MessageID string
	ID        string
}

// Request is one call waiting for an answer.
type Request struct {
	ID        string
	SessionID string
	Action    string
	Resources []string
	Save      []string
	Message   string
	Metadata  map[string]any
	Source    *Source
}

// Decision is the answer a reader gives.
type Decision string

const (
	// Once allows this call only.
	Once Decision = "once"
	// Always allows this call and records the request's save patterns.
	Always Decision = "always"
	// Reject refuses the call.
	Reject Decision = "reject"
)

type pending struct {
	request  Request
	decision chan Decision
}

// Service holds the calls waiting for an answer.
//
// A request lives for the turn that asked: the caller blocks on Ask, and the
// reply arrives from an HTTP handler on another goroutine. Everything is guarded
// by one mutex because a turn can ask more than once at the same time.
type Service struct {
	mu      sync.Mutex
	pending map[string]*pending
}

// New returns a service with nothing waiting.
func New() *Service {
	return &Service{pending: map[string]*pending{}}
}

// Ask decides whether a call may run, waiting for the reader when it must.
//
// An unattended turn never waits: a call that would ask is refused instead, so
// nobody has to cancel a turn to unblock it.
func (s *Service) Ask(ctx context.Context, request Request, policy Policy, unattended bool) Decision {
	switch policy.EvaluateAll(request.Action, request.Resources) {
	case Allow:
		return Once
	case Deny:
		return Reject
	default:
		// An unknown answer falls through to the caller's default.
	}
	if unattended {
		return Reject
	}

	return s.wait(ctx, request)
}

// wait registers the request, tells the client, and blocks until answered.
func (s *Service) wait(ctx context.Context, request Request) Decision {
	if request.ID == "" {
		request.ID = NewRequestID()
	}
	slot := &pending{request: request, decision: make(chan Decision, 1)}

	s.mu.Lock()
	s.pending[request.ID] = slot
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if current, ok := s.pending[request.ID]; ok && current == slot {
			delete(s.pending, request.ID)
		}
		s.mu.Unlock()
	}()

	publishAsked(request)

	select {
	case decision := <-slot.decision:
		return decision
	case <-ctx.Done():
		// The turn is gone, so nobody can answer this any more. Telling the
		// client keeps its permission card from hanging on screen.
		publishReplied(request.SessionID, request.ID, Reject)
		return Reject
	}
}

// Reply answers a waiting request.
func (s *Service) Reply(sessionID, requestID string, decision Decision) error {
	s.mu.Lock()
	slot, ok := s.pending[requestID]
	if !ok {
		s.mu.Unlock()
		return ErrNotFound
	}
	if sessionID != "" && slot.request.SessionID != sessionID {
		s.mu.Unlock()
		return ErrNotFound
	}
	delete(s.pending, requestID)
	s.mu.Unlock()

	slot.decision <- decision
	publishReplied(slot.request.SessionID, requestID, decision)

	return nil
}

// Pending lists the requests waiting for an answer. An empty sessionID lists
// every session's requests.
func (s *Service) Pending(sessionID string) []Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]Request, 0, len(s.pending))
	for _, slot := range s.pending {
		if sessionID != "" && slot.request.SessionID != sessionID {
			continue
		}
		out = append(out, slot.request)
	}

	return out
}

// CancelSession drops every request of a session without answering it and wakes
// any waiters immediately.
func (s *Service) CancelSession(sessionID string) {
	s.mu.Lock()
	var cancelled []*pending
	for id, slot := range s.pending {
		if slot.request.SessionID == sessionID {
			delete(s.pending, id)
			cancelled = append(cancelled, slot)
		}
	}
	s.mu.Unlock()
	for _, slot := range cancelled {
		select {
		case slot.decision <- Reject:
		default:
		}
		publishReplied(slot.request.SessionID, slot.request.ID, Reject)
	}
}

// NewRequestID mints the per_ id the contract's permission schema requires.
func NewRequestID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("per_%d", time.Now().UnixNano())
	}
	return "per_" + hex.EncodeToString(buf)
}

// publishAsked tells the client to show the request.
func publishAsked(request Request) {
	data := map[string]any{
		"id":        request.ID,
		"sessionID": request.SessionID,
		"action":    request.Action,
		"resources": request.Resources,
	}
	if len(request.Save) > 0 {
		data["save"] = request.Save
	}
	if request.Message != "" {
		data["message"] = request.Message
	}
	if request.Metadata != nil {
		data["metadata"] = request.Metadata
	}
	if request.Source != nil {
		data["source"] = map[string]any{
			"type":      request.Source.Type,
			"messageID": request.Source.MessageID,
			"id":        request.Source.ID,
		}
	}

	contract.PublishTypedEvent("permission.asked", data)
}

// publishReplied tells the client the request is settled.
func publishReplied(sessionID, requestID string, decision Decision) {
	contract.PublishTypedEvent("permission.replied", map[string]any{
		"sessionID": sessionID,
		"requestID": requestID,
		"reply":     string(decision),
	})
}
