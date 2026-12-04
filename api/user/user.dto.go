package user

import userService "auth/service/user"

// UserSignupRequest 用户注册请求
type UserSignupRequest struct {
	Username  string `json:"username" minLength:"2" maxLength:"50" doc:"用户名"`
	Password  string `json:"password" minLength:"8" maxLength:"100" doc:"密码"`
	CaptchaID string `json:"captchaId,omitempty" doc:"验证码ID（图形验证码）"`
	Captcha   string `json:"captcha,omitempty" doc:"验证码（图形验证码）"`
	Email     string `json:"email,omitempty" maxLength:"100" doc:"邮箱（如果配置了强制邮箱验证则必填）"`
	EmailCode string `json:"emailCode,omitempty" maxLength:"6" doc:"邮箱验证码（如果配置了强制邮箱验证则必填）"`
}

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

// UserPasswordResetRequest 申请密码重置请求
type UserPasswordResetRequest struct {
	Email string `json:"email" minLength:"5" maxLength:"100" doc:"邮箱"`
}

// UserPasswordResetConfirmRequest 确认密码重置请求
type UserPasswordResetConfirmRequest struct {
	Token    string `json:"token" minLength:"10" maxLength:"120" doc:"重置令牌"`
	Password string `json:"password" minLength:"8" maxLength:"100" doc:"新密码"`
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
	UserId  string `json:"userId,omitempty"`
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
