package gateway

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Factory constructs a Platform instance from a ChannelConfig.
type Factory func(cfg ChannelConfig) (Platform, error)

// Registry holds platform constructors keyed by platform type name.
type Registry struct {
	mu        sync.RWMutex
	factories map[string]Factory
}

// NewRegistry creates an empty platform registry.
func NewRegistry() *Registry {
	return &Registry{
		factories: make(map[string]Factory),
	}
}

// Register binds a platform type (e.g. "feishu") to its constructor.
func (r *Registry) Register(platformType string, factory Factory) {
	key := strings.ToLower(strings.TrimSpace(platformType))
	if key == "" || factory == nil {
		return
	}
	r.mu.Lock()
	r.factories[key] = factory
	r.mu.Unlock()
}

// Create builds a Platform adapter for the given channel configuration.
func (r *Registry) Create(cfg ChannelConfig) (Platform, error) {
	key := strings.ToLower(strings.TrimSpace(cfg.Platform))
	r.mu.RLock()
	factory, ok := r.factories[key]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedPlatform, cfg.Platform)
	}
	return factory(cfg)
}

// Types returns all registered platform identifiers in sorted order.
func (r *Registry) Types() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.factories))
	for k := range r.factories {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Has reports whether platformType is registered.
func (r *Registry) Has(platformType string) bool {
	key := strings.ToLower(strings.TrimSpace(platformType))
	r.mu.RLock()
	_, ok := r.factories[key]
	r.mu.RUnlock()
	return ok
}
