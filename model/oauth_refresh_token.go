package model

import "time"

// OAuthRefreshTokenModel OAuth Refresh Token
type OAuthRefreshTokenModel struct {
	StringPKBaseModel
	Token                string    `gorm:"uniqueIndex;not null" json:"-"`
	ClientID             string    `gorm:"index;not null" json:"clientId"`
	UserID               string    `gorm:"index;not null" json:"userId"`
	Scope                string    `json:"scope"`
	ExpiresAt            time.Time `gorm:"not null;index" json:"expiresAt"`
	Revoked              bool      `gorm:"not null;default:false" json:"revoked"`
	RequiresClientSecret bool      `gorm:"not null" json:"-"`
}

func (*OAuthRefreshTokenModel) TableName() string {
	return "auth_oauth_refresh_tokens"
}
