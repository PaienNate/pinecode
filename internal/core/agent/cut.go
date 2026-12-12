package agent

import "auth/internal/core/piagent"

// Item pairs a message with the session entry it was stored under.
//
// A fold has to point at an entry, not an index: the boundary it leaves behind
// is what every later replay starts from, and indices move while entries do not.
type Item struct {
	EntryID string
	Message piagent.AgentMessage
}

// FindCut returns the index that starts the kept tail.
//
// It walks backwards keeping the newest messages until KeepRecentTokens is
// spent, then returns the earliest boundary that still fits, so a fold takes as
// much as the budget allows.
//
// A cut never lands on a tool result: a result must stay with the call that
// produced it, or the provider rejects the request. The boundary is therefore a
// user message. Only when one user turn alone is larger than the whole budget
// does it fall back to an assistant message inside that turn.
func FindCut(items []Item, keepRecentTokens int) (int, bool) {
	if len(items) == 0 {
		return 0, false
	}
	if keepRecentTokens <= 0 {
		keepRecentTokens = DefaultKeepRecentTokens
	}

	if cut := earliestFitting(items, keepRecentTokens, func(m piagent.AgentMessage) bool {
		return m.Role() == "user"
	}); cut > 0 {
		return cut, true
	}

	if cut := earliestFitting(items, keepRecentTokens, func(m piagent.AgentMessage) bool {
		return m.Role() == "assistant"
	}); cut > 0 {
		return cut, true
	}

	return 0, false
}

// earliestFitting walks the log backwards and returns the first index from the
// front whose tail is within budget and whose message satisfies boundary.
func earliestFitting(items []Item, budget int, boundary func(piagent.AgentMessage) bool) int {
	best := -1
	total := 0
	for index := len(items) - 1; index >= 0; index-- {
		total += EstimateMessage(items[index].Message)
		if total > budget {
			break
		}
		if boundary(items[index].Message) {
			best = index
		}
	}

	return best
}

// IsValidCut reports whether a fold may begin at this message.
//
// It exists for callers that pick their own boundary: a tool result is never one.
func IsValidCut(message piagent.AgentMessage) bool {
	switch message.Role() {
	case "user", "assistant":
		return true
	}

	return false
}

// MessagesOf drops the entry ids, for measuring a window.
func MessagesOf(items []Item) []piagent.AgentMessage {
	messages := make([]piagent.AgentMessage, 0, len(items))
	for _, item := range items {
		messages = append(messages, item.Message)
	}

	return messages
}
