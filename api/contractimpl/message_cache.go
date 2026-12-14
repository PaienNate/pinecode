package contractimpl

import (
	"container/list"
	"encoding/json"
	"sync"

	"auth/api/contract"
)

const (
	defaultMessagePageCacheSize     = 64
	defaultMessagePageCacheMaxBytes = 16 << 20 // 16 MiB total budget across cached pages
)

type messagePageCacheKey struct {
	sessionID string
	leafID    string
	limit     int
	order     string
	msgType   string
}

type messagePageCacheEntry struct {
	key   messagePageCacheKey
	page  contract.SessionMessagesResponse
	bytes int64
}

// MessagePageCache is a bounded thread-safe LRU cache for quiescent first-page
// session.message.list responses. Entries are bounded by both item count and an
// estimated memory budget so large sessions cannot pin tens of megabytes in the
// heap. Keying by (sessionID, leafID, limit, order, msgType) ensures any new
// entry, revert, or branch switch naturally misses the stale cache key; explicit
// session invalidation also frees entries on delete or background compaction.
type MessagePageCache struct {
	mu       sync.Mutex
	capacity int
	maxBytes int64
	curBytes int64
	items    map[messagePageCacheKey]*list.Element
	order    *list.List
}

// NewMessagePageCache returns a bounded LRU cache for projected message pages.
func NewMessagePageCache(capacity int) *MessagePageCache {
	return newMessagePageCacheWithBytes(capacity, defaultMessagePageCacheMaxBytes)
}

func newMessagePageCacheWithBytes(capacity int, maxBytes int64) *MessagePageCache {
	if capacity <= 0 {
		capacity = defaultMessagePageCacheSize
	}
	if maxBytes <= 0 {
		maxBytes = defaultMessagePageCacheMaxBytes
	}
	return &MessagePageCache{
		capacity: capacity,
		maxBytes: maxBytes,
		items:    make(map[messagePageCacheKey]*list.Element, capacity),
		order:    list.New(),
	}
}

type countingWriter struct {
	n int64
}

func (w *countingWriter) Write(p []byte) (int, error) {
	w.n += int64(len(p))
	return len(p), nil
}

func estimateMessagePageBytes(page contract.SessionMessagesResponse) int64 {
	var cw countingWriter
	if err := json.NewEncoder(&cw).Encode(page); err != nil {
		return int64(len(page.Data))*1024 + 256
	}
	return cw.n + 256
}

func (c *MessagePageCache) get(key messagePageCacheKey) (contract.SessionMessagesResponse, bool) {
	if c == nil {
		return contract.SessionMessagesResponse{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.items[key]
	if !ok {
		return contract.SessionMessagesResponse{}, false
	}
	c.order.MoveToFront(elem)
	return elem.Value.(*messagePageCacheEntry).page, true
}

func (c *MessagePageCache) put(key messagePageCacheKey, page contract.SessionMessagesResponse) {
	if c == nil {
		return
	}
	size := estimateMessagePageBytes(page)
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		entry := elem.Value.(*messagePageCacheEntry)
		c.curBytes -= entry.bytes
		if size > c.maxBytes {
			c.order.Remove(elem)
			delete(c.items, key)
			return
		}
		entry.page = page
		entry.bytes = size
		c.curBytes += size
		c.order.MoveToFront(elem)
		c.evictLocked()
		return
	}
	if size > c.maxBytes {
		return
	}
	elem := c.order.PushFront(&messagePageCacheEntry{key: key, page: page, bytes: size})
	c.items[key] = elem
	c.curBytes += size
	c.evictLocked()
}

func (c *MessagePageCache) evictLocked() {
	for c.order.Len() > c.capacity || (c.curBytes > c.maxBytes && c.order.Len() > 0) {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		entry := oldest.Value.(*messagePageCacheEntry)
		c.order.Remove(oldest)
		delete(c.items, entry.key)
		c.curBytes -= entry.bytes
	}
}

// InvalidateSession evicts all cached pages belonging to sessionID.
func (c *MessagePageCache) InvalidateSession(sessionID string) {
	if c == nil || sessionID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, elem := range c.items {
		if key.sessionID == sessionID {
			entry := elem.Value.(*messagePageCacheEntry)
			c.order.Remove(elem)
			delete(c.items, key)
			c.curBytes -= entry.bytes
		}
	}
}
