package jobs

import (
	"io"
	"runtime"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// utf8FallbackDecoder converts non-UTF-8 byte streams (such as Windows CP936 /
// GB18030 console output) to UTF-8 while preserving valid multi-byte UTF-8
// runes that happen to be split across read/write chunk boundaries.
type utf8FallbackDecoder struct {
	pending []byte
}

// Decode processes p and returns UTF-8 bytes safe to forward downstream.
// Trailing incomplete UTF-8 lead/continuation bytes (at most 3) are buffered
// until the next Decode or Flush call.
func (d *utf8FallbackDecoder) Decode(p []byte) []byte {
	if len(p) == 0 {
		return nil
	}
	var data []byte
	if len(d.pending) > 0 {
		data = make([]byte, 0, len(d.pending)+len(p))
		data = append(data, d.pending...)
		data = append(data, p...)
		d.pending = d.pending[:0]
	} else {
		data = p
	}

	if utf8.Valid(data) {
		return data
	}

	// Check whether the only reason data is not valid UTF-8 is a truncated
	// trailing multi-byte UTF-8 sequence (1..3 bytes at the end).
	if tail := trailingIncompleteUTF8(data); tail > 0 {
		head := data[:len(data)-tail]
		if utf8.Valid(head) {
			d.pending = append(d.pending[:0], data[len(data)-tail:]...)
			return head
		}
	}

	if decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(data); err == nil {
		return decoded
	}
	return data
}

// Flush emits any remaining buffered bytes at EOF, decoding via GB18030 if the
// trailing bytes turned out not to be valid UTF-8.
func (d *utf8FallbackDecoder) Flush() []byte {
	if len(d.pending) == 0 {
		return nil
	}
	data := append([]byte(nil), d.pending...)
	d.pending = d.pending[:0]
	if utf8.Valid(data) {
		return data
	}
	if decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(data); err == nil {
		return decoded
	}
	return data
}

// trailingIncompleteUTF8 returns the number of bytes (1..3) at the end of b
// that form a valid prefix of a multi-byte UTF-8 sequence, or 0 if none.
func trailingIncompleteUTF8(b []byte) int {
	n := len(b)
	maxCheck := 3
	if n < maxCheck {
		maxCheck = n
	}
	for tail := 1; tail <= maxCheck; tail++ {
		lead := b[n-tail]
		var expected int
		switch {
		case lead&0xE0 == 0xC0:
			expected = 2
		case lead&0xF0 == 0xE0:
			expected = 3
		case lead&0xF8 == 0xF0:
			expected = 4
		default:
			continue
		}
		if tail >= expected {
			return 0
		}
		validCont := true
		for i := n - tail + 1; i < n; i++ {
			if b[i]&0xC0 != 0x80 {
				validCont = false
				break
			}
		}
		if validCont {
			return tail
		}
	}
	return 0
}

type windowsUTF8Writer struct {
	mu  sync.Mutex
	w   io.Writer
	dec utf8FallbackDecoder
}

func (u *windowsUTF8Writer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	chunk := u.dec.Decode(p)
	if len(chunk) > 0 {
		if _, err := u.w.Write(chunk); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (u *windowsUTF8Writer) Flush() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if chunk := u.dec.Flush(); len(chunk) > 0 {
		_, _ = u.w.Write(chunk)
	}
}

func wrapWindowsUTF8Writer(w io.Writer) (io.Writer, func()) {
	if w == nil || runtime.GOOS != "windows" {
		return w, nil
	}
	wrapped := &windowsUTF8Writer{w: w}
	return wrapped, wrapped.Flush
}
