package contractimpl

import (
	"container/list"
	"sync"

	"auth/api/contract"
)

const defaultMessagePageCacheSize = 64

type messagePageCacheKey struct {
	sessionID string
	leafID    string
	limit     int
	order     string
	msgType   string
}

type messagePageCacheEntry struct {
	key  messagePageCacheKey
	page contract.SessionMessagesResponse
}

// MessagePageCache is a bounded thread-safe LRU cache for quiescent first-page
// session.message.list responses. Keying by (sessionID, leafID, limit, order,
// msgType) ensures any new entry, revert, or branch switch naturally misses the
// stale cache key; explicit session invalidation also frees entries on delete
// or background compaction.
type MessagePageCache struct {
	mu       sync.Mutex
	capacity int
	items    map[messagePageCacheKey]*list.Element
	order    *list.List
}

// NewMessagePageCache returns a bounded LRU cache for projected message pages.
func NewMessagePageCache(capacity int) *MessagePageCache {
	if capacity <= 0 {
		capacity = defaultMessagePageCacheSize
	}
	return &MessagePageCache{
		capacity: capacity,
		items:    make(map[messagePageCacheKey]*list.Element, capacity),
		order:    list.New(),
	}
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
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		elem.Value.(*messagePageCacheEntry).page = page
		c.order.MoveToFront(elem)
		return
	}
	elem := c.order.PushFront(&messagePageCacheEntry{key: key, page: page})
	c.items[key] = elem
	for c.order.Len() > c.capacity {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		c.order.Remove(oldest)
		delete(c.items, oldest.Value.(*messagePageCacheEntry).key)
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
			c.order.Remove(elem)
			delete(c.items, key)
		}
	}
}
