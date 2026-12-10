package oauth_server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"gorm.io/gorm"

	"auth/model"
	"auth/utils"
)

// GenerateTokenPair 生成 Access Token 和 Refresh Token
func GenerateTokenPair(client *model.OAuthClientModel, userID, scope string, clientAuthenticated bool) (*TokenResponse, error) {
	db := model.GetDB()

	var user model.UserModel
	if err := db.Where("id = ?", userID).First(&user).Error; err != nil {
		return nil, ErrUserNotFound
	}
	if user.Disabled {
		return nil, ErrUserDisabled
	}

	// 生成 Refresh Token
	refreshToken := generateToken()
	hashedRefreshToken := hashToken(refreshToken)

	refreshTokenModel := &model.OAuthRefreshTokenModel{
		Token:                hashedRefreshToken,
		ClientID:             client.ClientID,
		UserID:               userID,
		Scope:                scope,
		ExpiresAt:            time.Now().Add(time.Duration(client.RefreshTokenTTL) * time.Second),
		Revoked:              false,
		RequiresClientSecret: clientAuthenticated,
	}
	refreshTokenModel.ID = utils.NewID()
	refreshTokenModel.CreatedAt = time.Now()
	refreshTokenModel.UpdatedAt = time.Now()

	if err := db.Create(refreshTokenModel).Error; err != nil {
		return nil, err
	}

	// 生成 Access Token
	accessToken := generateToken()
	hashedAccessToken := hashToken(accessToken)

	accessTokenModel := &model.OAuthAccessTokenModel{
		Token:          hashedAccessToken,
		ClientID:       client.ClientID,
		UserID:         userID,
		Scope:          scope,
		ExpiresAt:      time.Now().Add(time.Duration(client.AccessTokenTTL) * time.Second),
		RefreshTokenID: refreshTokenModel.ID,
	}
	accessTokenModel.ID = utils.NewID()
	accessTokenModel.CreatedAt = time.Now()
	accessTokenModel.UpdatedAt = time.Now()

	if err := db.Create(accessTokenModel).Error; err != nil {
		return nil, err
	}

	return &TokenResponse{
		AccessToken:  accessToken,
		TokenType:    "Bearer",
		ExpiresIn:    client.AccessTokenTTL,
		RefreshToken: refreshToken,
		Scope:        scope,
	}, nil
}

// RefreshAccessToken 使用 Refresh Token 刷新 Access Token
func RefreshAccessToken(clientID, clientSecret, refreshToken string) (*TokenResponse, error) {
	db := model.GetDB()

	client, err := GetClientByClientID(clientID)
	if err != nil {
		return nil, err
	}
	if !client.Enabled {
		return nil, ErrClientDisabled
	}

	// 查找 Refresh Token
	hashedToken := hashToken(refreshToken)
	var refreshTokenModel model.OAuthRefreshTokenModel
	if err := db.Where("token = ?", hashedToken).First(&refreshTokenModel).Error; err != nil {
		return nil, ErrRefreshTokenNotFound
	}

	// 检查是否已撤销
	if refreshTokenModel.Revoked {
		return nil, ErrRefreshTokenRevoked
	}

	// 检查是否过期
	if time.Now().After(refreshTokenModel.ExpiresAt) {
		return nil, ErrRefreshTokenExpired
	}

	// 检查 client_id
	if refreshTokenModel.ClientID != clientID {
		return nil, ErrInvalidToken
	}

	if clientSecret != "" {
		if !VerifyClientSecret(client, clientSecret) {
			return nil, ErrInvalidSecret
		}
	} else if refreshTokenModel.RequiresClientSecret {
		return nil, ErrClientAuthRequired
	}

	var user model.UserModel
	if err := db.Where("id = ?", refreshTokenModel.UserID).First(&user).Error; err != nil {
		return nil, ErrUserNotFound
	}
	if user.Disabled {
		return nil, ErrUserDisabled
	}

	// 生成新的 Access Token（事务内替换旧 Access Token）
	accessToken := generateToken()
	hashedAccessToken := hashToken(accessToken)

	accessTokenModel := &model.OAuthAccessTokenModel{
		Token:          hashedAccessToken,
		ClientID:       client.ClientID,
		UserID:         refreshTokenModel.UserID,
		Scope:          refreshTokenModel.Scope,
		ExpiresAt:      time.Now().Add(time.Duration(client.AccessTokenTTL) * time.Second),
		RefreshTokenID: refreshTokenModel.ID,
	}
	accessTokenModel.ID = utils.NewID()
	accessTokenModel.CreatedAt = time.Now()
	accessTokenModel.UpdatedAt = time.Now()

	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("refresh_token_id = ?", refreshTokenModel.ID).Delete(&model.OAuthAccessTokenModel{}).Error; err != nil {
			return err
		}
		return tx.Create(accessTokenModel).Error
	}); err != nil {
		return nil, err
	}

	return &TokenResponse{
		AccessToken:  accessToken,
		TokenType:    "Bearer",
		ExpiresIn:    client.AccessTokenTTL,
		RefreshToken: refreshToken, // 返回相同的 Refresh Token
		Scope:        refreshTokenModel.Scope,
	}, nil
}

// ValidateAccessToken 验证 Access Token
func ValidateAccessToken(accessToken string) (*model.OAuthAccessTokenModel, error) {
	db := model.GetReadDB()

	hashedToken := hashToken(accessToken)
	var tokenModel model.OAuthAccessTokenModel
	if err := db.Where("token = ?", hashedToken).First(&tokenModel).Error; err != nil {
		return nil, ErrAccessTokenNotFound
	}

	if time.Now().After(tokenModel.ExpiresAt) {
		return nil, ErrAccessTokenExpired
	}

	client, err := GetClientByClientID(tokenModel.ClientID)
	if err != nil || !client.Enabled {
		return nil, ErrClientDisabled
	}

	return &tokenModel, nil
}

// RevokeToken 撤销 Token（支持机密客户端和纯 PKCE 公共客户端）
func RevokeToken(token, clientID, clientSecret string) error {
	client, err := GetClientByClientID(clientID)
	if err != nil {
		return err
	}
	if !client.Enabled {
		return ErrClientDisabled
	}

	clientAuthenticated := false
	if clientSecret != "" {
		if !VerifyClientSecret(client, clientSecret) {
			return ErrInvalidSecret
		}
		clientAuthenticated = true
	}

	hashedToken := hashToken(token)
	db := model.GetDB()

	// 尝试撤销 Refresh Token
	var refreshToken model.OAuthRefreshTokenModel
	if err := db.Where("token = ? AND client_id = ?", hashedToken, clientID).First(&refreshToken).Error; err == nil {
		if !clientAuthenticated && refreshToken.RequiresClientSecret {
			return ErrClientAuthRequired
		}
		return db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&refreshToken).Update("revoked", true).Error; err != nil {
				return err
			}
			return tx.Where("refresh_token_id = ?", refreshToken.ID).Delete(&model.OAuthAccessTokenModel{}).Error
		})
	}

	// 尝试删除 Access Token
	var accessToken model.OAuthAccessTokenModel
	if err := db.Where("token = ? AND client_id = ?", hashedToken, clientID).First(&accessToken).Error; err == nil {
		if !clientAuthenticated {
			var parent model.OAuthRefreshTokenModel
			if accessToken.RefreshTokenID == "" || db.Where("id = ?", accessToken.RefreshTokenID).First(&parent).Error != nil || parent.RequiresClientSecret {
				return ErrClientAuthRequired
			}
		}
		return db.Where("id = ?", accessToken.ID).Delete(&model.OAuthAccessTokenModel{}).Error
	}

	// Token 不存在也返回成功（RFC 7009）
	return nil
}

// RevokeAllUserTokens 撤销用户的所有 Token（用于登出）
func RevokeAllUserTokens(userID, clientID string) error {
	db := model.GetDB()

	// 撤销所有 Refresh Token
	db.Model(&model.OAuthRefreshTokenModel{}).
		Where("user_id = ? AND client_id = ?", userID, clientID).
		Update("revoked", true)

	// 删除所有 Access Token
	db.Where("user_id = ? AND client_id = ?", userID, clientID).
		Delete(&model.OAuthAccessTokenModel{})

	return nil
}

// CleanupExpiredTokens 清理过期的 Token
func CleanupExpiredTokens() error {
	db := model.GetDB()
	now := time.Now()
	return errors.Join(
		db.Unscoped().Where("expires_at < ?", now).Delete(&model.OAuthAccessTokenModel{}).Error,
		db.Unscoped().Where("expires_at < ?", now).Delete(&model.OAuthRefreshTokenModel{}).Error,
	)
}

// GetUserByAccessToken 通过 Access Token 获取用户
func GetUserByAccessToken(accessToken string) (*model.UserModel, string, error) {
	tokenModel, err := ValidateAccessToken(accessToken)
	if err != nil {
		return nil, "", err
	}

	db := model.GetDB()
	var user model.UserModel
	if err := db.Where("id = ?", tokenModel.UserID).First(&user).Error; err != nil {
		return nil, "", ErrUserNotFound
	}
	if user.Disabled {
		return nil, "", ErrUserDisabled
	}

	return &user, tokenModel.Scope, nil
}

// generateToken 生成随机 Token
func generateToken() string {
	bytes := make([]byte, 32)
	rand.Read(bytes)
	return hex.EncodeToString(bytes)
}

// hashToken SHA256 哈希 Token
func hashToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}
