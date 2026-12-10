package oauth_server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"

	"auth/model"
	"auth/utils"
)

const (
	maxAccessTokenTTLSeconds  = 86400      // 24 hours
	maxRefreshTokenTTLSeconds = 90 * 86400 // 90 days
)

// ValidateRedirectURIs 校验并去重回调地址（RFC 6749 §3.1.2：必须为合法 http/https 绝对 URL，不允许携带 #fragment，保留原样不做末尾斜杠改写）
func ValidateRedirectURIs(rawURIs []string) ([]string, error) {
	seen := make(map[string]struct{}, len(rawURIs))
	uris := make([]string, 0, len(rawURIs))
	for _, raw := range rawURIs {
		uri := strings.TrimSpace(raw)
		if uri == "" {
			continue
		}
		parsed, err := url.Parse(uri)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Fragment != "" {
			return nil, ErrInvalidRedirectURI
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			return nil, ErrInvalidRedirectURI
		}
		if _, ok := seen[uri]; ok {
			continue
		}
		seen[uri] = struct{}{}
		uris = append(uris, uri)
	}
	if len(uris) == 0 {
		return nil, ErrInvalidRedirectURI
	}
	return uris, nil
}

// CreateClient 创建 OAuth 客户端
func CreateClient(ownerID string, req *ClientCreateRequest) (*ClientCreateResponse, error) {
	db := model.GetDB()

	if strings.TrimSpace(req.Name) == "" {
		return nil, ErrInvalidClientID
	}

	redirectURIs, err := ValidateRedirectURIs(req.RedirectURIs)
	if err != nil {
		return nil, err
	}
	if !ValidateScopes(req.AllowedScopes) {
		return nil, ErrInvalidScope
	}
	if req.HomepageURL != "" && !utils.IsSafeHTTPURL(req.HomepageURL) {
		return nil, ErrInvalidHomepageURL
	}
	if req.LogoURL != "" && !utils.IsSafeHTTPURL(req.LogoURL) {
		return nil, ErrInvalidLogoURL
	}

	// 生成 Client ID 和 Secret
	clientID := generateClientID()
	clientSecret := generateClientSecret()
	hashedSecret := hashSecret(clientSecret)

	// 序列化数组字段
	redirectURIsJSON, _ := json.Marshal(redirectURIs)
	allowedScopesJSON, _ := json.Marshal(req.AllowedScopes)

	// 设置默认 TTL 并限制上限防止溢出
	accessTokenTTL := req.AccessTokenTTL
	if accessTokenTTL <= 0 {
		accessTokenTTL = 3600 // 1 小时
	}
	if accessTokenTTL > maxAccessTokenTTLSeconds {
		return nil, errors.New("accessTokenTtl 超出允许上限")
	}
	refreshTokenTTL := req.RefreshTokenTTL
	if refreshTokenTTL <= 0 {
		refreshTokenTTL = 604800 // 7 天
	}
	if refreshTokenTTL > maxRefreshTokenTTLSeconds {
		return nil, errors.New("refreshTokenTtl 超出允许上限")
	}

	client := &model.OAuthClientModel{
		Name:            req.Name,
		Description:     req.Description,
		HomepageURL:     req.HomepageURL,
		LogoURL:         req.LogoURL,
		ClientID:        clientID,
		ClientSecret:    hashedSecret,
		RedirectURIs:    string(redirectURIsJSON),
		AllowedScopes:   string(allowedScopesJSON),
		OwnerID:         ownerID,
		Enabled:         true,
		Trusted:         req.Trusted,
		AccessTokenTTL:  accessTokenTTL,
		RefreshTokenTTL: refreshTokenTTL,
	}
	client.ID = utils.NewID()
	client.CreatedAt = time.Now()
	client.UpdatedAt = time.Now()

	if err := db.Create(client).Error; err != nil {
		return nil, err
	}

	return &ClientCreateResponse{
		ClientID:     clientID,
		ClientSecret: clientSecret, // 仅在创建时返回明文
	}, nil
}

// GetClientByID 通过内部 ID 获取客户端
func GetClientByID(id string) (*model.OAuthClientModel, error) {
	db := model.GetDB()
	var client model.OAuthClientModel
	if err := db.Where("id = ?", id).First(&client).Error; err != nil {
		return nil, ErrClientNotFound
	}
	return &client, nil
}

// GetClientByClientID 通过 ClientID 获取客户端
func GetClientByClientID(clientID string) (*model.OAuthClientModel, error) {
	db := model.GetDB()
	var client model.OAuthClientModel
	if err := db.Where("client_id = ?", clientID).First(&client).Error; err != nil {
		return nil, ErrClientNotFound
	}
	return &client, nil
}

// VerifyClientSecret 验证客户端密钥
func VerifyClientSecret(client *model.OAuthClientModel, secret string) bool {
	if client == nil || secret == "" {
		return false
	}
	hashed := hashSecret(secret)
	return subtle.ConstantTimeCompare([]byte(hashed), []byte(client.ClientSecret)) == 1
}

// ValidateRedirectURI 验证回调地址
func ValidateRedirectURI(client *model.OAuthClientModel, uri string) bool {
	if client == nil || uri == "" {
		return false
	}

	var uris []string
	if err := json.Unmarshal([]byte(client.RedirectURIs), &uris); err != nil {
		return false
	}

	for _, allowed := range uris {
		if allowed == uri {
			return true
		}
	}
	return false
}

// UpdateClient 更新客户端
func UpdateClient(id string, req *ClientUpdateRequest) (*model.OAuthClientModel, error) {
	db := model.GetDB()

	client, err := GetClientByID(id)
	if err != nil {
		return nil, err
	}

	updates := map[string]interface{}{
		"updated_at": time.Now(),
	}

	if req.Name != nil {
		updates["name"] = *req.Name
	}
	if req.Description != nil {
		updates["description"] = *req.Description
	}
	if req.HomepageURL != nil {
		if *req.HomepageURL != "" && !utils.IsSafeHTTPURL(*req.HomepageURL) {
			return nil, ErrInvalidHomepageURL
		}
		updates["homepage_url"] = *req.HomepageURL
	}
	if req.LogoURL != nil {
		if *req.LogoURL != "" && !utils.IsSafeHTTPURL(*req.LogoURL) {
			return nil, ErrInvalidLogoURL
		}
		updates["logo_url"] = *req.LogoURL
	}
	if req.RedirectURIs != nil {
		uris, err := ValidateRedirectURIs(*req.RedirectURIs)
		if err != nil {
			return nil, err
		}
		redirectURIsJSON, _ := json.Marshal(uris)
		updates["redirect_uris"] = string(redirectURIsJSON)
	}
	if req.AllowedScopes != nil {
		if !ValidateScopes(*req.AllowedScopes) {
			return nil, ErrInvalidScope
		}
		allowedScopesJSON, _ := json.Marshal(*req.AllowedScopes)
		updates["allowed_scopes"] = string(allowedScopesJSON)
	}
	if req.Enabled != nil {
		updates["enabled"] = *req.Enabled
	}
	if req.Trusted != nil {
		updates["trusted"] = *req.Trusted
	}
	if req.AccessTokenTTL != nil {
		if *req.AccessTokenTTL <= 0 || *req.AccessTokenTTL > maxAccessTokenTTLSeconds {
			return nil, errors.New("accessTokenTtl 必须在 1 到 86400 秒之间")
		}
		updates["access_token_ttl"] = *req.AccessTokenTTL
	}
	if req.RefreshTokenTTL != nil {
		if *req.RefreshTokenTTL <= 0 || *req.RefreshTokenTTL > maxRefreshTokenTTLSeconds {
			return nil, errors.New("refreshTokenTtl 必须在 1 到 7776000 秒之间")
		}
		updates["refresh_token_ttl"] = *req.RefreshTokenTTL
	}

	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(client).Updates(updates).Error; err != nil {
			return err
		}
		if req.Enabled != nil && !*req.Enabled {
			if err := tx.Unscoped().Where("client_id = ?", client.ClientID).Delete(&model.OAuthAccessTokenModel{}).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.OAuthRefreshTokenModel{}).Where("client_id = ?", client.ClientID).Update("revoked", true).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	return GetClientByID(id)
}

// DeleteClient 删除客户端
func DeleteClient(id string) error {
	db := model.GetDB()

	client, err := GetClientByID(id)
	if err != nil {
		return err
	}

	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Unscoped().Where("client_id = ?", client.ClientID).Delete(&model.OAuthAuthorizationCodeModel{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("client_id = ?", client.ClientID).Delete(&model.OAuthAccessTokenModel{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("client_id = ?", client.ClientID).Delete(&model.OAuthRefreshTokenModel{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("client_id = ?", client.ClientID).Delete(&model.OAuthConsentModel{}).Error; err != nil {
			return err
		}
		return tx.Delete(client).Error
	})
}

// RegenerateClientSecret 重新生成客户端密钥
func RegenerateClientSecret(id string) (*ClientCreateResponse, error) {
	db := model.GetDB()

	client, err := GetClientByID(id)
	if err != nil {
		return nil, err
	}

	clientSecret := generateClientSecret()
	hashedSecret := hashSecret(clientSecret)

	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(client).Updates(map[string]interface{}{
			"client_secret": hashedSecret,
			"updated_at":    time.Now(),
		}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("client_id = ?", client.ClientID).Delete(&model.OAuthAccessTokenModel{}).Error; err != nil {
			return err
		}
		return tx.Model(&model.OAuthRefreshTokenModel{}).Where("client_id = ?", client.ClientID).Update("revoked", true).Error
	}); err != nil {
		return nil, err
	}

	return &ClientCreateResponse{
		ClientID:     client.ClientID,
		ClientSecret: clientSecret,
	}, nil
}

// ListClients 列出所有客户端
func ListClients(page, pageSize int) ([]*model.OAuthClientModel, int64, error) {
	db := model.GetDB()

	var total int64
	if err := db.Model(&model.OAuthClientModel{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * pageSize
	var clients []*model.OAuthClientModel
	if err := db.Order("created_at DESC").Offset(offset).Limit(pageSize).Find(&clients).Error; err != nil {
		return nil, 0, err
	}

	return clients, total, nil
}

// ListClientsByOwner 列出指定用户创建的客户端
func ListClientsByOwner(ownerID string, page, pageSize int) ([]*model.OAuthClientModel, int64, error) {
	db := model.GetDB()

	var total int64
	if err := db.Model(&model.OAuthClientModel{}).Where("owner_id = ?", ownerID).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * pageSize
	var clients []*model.OAuthClientModel
	if err := db.Where("owner_id = ?", ownerID).Order("created_at DESC").Offset(offset).Limit(pageSize).Find(&clients).Error; err != nil {
		return nil, 0, err
	}

	return clients, total, nil
}

// GetClientByIDAndOwner 通过内部 ID + OwnerID 获取客户端
func GetClientByIDAndOwner(id, ownerID string) (*model.OAuthClientModel, error) {
	db := model.GetDB()
	var client model.OAuthClientModel
	if err := db.Where("id = ? AND owner_id = ?", id, ownerID).First(&client).Error; err != nil {
		return nil, ErrClientNotFound
	}
	return &client, nil
}

// ToClientDTO 转换为 DTO
func ToClientDTO(client *model.OAuthClientModel) *ClientDTO {
	if client == nil {
		return nil
	}

	var redirectURIs []string
	_ = json.Unmarshal([]byte(client.RedirectURIs), &redirectURIs)

	var allowedScopes []string
	_ = json.Unmarshal([]byte(client.AllowedScopes), &allowedScopes)

	return &ClientDTO{
		ID:              client.ID,
		Name:            client.Name,
		Description:     client.Description,
		HomepageURL:     client.HomepageURL,
		LogoURL:         client.LogoURL,
		ClientID:        client.ClientID,
		RedirectURIs:    redirectURIs,
		AllowedScopes:   allowedScopes,
		OwnerID:         client.OwnerID,
		Enabled:         client.Enabled,
		Trusted:         client.Trusted,
		AccessTokenTTL:  client.AccessTokenTTL,
		RefreshTokenTTL: client.RefreshTokenTTL,
		CreatedAt:       client.CreatedAt,
		UpdatedAt:       client.UpdatedAt,
	}
}

// GetClientAllowedScopes 获取客户端允许的 scope
func GetClientAllowedScopes(client *model.OAuthClientModel) []string {
	if client == nil {
		return nil
	}
	var scopes []string
	_ = json.Unmarshal([]byte(client.AllowedScopes), &scopes)
	return scopes
}

// generateClientID 生成客户端 ID
func generateClientID() string {
	return utils.NewID()
}

// generateClientSecret 生成客户端密钥
func generateClientSecret() string {
	bytes := make([]byte, 32)
	rand.Read(bytes)
	return hex.EncodeToString(bytes)
}

// hashSecret SHA256 哈希密钥
func hashSecret(secret string) string {
	hash := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(hash[:])
}

// AuthenticateClient 验证客户端凭证
func AuthenticateClient(clientID, clientSecret string) (*model.OAuthClientModel, error) {
	client, err := GetClientByClientID(clientID)
	if err != nil {
		return nil, err
	}

	if !client.Enabled {
		return nil, ErrClientDisabled
	}

	if !VerifyClientSecret(client, clientSecret) {
		return nil, ErrInvalidSecret
	}

	return client, nil
}

// GetClientRedirectURIs 获取客户端允许的回调地址
func GetClientRedirectURIs(client *model.OAuthClientModel) []string {
	if client == nil {
		return nil
	}
	var uris []string
	_ = json.Unmarshal([]byte(client.RedirectURIs), &uris)
	return uris
}

// NormalizeRedirectURI 标准化回调地址（移除尾部斜杠）
func NormalizeRedirectURI(uri string) string {
	return strings.TrimSuffix(uri, "/")
}
