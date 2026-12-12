package jobs

import (
	"context"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// DefaultMaxOutputBytes bounds the rolling output retained per job in memory.
	DefaultMaxOutputBytes = 4 * 1024 * 1024
	// DefaultReadChunkBytes is the default incremental read window when a caller
	// does not specify a smaller limit.
	DefaultReadChunkBytes = 64 * 1024
	progressFlushInterval = 150 * time.Millisecond
	maxProgressBytes      = 64 * 1024
)

// OutputBuffer stores bounded rolling UTF-8-friendly process output with a
// monotonic byte cursor and change notification for incremental readers.
type OutputBuffer struct {
	mu       sync.Mutex
	maxBytes int
	data     []byte
	base     int64 // monotonic byte offset of data[0]
	total    int64 // total bytes ever written
	closed   bool
	notifyCh chan struct{}

	// Foreground progress streaming hook (cleared once promoted/finished).
	progressFn   func(string)
	lastProgress time.Time
}

// NewOutputBuffer creates a rolling output buffer capped at maxBytes.
func NewOutputBuffer(maxBytes int) *OutputBuffer {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxOutputBytes
	}
	return &OutputBuffer{
		maxBytes: maxBytes,
		notifyCh: make(chan struct{}),
	}
}

// SetProgress attaches or clears (when nil) a throttled progress callback for
// live foreground streaming.
func (b *OutputBuffer) SetProgress(fn func(string)) {
	b.mu.Lock()
	b.progressFn = fn
	b.mu.Unlock()
}

// Write appends p to the rolling buffer, trimming the oldest bytes on a UTF-8
// rune boundary when the cap is exceeded, and wakes waiting readers.
func (b *OutputBuffer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	b.mu.Lock()
	n := len(p)
	b.total += int64(n)

	if n >= b.maxBytes {
		keep := p[n-b.maxBytes:]
		cut := alignRuneStart(keep)
		keep = keep[cut:]
		b.data = append(b.data[:0], keep...)
		b.base = b.total - int64(len(b.data))
	} else {
		b.data = append(b.data, p...)
		if excess := len(b.data) - b.maxBytes; excess > 0 {
			cut := excess + alignRuneStart(b.data[excess:])
			if cut > len(b.data) {
				cut = len(b.data)
			}
			// Compact into a fresh slice only when leading slack is significant
			// or simply shift in place to keep allocation bounded.
			copy(b.data, b.data[cut:])
			b.data = b.data[:len(b.data)-cut]
			b.base += int64(cut)
		}
	}

	b.broadcastLocked()

	var progressFn func(string)
	var progressSnapshot string
	if !b.closed && b.progressFn != nil {
		now := time.Now()
		if b.lastProgress.IsZero() || now.Sub(b.lastProgress) >= progressFlushInterval {
			b.lastProgress = now
			progressFn = b.progressFn
			progressSnapshot = b.tailLocked(maxProgressBytes)
		}
	}
	b.mu.Unlock()

	if progressFn != nil && progressSnapshot != "" {
		progressFn(progressSnapshot)
	}
	return n, nil
}

// Close marks the stream complete (process exited) and wakes all waiters.
func (b *OutputBuffer) Close() {
	b.mu.Lock()
	if !b.closed {
		b.closed = true
		b.progressFn = nil
		b.broadcastLocked()
	}
	b.mu.Unlock()
}

// Size returns the total number of bytes ever written to the buffer.
func (b *OutputBuffer) Size() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.total
}

// Snapshot returns the currently buffered text and whether older output was
// evicted because it exceeded the buffer cap.
func (b *OutputBuffer) Snapshot() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.data), b.base > 0
}

// Tail returns up to maxBytes from the end of the buffer on a UTF-8 boundary.
func (b *OutputBuffer) Tail(maxBytes int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tailLocked(maxBytes)
}

func (b *OutputBuffer) tailLocked(maxBytes int) string {
	if maxBytes <= 0 || len(b.data) <= maxBytes {
		return string(b.data)
	}
	raw := b.data[len(b.data)-maxBytes:]
	cut := alignRuneStart(raw)
	return string(raw[cut:])
}

// ReadFrom reads up to maxBytes starting from monotonic byte cursor offset.
// If offset predates the rolling window, reading resumes at the earliest
// retained byte and truncated is true.
func (b *OutputBuffer) ReadFrom(offset int64, maxBytes int) (chunk string, nextOffset int64, total int64, truncated bool) {
	if maxBytes <= 0 {
		maxBytes = DefaultReadChunkBytes
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	if offset < 0 {
		offset = 0
	}
	if offset < b.base {
		offset = b.base
		truncated = true
	} else if b.base > 0 {
		truncated = true
	}
	if offset >= b.total {
		return "", b.total, b.total, truncated
	}

	start := int(offset - b.base)
	if start < 0 {
		start = 0
	}
	if start >= len(b.data) {
		return "", b.total, b.total, truncated
	}
	end := start + maxBytes
	if end > len(b.data) {
		end = len(b.data)
	} else {
		end = alignRuneEnd(b.data, start, end)
	}
	nextOffset = b.base + int64(end)
	return string(b.data[start:end]), nextOffset, b.total, truncated
}

// WaitChange blocks until total bytes written exceeds since, the buffer is
// closed, or ctx is cancelled. It returns true when new data is available.
func (b *OutputBuffer) WaitChange(ctx context.Context, since int64) bool {
	b.mu.Lock()
	if b.total > since {
		b.mu.Unlock()
		return true
	}
	if b.closed {
		b.mu.Unlock()
		return false
	}
	ch := b.notifyCh
	b.mu.Unlock()

	select {
	case <-ch:
		b.mu.Lock()
		hasNew := b.total > since
		b.mu.Unlock()
		return hasNew
	case <-ctx.Done():
		return false
	}
}

func (b *OutputBuffer) broadcastLocked() {
	close(b.notifyCh)
	b.notifyCh = make(chan struct{})
}

func alignRuneStart(raw []byte) int {
	cut := 0
	for cut < len(raw) && cut < utf8.UTFMax && !utf8.RuneStart(raw[cut]) {
		cut++
	}
	return cut
}

func alignRuneEnd(data []byte, start, end int) int {
	if end <= start || end >= len(data) {
		return end
	}
	// If data[end] is a UTF-8 continuation byte, step back to the rune start so
	// we never split a multi-byte character across chunk reads.
	cur := end
	for cur > start && end-cur < utf8.UTFMax && !utf8.RuneStart(data[cur]) {
		cur--
	}
	if cur == start {
		return end
	}
	return cur
}
