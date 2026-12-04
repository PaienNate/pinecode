package oauth_server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"auth/model"
	"auth/utils"
)

const (
	// AuthorizationCodeTTL 授权码有效期（10 分钟）
	AuthorizationCodeTTL = 10 * time.Minute
)

// GenerateAuthorizationCode 生成授权码
func GenerateAuthorizationCode(
	clientID string,
	userID string,
	redirectURI string,
	scope string,
	state string,
	codeChallenge string,
	codeChallengeMethod string,
) (string, error) {
	db := model.GetDB()

	// 生成授权码
	code := generateCode()
	hashedCode := hashCode(code)

	authCode := &model.OAuthAuthorizationCodeModel{
		Code:                hashedCode,
		ClientID:            clientID,
		UserID:              userID,
		RedirectURI:         redirectURI,
		Scope:               scope,
		State:               state,
		ExpiresAt:           time.Now().Add(AuthorizationCodeTTL),
		Used:                false,
		CodeChallenge:       codeChallenge,
		CodeChallengeMethod: codeChallengeMethod,
	}
	authCode.ID = utils.NewID()
	authCode.CreatedAt = time.Now()
	authCode.UpdatedAt = time.Now()

	if err := db.Create(authCode).Error; err != nil {
		return "", err
	}

	return code, nil
}

// ValidateAuthorizationCode 验证授权码
func ValidateAuthorizationCode(code, clientID, redirectURI, codeVerifier string, clientAuthenticated bool) (*model.OAuthAuthorizationCodeModel, error) {
	db := model.GetDB()

	hashedCode := hashCode(code)

	var authCode model.OAuthAuthorizationCodeModel
	if err := db.Where("code = ?", hashedCode).First(&authCode).Error; err != nil {
		return nil, ErrCodeNotFound
	}

	// 检查是否已使用
	if authCode.Used {
		return nil, ErrCodeUsed
	}

	// 检查是否过期
	if time.Now().After(authCode.ExpiresAt) {
		return nil, ErrCodeExpired
	}

	// 检查 client_id
	if authCode.ClientID != clientID {
		return nil, ErrInvalidCode
	}

	// 检查 redirect_uri
	if authCode.RedirectURI != redirectURI {
		return nil, ErrInvalidRedirectURI
	}

	// 公共客户端必须使用 PKCE
	if !clientAuthenticated && authCode.CodeChallenge == "" {
		return nil, ErrPKCERequired
	}

	// 验证 PKCE
	if authCode.CodeChallenge != "" {
		if !VerifyPKCE(codeVerifier, authCode.CodeChallenge, authCode.CodeChallengeMethod) {
			return nil, ErrPKCEVerifyFailed
		}
	}

	// 标记为已使用
	result := db.Model(&authCode).Where("id = ? AND used = ?", authCode.ID, false).Update("used", true)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, ErrCodeUsed
	}

	return &authCode, nil
}

// ConsumeAuthorizationCode 消费授权码（标记为已使用）
func ConsumeAuthorizationCode(codeID string) error {
	db := model.GetDB()
	return db.Model(&model.OAuthAuthorizationCodeModel{}).
		Where("id = ?", codeID).
		Update("used", true).Error
}

// CleanupExpiredCodes 清理过期的授权码
func CleanupExpiredCodes() error {
	db := model.GetDB()
	return db.Unscoped().Where("expires_at < ? OR used = ?", time.Now(), true).
		Delete(&model.OAuthAuthorizationCodeModel{}).Error
}

// generateCode 生成随机授权码
func generateCode() string {
	bytes := make([]byte, 32)
	rand.Read(bytes)
	return hex.EncodeToString(bytes)
}

// hashCode SHA256 哈希授权码
func hashCode(code string) string {
	hash := sha256.Sum256([]byte(code))
	return hex.EncodeToString(hash[:])
}
