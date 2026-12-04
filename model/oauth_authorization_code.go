package model

import "time"

// OAuthAuthorizationCodeModel 授权码
type OAuthAuthorizationCodeModel struct {
	StringPKBaseModel
	Code                string    `gorm:"uniqueIndex;not null" json:"-"`      // 授权码（哈希存储）
	ClientID            string    `gorm:"index;not null" json:"clientId"`     // 客户端 ID
	UserID              string    `gorm:"index;not null" json:"userId"`       // 用户 ID
	RedirectURI         string    `gorm:"not null" json:"redirectUri"`        // 回调地址
	Scope               string    `json:"scope"`                              // 授权范围
	State               string    `json:"state"`                              // 客户端状态
	ExpiresAt           time.Time `gorm:"not null" json:"expiresAt"`          // 过期时间（10分钟）
	Used                bool      `gorm:"not null;default:false" json:"used"` // 是否已使用
	CodeChallenge       string    `json:"codeChallenge"`                      // PKCE challenge
	CodeChallengeMethod string    `json:"codeChallengeMethod"`                // PKCE 方法（S256/plain）
}

func (*OAuthAuthorizationCodeModel) TableName() string {
	return "auth_oauth_authorization_codes"
}
