package user

import userService "auth/service/user"

// UserSigninRequest 用户登录请求
type UserSigninRequest struct {
	Username  string `json:"username" minLength:"2" maxLength:"100" doc:"用户名或邮箱"`
	Password  string `json:"password" minLength:"3" maxLength:"100" doc:"密码"`
	CaptchaID string `json:"captchaId,omitempty" doc:"验证码ID"`
	Captcha   string `json:"captcha,omitempty" doc:"验证码"`
}

// UserChangePasswordRequest 修改密码请求
type UserChangePasswordRequest struct {
	Password    string `json:"password" minLength:"3" maxLength:"100" doc:"旧密码"`
	PasswordNew string `json:"passwordNew" minLength:"8" maxLength:"100" doc:"新密码"`
}

// UserInfoUpdateRequest 更新用户信息请求
type UserInfoUpdateRequest struct {
	Nickname string `json:"nickname,omitempty" maxLength:"50" doc:"昵称"`
	Avatar   string `json:"avatar,omitempty" doc:"头像"`
}

// UserResponse 用户响应
type UserResponse struct {
	Item *userService.UserDTO `json:"item"`
}

// AuthResponse 认证响应
type AuthResponse struct {
	Message string `json:"message"`
	Token   string `json:"token"`
}

// UserInfoResponse 用户信息响应
type UserInfoResponse struct {
	User      *userService.UserDTO `json:"user"`
	TokenInfo *TokenInfo           `json:"tokenInfo,omitempty"`
}

// TokenInfo token 信息
type TokenInfo struct {
	ExpiredAt int64 `json:"exp"`
	Now       int64 `json:"now"`
}

// UserListResponse 用户列表响应
type UserListResponse struct {
	Items []*userService.UserDTO `json:"items"`
	Total int64                  `json:"total"`
	Page  int                    `json:"page"`
	Size  int                    `json:"size"`
}
