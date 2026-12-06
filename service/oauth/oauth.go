package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"gorm.io/gorm"

	"auth/model"
	userService "auth/service/user"
	"auth/utils"
)

var (
	ErrProviderNotFound   = errors.New("oauth provider not found")
	ErrInvalidState       = errors.New("invalid oauth state")
	ErrInvalidCode        = errors.New("invalid oauth code")
	ErrUserNotFound       = errors.New("user not found")
	ErrRegistrationClosed = errors.New("注册未开放，无法创建第三方登录账号")
	errMissingUserID      = errors.New("oauth provider returned an empty user ID")
)

// Provider OAuth 提供者接口
type Provider interface {
	Name() string
	GetAuthURL(state string) string
	Exchange(ctx context.Context, code string) (*TokenResponse, error)
	GetUserInfo(ctx context.Context, token string) (*UserInfo, error)
}

// TokenResponse OAuth token 响应
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// UserInfo OAuth 用户信息
type UserInfo struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
	Avatar   string `json:"avatar"`
	Name     string `json:"name"`
}

// Config OAuth 配置
type Config struct {
	RegisterOpen bool
	GitHub       *ProviderConfig `json:"github" yaml:"oauth_github"`
	Google       *ProviderConfig `json:"google" yaml:"oauth_google"`
}

// ProviderConfig 提供者配置
type ProviderConfig struct {
	Enabled      bool   `json:"enabled" yaml:"enabled"`
	ClientID     string `json:"clientId" yaml:"client_id"`
	ClientSecret string `json:"clientSecret" yaml:"client_secret"`
	RedirectURL  string `json:"redirectUrl" yaml:"redirect_url"`
}

var (
	providers   = make(map[string]Provider)
	providersMu sync.RWMutex
	config      *Config
	httpClient  = &http.Client{Timeout: 10 * time.Second}
)

// Init 初始化 OAuth (从配置文件)
func Init(cfg *Config) {
	config = cfg
	ReloadProviders()
}

// ReloadProviders 重新加载所有提供者 (从配置文件 + 数据库)
func ReloadProviders() {
	providersMu.Lock()
	defer providersMu.Unlock()

	// 清空现有提供者
	providers = make(map[string]Provider)

	// 从配置文件加载
	if config != nil {
		if config.GitHub != nil && config.GitHub.Enabled {
			providers["github"] = NewGitHubProvider(config.GitHub)
		}
		if config.Google != nil && config.Google.Enabled {
			providers["google"] = NewGoogleProvider(config.Google)
		}
	}

	// 从数据库加载 (覆盖配置文件；数据库中显式禁用时也覆盖配置文件中的启用项)
	db := model.GetDB()
	if db == nil {
		return
	}

	var dbProviders []model.OAuthProviderModel
	if err := db.Find(&dbProviders).Error; err != nil {
		return
	}

	for _, p := range dbProviders {
		if !p.Enabled {
			delete(providers, p.Name)
			continue
		}
		cfg := &ProviderConfig{
			Enabled:      p.Enabled,
			ClientID:     p.ClientID,
			ClientSecret: p.ClientSecret,
			RedirectURL:  p.RedirectURL,
		}
		switch p.Name {
		case "github":
			providers["github"] = NewGitHubProvider(cfg)
		case "google":
			providers["google"] = NewGoogleProvider(cfg)
		}
	}
}

// GetProvider 获取提供者
func GetProvider(name string) (Provider, error) {
	providersMu.RLock()
	defer providersMu.RUnlock()

	p, ok := providers[name]
	if !ok {
		return nil, ErrProviderNotFound
	}
	return p, nil
}

// GetEnabledProviders 获取启用的提供者列表
func GetEnabledProviders() []string {
	providersMu.RLock()
	defer providersMu.RUnlock()

	var list []string
	for name := range providers {
		list = append(list, name)
	}
	return list
}

// ========== OAuth Provider CRUD ==========

// ProviderDTO OAuth 提供者 DTO
type ProviderDTO struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	DisplayName  string `json:"displayName"`
	Enabled      bool   `json:"enabled"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret,omitempty"` // 仅创建/更新时使用
	RedirectURL  string `json:"redirectUrl"`
	HasSecret    bool   `json:"hasSecret"` // 是否已配置 secret
}

// ListProviders 获取所有提供者配置
func ListProviders() ([]ProviderDTO, error) {
	db := model.GetDB()
	var providers []model.OAuthProviderModel
	if err := db.Find(&providers).Error; err != nil {
		return nil, err
	}

	result := make([]ProviderDTO, len(providers))
	for i, p := range providers {
		result[i] = ProviderDTO{
			ID:          p.ID,
			Name:        p.Name,
			DisplayName: p.DisplayName,
			Enabled:     p.Enabled,
			ClientID:    p.ClientID,
			RedirectURL: p.RedirectURL,
			HasSecret:   p.ClientSecret != "",
		}
	}
	return result, nil
}

// GetProviderConfig 获取单个提供者配置
func GetProviderConfig(id string) (*ProviderDTO, error) {
	db := model.GetDB()
	var p model.OAuthProviderModel
	if err := db.First(&p, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &ProviderDTO{
		ID:          p.ID,
		Name:        p.Name,
		DisplayName: p.DisplayName,
		Enabled:     p.Enabled,
		ClientID:    p.ClientID,
		RedirectURL: p.RedirectURL,
		HasSecret:   p.ClientSecret != "",
	}, nil
}

func isSupportedProviderName(name string) bool {
	return name == "github" || name == "google"
}

// CreateProvider 创建提供者配置
func CreateProvider(dto *ProviderDTO) (*ProviderDTO, error) {
	name := strings.ToLower(strings.TrimSpace(dto.Name))
	if !isSupportedProviderName(name) {
		return nil, fmt.Errorf("不支持的 OAuth 提供者: %s", dto.Name)
	}
	if !utils.IsSafeHTTPURL(dto.RedirectURL) {
		return nil, errors.New("redirectUrl 必须是有效的 HTTP 或 HTTPS URL")
	}

	db := model.GetDB()
	// 清理历史软删除的同名记录，避免 name 唯一索引冲突
	_ = db.Unscoped().Where("name = ? AND deleted_at IS NOT NULL", name).Delete(&model.OAuthProviderModel{}).Error

	p := model.OAuthProviderModel{
		Name:         name,
		DisplayName:  dto.DisplayName,
		Enabled:      dto.Enabled,
		ClientID:     dto.ClientID,
		ClientSecret: dto.ClientSecret,
		RedirectURL:  dto.RedirectURL,
	}
	p.ID = utils.NewID()

	if err := db.Create(&p).Error; err != nil {
		return nil, err
	}

	// 重新加载提供者
	ReloadProviders()

	return &ProviderDTO{
		ID:          p.ID,
		Name:        p.Name,
		DisplayName: p.DisplayName,
		Enabled:     p.Enabled,
		ClientID:    p.ClientID,
		RedirectURL: p.RedirectURL,
		HasSecret:   p.ClientSecret != "",
	}, nil
}

// UpdateProvider 更新提供者配置
func UpdateProvider(id string, dto *ProviderDTO) (*ProviderDTO, error) {
	if !utils.IsSafeHTTPURL(dto.RedirectURL) {
		return nil, errors.New("redirectUrl 必须是有效的 HTTP 或 HTTPS URL")
	}

	db := model.GetDB()

	var p model.OAuthProviderModel
	if err := db.First(&p, "id = ?", id).Error; err != nil {
		return nil, err
	}

	updates := map[string]interface{}{
		"display_name": dto.DisplayName,
		"enabled":      dto.Enabled,
		"client_id":    dto.ClientID,
		"redirect_url": dto.RedirectURL,
	}

	// 只有提供了新的 secret 才更新
	if dto.ClientSecret != "" {
		updates["client_secret"] = dto.ClientSecret
	}

	if err := db.Model(&p).Updates(updates).Error; err != nil {
		return nil, err
	}

	// 重新加载提供者
	ReloadProviders()

	return &ProviderDTO{
		ID:          p.ID,
		Name:        p.Name,
		DisplayName: dto.DisplayName,
		Enabled:     dto.Enabled,
		ClientID:    dto.ClientID,
		RedirectURL: dto.RedirectURL,
		HasSecret:   p.ClientSecret != "" || dto.ClientSecret != "",
	}, nil
}

// DeleteProvider 删除提供者配置（物理删除，避免重建同名 provider 时唯一索引冲突）
func DeleteProvider(id string) error {
	db := model.GetDB()
	if err := db.Unscoped().Delete(&model.OAuthProviderModel{}, "id = ?", id).Error; err != nil {
		return err
	}

	// 重新加载提供者
	ReloadProviders()
	return nil
}

func sanitizeOAuthUsername(candidate, provider, uid string) string {
	clean := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			switch {
			case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || unicode.Is(unicode.Han, r) || r == '_' || r == '-':
				b.WriteRune(r)
			default:
				b.WriteByte('_')
			}
		}
		return strings.Trim(b.String(), "-")
	}

	name := clean(candidate)
	if len([]rune(name)) > 40 {
		name = string([]rune(name)[:40])
		name = strings.Trim(name, "-")
	}

	// 校验基本长度：纯数字至少 4 位，纯汉字至少 2 位，其他至少 3 位
	valid := false
	runes := []rune(name)
	if len(runes) >= 2 {
		allHan, allDigit := true, true
		for _, r := range runes {
			if !unicode.Is(unicode.Han, r) {
				allHan = false
			}
			if r < '0' || r > '9' {
				allDigit = false
			}
		}
		valid = (allHan && len(runes) >= 2) || (allDigit && len(runes) >= 4) || (!allHan && !allDigit && len(runes) >= 3)
	}
	if valid {
		return name
	}

	fallback := clean(fmt.Sprintf("%s_%s", provider, uid))
	if len([]rune(fallback)) > 40 {
		fallback = string([]rune(fallback)[:40])
		fallback = strings.Trim(fallback, "-")
	}
	if len([]rune(fallback)) < 3 {
		fallback = "user_" + utils.NewID()[:8]
	}
	return fallback
}

// FindOrCreateUser 查找或创建用户
func FindOrCreateUser(ctx context.Context, provider string, info *UserInfo, token *TokenResponse) (*model.UserModel, string, error) {
	if strings.TrimSpace(info.ID) == "" {
		return nil, "", errMissingUserID
	}
	db := model.GetDB()

	// 查找绑定记录
	var binding model.OAuthBindingModel
	if err := db.Where("provider = ? AND provider_uid = ?", provider, info.ID).First(&binding).Error; err == nil {
		// 已绑定，查找用户
		user, err := userService.UserGet(binding.UserID)
		if err != nil {
			return nil, "", err
		}
		if user.Disabled {
			return nil, "", userService.ErrAccountDisabled
		}

		// 更新基础资料（不再明文落库未使用的第三方 OAuth Token）
		db.Model(&binding).Updates(map[string]interface{}{
			"username":      info.Username,
			"email":         info.Email,
			"avatar":        info.Avatar,
			"access_token":  "",
			"refresh_token": "",
			"updated_at":    time.Now(),
		})

		// 生成 access token
		accessToken, err := userService.AccessTokenGenerate(user.ID)
		if err != nil {
			return nil, "", err
		}
		return user, accessToken, nil
	}

	// 未绑定，创建新用户
	if config != nil && !config.RegisterOpen {
		return nil, "", ErrRegistrationClosed
	}

	baseUsername := sanitizeOAuthUsername(info.Username, provider, info.ID)
	username := baseUsername

	// 检查用户名是否存在，如果存在则添加后缀
	for i := range 10 {
		if existing, _ := userService.UserGetByUsername(username); existing == nil {
			break
		}
		username = fmt.Sprintf("%s_%d", baseUsername, i)
	}

	hashedPassword, err := userService.HashPassword(utils.NewID())
	if err != nil {
		return nil, "", err
	}

	avatar := ""
	if utils.IsSafeHTTPURL(info.Avatar) {
		avatar = info.Avatar
	}
	now := time.Now()
	user := &model.UserModel{
		Nickname: strings.TrimSpace(info.Name),
		Username: username,
		Password: hashedPassword,
		Avatar:   avatar,
		Disabled: false,
		IsAdmin:  false,
	}
	user.ID = utils.NewID()
	user.CreatedAt = now
	user.UpdatedAt = now

	// 事务内原子创建用户与绑定记录，避免孤儿用户或忽略绑定写入错误
	if err := db.Transaction(func(tx *gorm.DB) error {
		var existingBinding model.OAuthBindingModel
		if err := tx.Where("provider = ? AND provider_uid = ?", provider, info.ID).First(&existingBinding).Error; err == nil {
			var existingUser model.UserModel
			if err := tx.Where("id = ?", existingBinding.UserID).First(&existingUser).Error; err != nil {
				return err
			}
			if existingUser.Disabled {
				return userService.ErrAccountDisabled
			}
			user = &existingUser
			return nil
		}

		if err := tx.Create(user).Error; err != nil {
			return err
		}

		newBinding := model.OAuthBindingModel{
			UserID:      user.ID,
			Provider:    provider,
			ProviderUID: info.ID,
			Username:    info.Username,
			Email:       info.Email,
			Avatar:      avatar,
		}
		newBinding.ID = utils.NewID()
		newBinding.CreatedAt = now
		newBinding.UpdatedAt = now
		return tx.Create(&newBinding).Error
	}); err != nil {
		return nil, "", err
	}

	// 生成 access token
	accessToken, err := userService.AccessTokenGenerate(user.ID)
	if err != nil {
		return nil, "", err
	}

	return user, accessToken, nil
}

// ========== GitHub Provider ==========

type GitHubProvider struct {
	config *ProviderConfig
}

func NewGitHubProvider(cfg *ProviderConfig) *GitHubProvider {
	return &GitHubProvider{config: cfg}
}

func (p *GitHubProvider) Name() string {
	return "github"
}

func (p *GitHubProvider) GetAuthURL(state string) string {
	params := url.Values{}
	params.Set("client_id", p.config.ClientID)
	params.Set("redirect_uri", p.config.RedirectURL)
	params.Set("scope", "read:user user:email")
	params.Set("state", state)
	return "https://github.com/login/oauth/authorize?" + params.Encode()
}

func (p *GitHubProvider) Exchange(ctx context.Context, code string) (*TokenResponse, error) {
	data := url.Values{}
	data.Set("client_id", p.config.ClientID)
	data.Set("client_secret", p.config.ClientSecret)
	data.Set("code", code)
	data.Set("redirect_uri", p.config.RedirectURL)

	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://github.com/login/oauth/access_token", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oauth token exchange returned HTTP %d", resp.StatusCode)
	}

	var token TokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&token); err != nil {
		return nil, err
	}
	if token.AccessToken == "" {
		return nil, ErrInvalidCode
	}
	return &token, nil
}

func (p *GitHubProvider) GetUserInfo(ctx context.Context, token string) (*UserInfo, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oauth user info returned HTTP %d", resp.StatusCode)
	}

	var data struct {
		ID        int    `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		Email     string `json:"email"`
		AvatarURL string `json:"avatar_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	if data.ID == 0 {
		return nil, errMissingUserID
	}

	return &UserInfo{
		ID:       strconv.Itoa(data.ID),
		Username: data.Login,
		Email:    data.Email,
		Avatar:   data.AvatarURL,
		Name:     data.Name,
	}, nil
}

// ========== Google Provider ==========

type GoogleProvider struct {
	config *ProviderConfig
}

func NewGoogleProvider(cfg *ProviderConfig) *GoogleProvider {
	return &GoogleProvider{config: cfg}
}

func (p *GoogleProvider) Name() string {
	return "google"
}

func (p *GoogleProvider) GetAuthURL(state string) string {
	params := url.Values{}
	params.Set("client_id", p.config.ClientID)
	params.Set("redirect_uri", p.config.RedirectURL)
	params.Set("response_type", "code")
	params.Set("scope", "openid email profile")
	params.Set("state", state)
	return "https://accounts.google.com/o/oauth2/v2/auth?" + params.Encode()
}

func (p *GoogleProvider) Exchange(ctx context.Context, code string) (*TokenResponse, error) {
	data := url.Values{}
	data.Set("client_id", p.config.ClientID)
	data.Set("client_secret", p.config.ClientSecret)
	data.Set("code", code)
	data.Set("redirect_uri", p.config.RedirectURL)
	data.Set("grant_type", "authorization_code")

	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://oauth2.googleapis.com/token", strings.NewReader(data.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oauth token exchange returned HTTP %d", resp.StatusCode)
	}

	var token TokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&token); err != nil {
		return nil, err
	}
	if token.AccessToken == "" {
		return nil, ErrInvalidCode
	}
	return &token, nil
}

func (p *GoogleProvider) GetUserInfo(ctx context.Context, token string) (*UserInfo, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.googleapis.com/oauth2/v2/userinfo", nil)
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oauth user info returned HTTP %d", resp.StatusCode)
	}

	var data struct {
		ID      string `json:"id"`
		Email   string `json:"email"`
		Name    string `json:"name"`
		Picture string `json:"picture"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	if strings.TrimSpace(data.ID) == "" {
		return nil, errMissingUserID
	}

	username := strings.Split(data.Email, "@")[0]
	return &UserInfo{
		ID:       data.ID,
		Username: username,
		Email:    data.Email,
		Avatar:   data.Picture,
		Name:     data.Name,
	}, nil
}
