package user

import "errors"

var (
	ErrUserNotFound       = errors.New("user not found")
	ErrUsernameTaken      = errors.New("username already exists")
	ErrEmailTaken         = errors.New("email already exists")
	ErrLastAdmin          = errors.New("cannot remove the last enabled administrator")
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrInvalidToken       = errors.New("invalid token")
	ErrTokenExpired       = errors.New("token expired")
	ErrAccountDisabled    = errors.New("account disabled")
	ErrInvalidUsername    = errors.New("invalid username format")
	ErrInvalidAvatarURL   = errors.New("头像必须是有效的 HTTP 或 HTTPS URL")
	ErrTooManyRequests    = errors.New("too many requests")
)
