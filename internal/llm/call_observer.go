package llm

import (
	"context"
	"sync/atomic"
	"time"

	"auth/internal/llm/statistics"
)

// attemptClock times one invocation attempt: when it began, whether it is a
// retry, and when Stream saw its first chunk with content.
type attemptClock struct {
	began time.Time
	retry bool
	// firstContent is the time from began to the first chunk with content,
	// in nanoseconds; zero until one arrives.
	firstContent atomic.Int64
}

// watchContext returns onChunk wrapped to note the first chunk with content. A nil
// callback stays nil, and so does every callback while no statistics recorder is
// active on ctx.
func (c *attemptClock) watchContext(ctx context.Context, onChunk func(StreamChunk)) func(StreamChunk) {
	if onChunk == nil || !statistics.HasRecorder(ctx) {
		return onChunk
	}
	return func(chunk StreamChunk) {
		if c.firstContent.Load() == 0 && chunkHasContent(chunk) {
			c.firstContent.CompareAndSwap(0, max(1, int64(time.Since(c.began))))
		}
		onChunk(chunk)
	}
}

// chunkHasContent reports a chunk that carries something the model wrote, as
// opposed to usage figures or a stop reason alone.
func chunkHasContent(c StreamChunk) bool {
	return c.TextDelta != "" || c.ReasoningDelta != "" || c.ToolCall != nil || c.ToolCallDelta != nil || c.ToolCallNamed != nil
}
