package model

import (
	"time"
)

// AccessTokenModel access_token表
type AccessTokenModel struct {
	StringPKBaseModel
	UserID    string    `json:"userID" gorm:"not null;index"`    // 用户ID，非空
	ExpiredAt time.Time `json:"expiredAt" gorm:"not null;index"` // 过期时间，非空
}

func (*AccessTokenModel) TableName() string {
	return "auth_access_tokens"
}

// ErrInvalidToken 无效的 token
var ErrInvalidToken = &tokenError{"invalid token"}

// ErrTokenExpired token 已过期
var ErrTokenExpired = &tokenError{"token expired"}

type tokenError struct {
	message string
}

func (e *tokenError) Error() string {
	return e.message
}
