package captcha

import (
	"context"
	"errors"
	"sync"
	"time"
)

var (
	ErrCaptchaNotFound  = errors.New("captcha not found or expired")
	ErrCaptchaInvalid   = errors.New("captcha invalid")
	ErrCaptchaRequired  = errors.New("captcha required")
	ErrCaptchaDisabled  = errors.New("captcha is disabled")
	ErrProviderNotFound = errors.New("captcha provider not found")
)

// CaptchaData 验证码数据
type CaptchaData struct {
	ID        string
	Answer    string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// CaptchaResult 生成验证码的结果
type CaptchaResult struct {
	ID          string `json:"id"`
	ContentType string `json:"contentType"`
	Data        string `json:"data"`
}

// Provider 验证码提供者接口
type Provider interface {
	Name() string
	Generate(ctx context.Context) (*CaptchaResult, *CaptchaData, error)
	Verify(ctx context.Context, id, answer string) bool
}

// Store 验证码存储接口
type Store interface {
	Set(ctx context.Context, data *CaptchaData) error
	Get(ctx context.Context, id string) (*CaptchaData, error)
	Delete(ctx context.Context, id string) error
	Cleanup(ctx context.Context) error
}

// Config 验证码配置
type Config struct {
	Enabled         bool   `json:"enabled" yaml:"captcha_enabled"`
	Provider        string `json:"provider" yaml:"captcha_provider"`
	LoginEnabled    bool   `json:"loginEnabled" yaml:"captcha_login_enabled"`
	RegisterEnabled bool   `json:"registerEnabled" yaml:"captcha_register_enabled"`
	ExpireSeconds   int    `json:"expireSeconds" yaml:"captcha_expire_seconds"`
	Length          int    `json:"length" yaml:"captcha_length"`
	Width           int    `json:"width" yaml:"captcha_width"`
	Height          int    `json:"height" yaml:"captcha_height"`
}

// DefaultConfig 默认配置
func DefaultConfig() *Config {
	return &Config{
		Enabled:         true,
		Provider:        "image",
		LoginEnabled:    true,
		RegisterEnabled: true,
		ExpireSeconds:   300,
		Length:          4,
		Width:           240,
		Height:          80,
	}
}

// Manager 验证码管理器
type Manager struct {
	mu        sync.RWMutex
	providers map[string]Provider
	store     Store
	config    *Config
}

var (
	globalManager *Manager
	once          sync.Once
)

// Init 初始化验证码管理器
func Init(cfg *Config) {
	once.Do(func() {
		if cfg == nil {
			cfg = DefaultConfig()
		}
		if cfg.Provider == "" {
			cfg.Provider = "image"
		}
		globalManager = &Manager{
			providers: make(map[string]Provider),
			store:     NewMemoryStore(),
			config:    cfg,
		}
		globalManager.RegisterProvider(NewImageProvider(globalManager.store, cfg))
		go globalManager.startCleanup()
	})
}

// GetManager 获取全局管理器
func GetManager() *Manager {
	if globalManager == nil {
		Init(DefaultConfig())
	}
	return globalManager
}

// RegisterProvider 注册验证码提供者
func (m *Manager) RegisterProvider(p Provider) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.providers[p.Name()] = p
}

// GetProvider 获取当前验证码提供者
func (m *Manager) GetProvider() (Provider, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.providers[m.config.Provider]
	if !ok {
		return nil, ErrProviderNotFound
	}
	return p, nil
}

// Generate 生成验证码
func (m *Manager) Generate(ctx context.Context) (*CaptchaResult, error) {
	if !m.IsEnabled() {
		return nil, ErrCaptchaDisabled
	}
	p, err := m.GetProvider()
	if err != nil {
		return nil, err
	}
	result, data, err := p.Generate(ctx)
	if err != nil {
		return nil, err
	}
	if err := m.store.Set(ctx, data); err != nil {
		return nil, err
	}
	return result, nil
}

// Verify 验证验证码
func (m *Manager) Verify(ctx context.Context, id, answer string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	data, err := m.store.Get(ctx, id)
	if err != nil {
		return ErrCaptchaNotFound
	}
	if time.Now().After(data.ExpiresAt) {
		_ = m.store.Delete(ctx, id)
		return ErrCaptchaNotFound
	}
	p, ok := m.providers[m.config.Provider]
	if !ok {
		return ErrProviderNotFound
	}
	valid := p.Verify(ctx, id, answer)
	_ = m.store.Delete(ctx, id)
	if !valid {
		return ErrCaptchaInvalid
	}
	return nil
}

// IsEnabled 检查验证码是否启用
func (m *Manager) IsEnabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Enabled
}

// IsLoginEnabled 检查登录验证码是否启用
func (m *Manager) IsLoginEnabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Enabled && m.config.LoginEnabled
}

// IsRegisterEnabled 检查注册验证码是否启用
func (m *Manager) IsRegisterEnabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Enabled && m.config.RegisterEnabled
}

// GetConfig 获取当前配置
func (m *Manager) GetConfig() *Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cfg := *m.config
	return &cfg
}

// UpdateConfig 更新配置
func (m *Manager) UpdateConfig(cfg *Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cfg == nil {
		cfg = DefaultConfig()
	}
	if cfg.Provider == "" {
		cfg.Provider = "image"
	}
	m.config = cfg
	m.providers["image"] = NewImageProvider(m.store, cfg)
}

func (m *Manager) startCleanup() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		_ = m.store.Cleanup(context.Background())
	}
}
