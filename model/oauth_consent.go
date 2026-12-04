package model

// OAuthConsentModel 授权记忆
type OAuthConsentModel struct {
	StringPKBaseModel
	UserID   string `gorm:"uniqueIndex:idx_user_client;not null" json:"userId"`   // 用户 ID
	ClientID string `gorm:"uniqueIndex:idx_user_client;not null" json:"clientId"` // 客户端 ID
	Scope    string `json:"scope"`                                                // 已授权的范围
}

func (*OAuthConsentModel) TableName() string {
	return "auth_oauth_consents"
}
