package model

import "time"

// OAuthAccessTokenModel OAuth Access Token
type OAuthAccessTokenModel struct {
	StringPKBaseModel
	Token          string    `gorm:"uniqueIndex;not null" json:"-"`   // Token（SHA256 哈希存储）
	ClientID       string    `gorm:"index;not null" json:"clientId"`  // 客户端 ID
	UserID         string    `gorm:"index;not null" json:"userId"`    // 用户 ID
	Scope          string    `json:"scope"`                           // 授权范围
	ExpiresAt      time.Time `gorm:"not null;index" json:"expiresAt"` // 过期时间
	RefreshTokenID string    `gorm:"index" json:"refreshTokenId"`     // 关联的 Refresh Token ID
}

func (*OAuthAccessTokenModel) TableName() string {
	return "auth_oauth_access_tokens"
}
