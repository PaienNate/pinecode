package model

import "time"

// PasswordResetTokenModel 密码重置令牌
type PasswordResetTokenModel struct {
	StringPKBaseModel
	UserID    string     `gorm:"not null;index" json:"userId"`
	Email     string     `gorm:"not null;index" json:"email"`
	ExpiredAt time.Time  `gorm:"index" json:"expiredAt"`
	UsedAt    *time.Time `gorm:"index" json:"usedAt"`
}

func (*PasswordResetTokenModel) TableName() string {
	return "auth_password_reset_tokens"
}
