package captcha

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	captchaService "auth/service/captcha"
)

const (
	captchaTag  = "captcha-验证码"
	captchaPath = "/api/v1/captcha"
)

// Register 注册验证码相关路由
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        captchaPath + "/generate",
		Summary:     "生成验证码",
		Description: "生成图片验证码",
		OperationID: "captcha-generate",
		Tags:        []string{captchaTag},
	}, captchaGenerateHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        captchaPath + "/config",
		Summary:     "获取验证码配置",
		Description: "获取验证码的公开配置信息",
		OperationID: "captcha-config",
		Tags:        []string{captchaTag},
	}, captchaConfigHandler)
}

type generateOutput struct {
	Body CaptchaGenerateResponse `json:"body"`
}

type CaptchaGenerateResponse struct {
	ID          string `json:"id" doc:"验证码ID"`
	ContentType string `json:"contentType" doc:"内容类型"`
	Data        string `json:"data" doc:"Base64编码的图片数据"`
}

func captchaGenerateHandler(ctx context.Context, _ *struct{}) (*generateOutput, error) {
	mgr := captchaService.GetManager()
	if !mgr.IsEnabled() {
		return nil, huma.NewError(http.StatusServiceUnavailable, "验证码功能未启用")
	}
	result, err := mgr.Generate(ctx)
	if err != nil {
		if errors.Is(err, captchaService.ErrCaptchaDisabled) {
			return nil, huma.NewError(http.StatusServiceUnavailable, "验证码功能未启用")
		}
		return nil, huma.NewError(http.StatusInternalServerError, "生成验证码失败")
	}
	return &generateOutput{
		Body: CaptchaGenerateResponse{
			ID:          result.ID,
			ContentType: result.ContentType,
			Data:        result.Data,
		},
	}, nil
}

type configOutput struct {
	Body CaptchaConfigResponse `json:"body"`
}

type CaptchaConfigResponse struct {
	Enabled         bool `json:"enabled" doc:"验证码是否启用"`
	LoginEnabled    bool `json:"loginEnabled" doc:"登录是否需要验证码"`
	RegisterEnabled bool `json:"registerEnabled" doc:"注册是否需要验证码"`
}

func captchaConfigHandler(ctx context.Context, _ *struct{}) (*configOutput, error) {
	mgr := captchaService.GetManager()
	cfg := mgr.GetConfig()
	return &configOutput{
		Body: CaptchaConfigResponse{
			Enabled:         cfg.Enabled,
			LoginEnabled:    cfg.Enabled && cfg.LoginEnabled,
			RegisterEnabled: cfg.Enabled && cfg.RegisterEnabled,
		},
	}, nil
}
