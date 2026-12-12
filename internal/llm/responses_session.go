package llm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
)

type responsesCacheKeyCtx struct{}
type responsesTurnStateCtx struct{}

// ResponsesTurnState carries per-turn sticky routing and incremental WebSocket
// continuation state for OpenAI Responses API calls. Callers MUST allocate a
// fresh instance at the start of every user turn so sticky headers and
// previous_response_id chains never bleed across separate turns.
type ResponsesTurnState struct {
	mu             sync.Mutex
	turnStateToken string
	lastResponseID string
	lastMsgCount   int
	lastMsgHash    string
	wsFailed       bool
}

// NewResponsesTurnState allocates a clean per-turn state container.
func NewResponsesTurnState() *ResponsesTurnState {
	return &ResponsesTurnState{}
}

// TurnStateHeader returns the sticky `x-codex-turn-state` header value captured
// earlier in this turn, if any.
func (s *ResponsesTurnState) TurnStateHeader() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnStateToken
}

// RecordTurnStateHeader stores a non-empty `x-codex-turn-state` token returned
// by the upstream Responses endpoint for subsequent steps of this turn.
func (s *ResponsesTurnState) RecordTurnStateHeader(token string) {
	if s == nil {
		return
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return
	}
	s.mu.Lock()
	s.turnStateToken = token
	s.mu.Unlock()
}

// IncrementalBase returns the previous response ID and message prefix count if
// messages strictly extend the prefix sent in the previous step of this turn.
func (s *ResponsesTurnState) IncrementalBase(messages []Message) (prevResponseID string, prefixCount int) {
	if s == nil || len(messages) == 0 {
		return "", 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastResponseID == "" || s.lastMsgCount <= 0 || len(messages) <= s.lastMsgCount {
		return "", 0
	}
	if hashMessagesPrefix(messages[:s.lastMsgCount]) != s.lastMsgHash {
		return "", 0
	}
	return s.lastResponseID, s.lastMsgCount
}

// RecordCompletedResponse updates the incremental continuation cursor after a
// response completes cleanly.
func (s *ResponsesTurnState) RecordCompletedResponse(responseID string, sentMessages []Message) {
	if s == nil {
		return
	}
	responseID = strings.TrimSpace(responseID)
	if responseID == "" {
		return
	}
	s.mu.Lock()
	s.lastResponseID = responseID
	s.lastMsgCount = len(sentMessages)
	s.lastMsgHash = hashMessagesPrefix(sentMessages)
	s.mu.Unlock()
}

// MarkWSFailed disables WebSocket attempts for the remainder of this turn.
func (s *ResponsesTurnState) MarkWSFailed() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.wsFailed = true
	s.mu.Unlock()
}

// WSFailed reports whether WebSocket transport already failed during this turn.
func (s *ResponsesTurnState) WSFailed() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wsFailed
}

// WithSessionCacheKey attaches a stable prompt_cache_key derived from sessionID
// onto ctx so Responses API requests maximize server-side prompt cache hits.
func WithSessionCacheKey(ctx context.Context, sessionID string) context.Context {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ctx
	}
	return context.WithValue(ctx, responsesCacheKeyCtx{}, "pinecode:"+sessionID)
}

// SessionCacheKey returns the prompt_cache_key stored on ctx, if any.
func SessionCacheKey(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(responsesCacheKeyCtx{}).(string)
	return v
}

// WithResponsesTurnState attaches a per-turn ResponsesTurnState onto ctx.
func WithResponsesTurnState(ctx context.Context, state *ResponsesTurnState) context.Context {
	if state == nil {
		return ctx
	}
	return context.WithValue(ctx, responsesTurnStateCtx{}, state)
}

// TurnStateFromContext extracts the per-turn ResponsesTurnState from ctx.
func TurnStateFromContext(ctx context.Context) *ResponsesTurnState {
	if ctx == nil {
		return nil
	}
	v, _ := ctx.Value(responsesTurnStateCtx{}).(*ResponsesTurnState)
	return v
}

func hashMessagesPrefix(messages []Message) string {
	h := sha256.New()
	for _, m := range messages {
		_, _ = h.Write([]byte(m.Role))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(m.Content))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(m.ToolCallID))
		_, _ = h.Write([]byte{0})
		for _, tc := range m.ToolCalls {
			_, _ = h.Write([]byte(tc.ID))
			_, _ = h.Write([]byte{0})
			_, _ = h.Write([]byte(tc.Name))
			_, _ = h.Write([]byte{0})
			_, _ = h.Write([]byte(tc.InputJSON))
			_, _ = h.Write([]byte{0})
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}
