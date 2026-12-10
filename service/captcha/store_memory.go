package captcha

import (
	"context"
	"sync"
	"time"
)

// MemoryStore 内存存储实现
type MemoryStore struct {
	mu    sync.RWMutex
	items map[string]*CaptchaData
}

// NewMemoryStore 创建内存存储
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		items: make(map[string]*CaptchaData),
	}
}

const maxMemoryCaptchaItems = 10000

// Set 存储验证码
func (s *MemoryStore) Set(ctx context.Context, data *CaptchaData) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.items) >= maxMemoryCaptchaItems {
		now := time.Now()
		for id, item := range s.items {
			if now.After(item.ExpiresAt) {
				delete(s.items, id)
			}
		}
		for len(s.items) >= maxMemoryCaptchaItems {
			var oldestID string
			var oldestAt time.Time
			for id, item := range s.items {
				if oldestID == "" || item.CreatedAt.Before(oldestAt) {
					oldestID = id
					oldestAt = item.CreatedAt
				}
			}
			if oldestID == "" {
				break
			}
			delete(s.items, oldestID)
		}
	}
	s.items[data.ID] = data
	return nil
}

// Get 获取验证码
func (s *MemoryStore) Get(ctx context.Context, id string) (*CaptchaData, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, ok := s.items[id]
	if !ok {
		return nil, ErrCaptchaNotFound
	}
	return data, nil
}

// Delete 删除验证码
func (s *MemoryStore) Delete(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, id)
	return nil
}

// Cleanup 清理过期验证码
func (s *MemoryStore) Cleanup(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for id, data := range s.items {
		if now.After(data.ExpiresAt) {
			delete(s.items, id)
		}
	}
	return nil
}
