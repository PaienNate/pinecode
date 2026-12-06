package oauth_server

import (
	"strings"
	"time"

	"auth/model"
	"auth/utils"
)

// GetConsent 获取用户对客户端的授权记录
func GetConsent(userID, clientID string) (*model.OAuthConsentModel, error) {
	db := model.GetDB()

	var consent model.OAuthConsentModel
	if err := db.Where("user_id = ? AND client_id = ?", userID, clientID).First(&consent).Error; err != nil {
		return nil, ErrConsentNotFound
	}

	return &consent, nil
}

// SaveConsent 保存用户授权
func SaveConsent(userID, clientID, scope string) error {
	db := model.GetDB()

	// 检查是否已存在（含历史软删除记录，避免 (user_id, client_id) 唯一索引冲突）
	var existing model.OAuthConsentModel
	if err := db.Unscoped().Where("user_id = ? AND client_id = ?", userID, clientID).First(&existing).Error; err == nil {
		nextScope := scope
		if !existing.DeletedAt.Valid {
			nextScope = mergeScopes(existing.Scope, scope)
		}
		return db.Unscoped().Model(&existing).Updates(map[string]interface{}{
			"scope":      nextScope,
			"deleted_at": nil,
			"updated_at": time.Now(),
		}).Error
	}

	// 创建新记录
	consent := &model.OAuthConsentModel{
		UserID:   userID,
		ClientID: clientID,
		Scope:    scope,
	}
	consent.ID = utils.NewID()
	consent.CreatedAt = time.Now()
	consent.UpdatedAt = time.Now()

	return db.Create(consent).Error
}

// DeleteConsent 删除用户授权（物理删除，避免唯一索引冲突）
func DeleteConsent(userID, clientID string) error {
	db := model.GetDB()
	return db.Unscoped().Where("user_id = ? AND client_id = ?", userID, clientID).
		Delete(&model.OAuthConsentModel{}).Error
}

// DeleteAllUserConsents 删除用户的所有授权
func DeleteAllUserConsents(userID string) error {
	db := model.GetDB()
	return db.Unscoped().Where("user_id = ?", userID).Delete(&model.OAuthConsentModel{}).Error
}

// HasConsent 检查用户是否已授权指定 scope
func HasConsent(userID, clientID, requestedScope string) bool {
	consent, err := GetConsent(userID, clientID)
	if err != nil {
		return false
	}

	// 解析已授权的 scope
	consentedScopes := strings.Fields(consent.Scope)
	requestedScopes := strings.Fields(requestedScope)

	// 检查所有请求的 scope 是否都已授权
	consentedSet := make(map[string]bool)
	for _, scope := range consentedScopes {
		consentedSet[scope] = true
	}

	for _, scope := range requestedScopes {
		if !consentedSet[scope] {
			return false
		}
	}

	return true
}

// ListUserConsents 列出用户的所有授权
func ListUserConsents(userID string) ([]*model.OAuthConsentModel, error) {
	db := model.GetDB()

	var consents []*model.OAuthConsentModel
	if err := db.Where("user_id = ?", userID).Find(&consents).Error; err != nil {
		return nil, err
	}

	return consents, nil
}

// mergeScopes 合并 scope（去重）
func mergeScopes(existing, incoming string) string {
	scopeSet := make(map[string]bool)

	for _, scope := range strings.Fields(existing) {
		scopeSet[scope] = true
	}
	for _, scope := range strings.Fields(incoming) {
		scopeSet[scope] = true
	}

	var scopes []string
	for scope := range scopeSet {
		scopes = append(scopes, scope)
	}

	return strings.Join(scopes, " ")
}
