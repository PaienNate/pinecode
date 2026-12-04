package model

// OAuthClientModel OAuth 应用（客户端）
type OAuthClientModel struct {
	StringPKBaseModel
	Name            string `gorm:"not null" json:"name"`                           // 应用名称
	Description     string `json:"description"`                                    // 应用描述
	HomepageURL     string `json:"homepageUrl"`                                    // 应用主页
	LogoURL         string `json:"logoUrl"`                                        // 应用 Logo
	ClientID        string `gorm:"uniqueIndex;not null" json:"clientId"`           // 客户端 ID
	ClientSecret    string `gorm:"not null" json:"-"`                              // 客户端密钥（SHA256 哈希存储）
	RedirectURIs    string `gorm:"type:text;not null" json:"redirectUris"`         // 回调地址（JSON 数组）
	AllowedScopes   string `gorm:"type:text" json:"allowedScopes"`                 // 允许的 scope（JSON 数组）
	OwnerID         string `gorm:"index;not null" json:"ownerId"`                  // 创建者用户 ID
	Enabled         bool   `gorm:"not null;default:true" json:"enabled"`           // 是否启用
	Trusted         bool   `gorm:"not null;default:false" json:"trusted"`          // 是否可信应用（跳过授权确认）
	AccessTokenTTL  int    `gorm:"not null;default:3600" json:"accessTokenTtl"`    // Access Token 有效期（秒）
	RefreshTokenTTL int    `gorm:"not null;default:604800" json:"refreshTokenTtl"` // Refresh Token 有效期（秒）
}

func (*OAuthClientModel) TableName() string {
	return "auth_oauth_clients"
}
