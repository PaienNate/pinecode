package user

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"gorm.io/gorm"

	"auth/model"
)

// AccessTokenTTL is how long a sign-in lasts. The browser cookie is given the same lifetime, so
// closing the browser does not end a session the server still accepts.
const AccessTokenTTL = 15 * 24 * time.Hour

func AccessTokenDeleteByID(tokenID string) error {
	return model.GetDB().Where("id = ?", tokenID).Delete(&model.AccessTokenModel{}).Error
}

func AccessTokenCleanupExpired() error {
	return model.GetDB().Unscoped().Where("expired_at < ?", time.Now()).Delete(&model.AccessTokenModel{}).Error
}

// AccessTokenDeleteAllByUserID 删除用户的所有 token
func AccessTokenDeleteAllByUserID(userID string) error {
	db := model.GetDB()
	return db.Where("user_id = ?", userID).Delete(&model.AccessTokenModel{}).Error
}

// AccessTokenGenerate 生成新的 access token
func AccessTokenGenerate(userID string) (string, error) {
	return AccessTokenGenerateWithTTL(userID, AccessTokenTTL)
}

// AccessTokenGenerateWithTTL 使用指定 TTL 生成 access token
func AccessTokenGenerateWithTTL(userID string, ttl time.Duration) (string, error) {
	db := model.GetDB()

	if ttl <= 0 {
		ttl = AccessTokenTTL
	}

	var user model.UserModel
	if err := db.Where("id = ?", userID).First(&user).Error; err != nil {
		return "", ErrUserNotFound
	}
	if user.Disabled {
		return "", ErrAccountDisabled
	}

	expiredAt := time.Now().Add(ttl)
	token, err := newAccessToken()
	if err != nil {
		return "", err
	}

	accessToken := &model.AccessTokenModel{
		UserID:    userID,
		ExpiredAt: expiredAt,
	}
	accessToken.ID = hashAccessToken(token)

	if err := db.Create(accessToken).Error; err != nil {
		return "", err
	}

	return token, nil
}

// AccessTokenExtend 原地滑动续期当前 access token（不轮换 ID，避免多标签页并发竞态）。
func AccessTokenExtend(tokenID string, ttl time.Duration) error {
	if tokenID == "" {
		return ErrInvalidToken
	}
	if ttl <= 0 {
		ttl = AccessTokenTTL
	}
	now := time.Now()
	return model.GetDB().Model(&model.AccessTokenModel{}).
		Where("id = ?", tokenID).
		Updates(map[string]interface{}{
			"expired_at": now.Add(ttl),
			"updated_at": now,
		}).Error
}

// AccessTokenVerify 验证 access token
func AccessTokenVerify(tokenString string) (*model.UserModel, error) {
	if tokenString == "" {
		return nil, ErrInvalidToken
	}

	db := model.GetReadDB()
	if db == nil {
		return nil, ErrInvalidToken
	}
	var accessToken model.AccessTokenModel
	if err := db.Where("id = ?", hashAccessToken(tokenString)).First(&accessToken).Error; err != nil {
		return nil, ErrInvalidToken
	}
	if accessToken.ExpiredAt.Before(time.Now()) {
		return nil, ErrTokenExpired
	}
	return loadUserByAccessToken(db, &accessToken)
}

func loadUserByAccessToken(db *gorm.DB, accessToken *model.AccessTokenModel) (*model.UserModel, error) {
	var user model.UserModel
	if err := db.Where("id = ?", accessToken.UserID).First(&user).Error; err != nil {
		return nil, ErrUserNotFound
	}
	if user.Disabled {
		return nil, ErrAccountDisabled
	}
	user.AccessToken = accessToken
	return &user, nil
}

// AccessTokenRefresh 刷新 access token
func AccessTokenRefresh(tokenID string) (string, error) {
	return AccessTokenRefreshWithTTL(tokenID, AccessTokenTTL)
}

// AccessTokenRefreshWithTTL 使用指定 TTL 刷新 access token
func AccessTokenRefreshWithTTL(tokenID string, ttl time.Duration) (string, error) {
	db := model.GetDB()

	if ttl <= 0 {
		ttl = AccessTokenTTL
	}

	var accessToken model.AccessTokenModel
	if err := db.Where("id = ?", tokenID).First(&accessToken).Error; err != nil {
		return "", ErrInvalidToken
	}

	var user model.UserModel
	if err := db.Where("id = ?", accessToken.UserID).First(&user).Error; err != nil {
		return "", ErrUserNotFound
	}
	if user.Disabled {
		return "", ErrAccountDisabled
	}

	expiredAt := time.Now().Add(ttl)
	token, err := newAccessToken()
	if err != nil {
		return "", err
	}

	result := db.Model(&accessToken).Updates(map[string]interface{}{
		"id":         hashAccessToken(token),
		"expired_at": expiredAt,
		"updated_at": time.Now(),
	})
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected != 1 {
		return "", ErrInvalidToken
	}

	return token, nil
}

func newAccessToken() (string, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

func hashAccessToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}
