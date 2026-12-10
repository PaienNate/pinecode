package email

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/h"
	"auth/service/audit"
	emailService "auth/service/email"
	userService "auth/service/user"
	"auth/utils"
)

const (
	emailTag  = "email-邮箱验证"
	emailPath = "/api/v1/email"
)

var emailConfig *utils.EmailConfig

// Register 注册邮箱相关路由
func Register(api huma.API, config *utils.AppConfig) {
	emailConfig = &config.Email

	// 发送验证码（需要登录）
	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        emailPath + "/send-code",
		Summary:     "发送邮箱验证码",
		Description: "发送6位数字验证码到指定邮箱",
		OperationID: "email-send-code",
		Tags:        []string{emailTag},
		Middlewares: huma.Middlewares{h.HumaUserMiddleware},
	}, sendCodeHandler)

	// 获取邮箱配置
	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        emailPath + "/config",
		Summary:     "获取邮箱配置",
		Description: "获取邮箱功能的公开配置信息",
		OperationID: "email-config",
		Tags:        []string{emailTag},
	}, emailConfigHandler)

	// 绑定邮箱（需要登录）
	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        emailPath + "/bind",
		Summary:     "绑定邮箱",
		Description: "将邮箱绑定到当前用户账号（需要验证码）",
		OperationID: "email-bind",
		Tags:        []string{emailTag},
		Middlewares: huma.Middlewares{h.HumaUserMiddleware},
	}, bindEmailHandler)
}

// =====================
// 发送验证码
// =====================

type SendCodeInput struct {
	Body SendCodeRequest
}

type SendCodeRequest struct {
	Email string `json:"email" minLength:"5" maxLength:"100" doc:"邮箱地址"`
}

type SendCodeOutput struct {
	Body SendCodeResponse
}

type SendCodeResponse struct {
	Message       string `json:"message" doc:"提示信息"`
	ExpireMinutes int    `json:"expireMinutes" doc:"验证码有效期（分钟）"`
}

func sendCodeHandler(ctx context.Context, input *SendCodeInput) (*SendCodeOutput, error) {
	if !emailConfig.Enabled {
		return nil, huma.NewError(http.StatusServiceUnavailable, "邮箱功能未启用")
	}

	email := userService.NormalizeEmail(input.Body.Email)

	// 验证邮箱格式
	if !isValidEmail(email) {
		return nil, huma.NewError(http.StatusBadRequest, "邮箱格式不正确")
	}

	mgr := emailService.GetVerifyCodeManager()
	if mgr == nil {
		return nil, huma.NewError(http.StatusServiceUnavailable, "验证码服务未初始化")
	}

	// 发送频率/次数限制
	reservedID, wait, err := mgr.ReserveSend(email)
	if err != nil {
		if errors.Is(err, emailService.ErrVerifyCodeDailyLimitExceeded) {
			return nil, huma.NewError(http.StatusTooManyRequests, "今日发送次数已达上限，请明天再试")
		}
		return nil, huma.NewError(http.StatusInternalServerError, "验证码服务异常")
	}
	if wait > 0 {
		waitSeconds := int(wait.Round(time.Second).Seconds())
		if waitSeconds < 1 {
			waitSeconds = 1
		}
		return nil, huma.NewError(http.StatusTooManyRequests,
			"请等待 "+time.Duration(waitSeconds*int(time.Second)).String()+" 后再试")
	}
	defer mgr.CancelSend(email, reservedID)

	// 生成验证码
	code := mgr.NewCode()
	expireMinutes := mgr.GetTTLMinutes()

	// 发送邮件
	smtpClient := emailService.GetSMTPClient()
	if smtpClient == nil {
		return nil, huma.NewError(http.StatusServiceUnavailable, "邮件服务未配置")
	}

	if err := smtpClient.SendVerifyCodeContext(ctx, email, code, expireMinutes); err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, "发送邮件失败，请稍后重试")
	}

	if ok := mgr.CommitSend(email, reservedID, code); !ok {
		return nil, huma.NewError(http.StatusInternalServerError, "验证码发送状态提交失败")
	}

	return &SendCodeOutput{
		Body: SendCodeResponse{
			Message:       "验证码已发送",
			ExpireMinutes: expireMinutes,
		},
	}, nil
}

// =====================
// 邮箱配置
// =====================

type EmailConfigOutput struct {
	Body EmailConfigResponse
}

type EmailConfigResponse struct {
	Enabled                         bool `json:"enabled" doc:"邮箱功能是否启用"`
	EmailVerifyRequired             bool `json:"emailVerifyRequired" doc:"注册时是否强制验证邮箱"`
	VerifyCodeExpireMinutes         int  `json:"verifyCodeExpireMinutes" doc:"邮箱验证码有效期（分钟）"`
	VerifyCodeResendIntervalSeconds int  `json:"verifyCodeResendIntervalSeconds" doc:"邮箱验证码重发间隔（秒）"`
	VerifyCodeDailyMax              int  `json:"verifyCodeDailyMax" doc:"邮箱验证码每日最大发送次数（每个邮箱）"`
}

func emailConfigHandler(ctx context.Context, _ *struct{}) (*EmailConfigOutput, error) {
	expireMinutes := 0
	resendIntervalSeconds := 0
	dailyMax := 0
	if mgr := emailService.GetVerifyCodeManager(); mgr != nil {
		expireMinutes = mgr.GetTTLMinutes()
		resendIntervalSeconds = mgr.GetResendIntervalSeconds()
		dailyMax = mgr.GetDailyMaxSends()
	} else {
		if emailConfig.VerifyCodeTTL > 0 {
			expireMinutes = int((time.Duration(emailConfig.VerifyCodeTTL) * time.Second).Minutes())
		}
		if emailConfig.VerifyCodeResendInterval > 0 {
			resendIntervalSeconds = emailConfig.VerifyCodeResendInterval
		}
		if emailConfig.VerifyCodeDailyMax > 0 {
			dailyMax = emailConfig.VerifyCodeDailyMax
		}
	}

	return &EmailConfigOutput{
		Body: EmailConfigResponse{
			Enabled:                         emailConfig.Enabled,
			EmailVerifyRequired:             emailConfig.Enabled && emailConfig.EmailVerifyRequired,
			VerifyCodeExpireMinutes:         expireMinutes,
			VerifyCodeResendIntervalSeconds: resendIntervalSeconds,
			VerifyCodeDailyMax:              dailyMax,
		},
	}, nil
}

// =====================
// 绑定邮箱
// =====================

type BindEmailInput struct {
	Body BindEmailRequest
}

type BindEmailRequest struct {
	Email string `json:"email" minLength:"5" maxLength:"100" doc:"邮箱地址"`
	Code  string `json:"code" minLength:"6" maxLength:"6" doc:"验证码"`
}

type BindEmailOutput struct {
	Body BindEmailResponse
}

type BindEmailResponse struct {
	Message string               `json:"message" doc:"提示信息"`
	User    *userService.UserDTO `json:"user" doc:"用户信息"`
}

func bindEmailHandler(ctx context.Context, input *BindEmailInput) (*BindEmailOutput, error) {
	if !emailConfig.Enabled {
		return nil, huma.NewError(http.StatusServiceUnavailable, "邮箱功能未启用")
	}

	// 获取当前用户
	currentUser := h.GetUserInfo(ctx)
	if currentUser == nil {
		return nil, huma.NewError(http.StatusUnauthorized, "未登录")
	}

	email := userService.NormalizeEmail(input.Body.Email)
	code := input.Body.Code
	ip, userAgent := h.GetClientIP(ctx), h.GetUserAgent(ctx)

	// 验证邮箱格式
	if !isValidEmail(email) {
		audit.LogFailure(currentUser.ID, currentUser.Username, audit.ActionUserBindEmail, "user", currentUser.ID, ip, userAgent, "邮箱格式不正确", nil)
		return nil, huma.NewError(http.StatusBadRequest, "邮箱格式不正确")
	}

	// 验证验证码
	mgr := emailService.GetVerifyCodeManager()
	if mgr == nil {
		audit.LogFailure(currentUser.ID, currentUser.Username, audit.ActionUserBindEmail, "user", currentUser.ID, ip, userAgent, "验证码服务未初始化", nil)
		return nil, huma.NewError(http.StatusServiceUnavailable, "验证码服务未初始化")
	}

	if !mgr.VerifyCode(email, code) {
		audit.LogFailure(currentUser.ID, currentUser.Username, audit.ActionUserBindEmail, "user", currentUser.ID, ip, userAgent, "验证码错误或已过期", nil)
		return nil, huma.NewError(http.StatusBadRequest, "验证码错误或已过期")
	}

	// 更新用户邮箱
	updatedUser, err := userService.UserBindEmail(currentUser.ID, email)
	if err != nil {
		audit.LogFailure(currentUser.ID, currentUser.Username, audit.ActionUserBindEmail, "user", currentUser.ID, ip, userAgent, err.Error(), nil)
		if errors.Is(err, userService.ErrEmailTaken) {
			return nil, huma.NewError(http.StatusConflict, "该邮箱已被其他用户绑定")
		}
		return nil, huma.NewError(http.StatusInternalServerError, "绑定邮箱失败")
	}

	audit.LogSuccess(currentUser.ID, currentUser.Username, audit.ActionUserBindEmail, "user", currentUser.ID, ip, userAgent, nil)
	return &BindEmailOutput{
		Body: BindEmailResponse{
			Message: "邮箱绑定成功",
			User:    userService.ToUserDTO(updatedUser),
		},
	}, nil
}

// isValidEmail 验证邮箱格式
func isValidEmail(email string) bool {
	pattern := `^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$`
	matched, _ := regexp.MatchString(pattern, email)
	return matched
}
