package web

import (
	"encoding/json"
	"errors"
	"os"
	"sync"

	"auth/internal/host/platform"
)

type SearchConfig struct {
	Enabled  bool     `json:"enabled"`
	Settings Settings `json:"settings"`
}

type SearchStore struct {
	path string
	mu   sync.Mutex
}

func NewSearchStore(path string) *SearchStore { return &SearchStore{path: path} }

func (s *SearchStore) Read() (SearchConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

func (s *SearchStore) read() (SearchConfig, error) {
	var cfg SearchConfig
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal(data, &cfg)
	return cfg, err
}

// Update applies patch to the stored configuration under the file lock, so a
// read-modify-write of the settings file cannot interleave with another.
// patch must not call back into this store: it runs while the store's lock is
// held, and a nested Update would wait for the lock it already holds.
func (s *SearchStore) Update(patch func(*SearchConfig) error) (SearchConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.read()
	if err != nil {
		return cfg, err
	}
	if err = patch(&cfg); err != nil {
		return cfg, err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return cfg, err
	}
	_, err = platform.WritePrivateFileReplacing(s.path, data)
	return cfg, err
}

func (s *Settings) Key(engine string) *string {
	switch engine {
	case EngineBrave:
		return &s.BraveAPIKey
	case EngineDeepSeek:
		return &s.DeepSeekAPIKey
	case EngineExa:
		return &s.ExaAPIKey
	case EngineFirecrawl:
		return &s.FirecrawlAPIKey
	case EngineParallel:
		return &s.ParallelAPIKey
	case EngineTinyFish:
		return &s.TinyFishAPIKey
	case EngineTavily:
		return &s.TavilyAPIKey
	default:
		return nil
	}
}
