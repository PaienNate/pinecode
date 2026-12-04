package oauth_server

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/h"
	"auth/model"
	"auth/service/audit"
	oauthServer "auth/service/oauth_server"
	"auth/utils"
)

const (
	selfTag  = "oauth-server-自助接入"
	selfPath = "/api/v1/oauth/clients"
)

// RegisterSelf 注册 OAuth 应用自助接入路由（普通用户）
func RegisterSelf(api huma.API, _ *utils.AppConfig) {
	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        selfPath,
		Summary:     "获取我的 OAuth 应用列表",
		Description: "获取当前用户创建的 OAuth 应用列表",
		OperationID: "oauth-clients-self-list",
		Tags:        []string{selfTag},
		Middlewares: huma.Middlewares{h.HumaUserMiddleware},
	}, selfListClientsHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        selfPath,
		Summary:     "申请 OAuth 接入（创建应用）",
		Description: "自助注册 OAuth 应用，返回 ClientID / ClientSecret（仅创建时返回一次）",
		OperationID: "oauth-clients-self-create",
		Tags:        []string{selfTag},
		Middlewares: huma.Middlewares{h.HumaUserMiddleware},
	}, selfCreateClientHandler)
}

// ========== 列表 ==========

type selfListClientsInput struct {
	Page     int `query:"page" default:"1" doc:"页码"`
	PageSize int `query:"pageSize" default:"20" doc:"每页数量"`
}

type selfListClientsOutput struct {
	Body struct {
		Items    []*oauthServer.ClientDTO `json:"items"`
		Total    int64                    `json:"total"`
		Page     int                      `json:"page"`
		PageSize int                      `json:"pageSize"`
	}
}

func selfListClientsHandler(ctx context.Context, input *selfListClientsInput) (*selfListClientsOutput, error) {
	page := input.Page
	if page < 1 {
		page = 1
	}
	pageSize := input.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	u, ok := ctx.Value(ctxUserKey).(*model.UserModel)
	if !ok || u == nil {
		return nil, huma.NewError(http.StatusUnauthorized, "未登录")
	}

	clients, total, err := oauthServer.ListClientsByOwner(u.ID, page, pageSize)
	if err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, err.Error())
	}

	items := make([]*oauthServer.ClientDTO, len(clients))
	for i, client := range clients {
		items[i] = oauthServer.ToClientDTO(client)
	}

	return &selfListClientsOutput{
		Body: struct {
			Items    []*oauthServer.ClientDTO `json:"items"`
			Total    int64                    `json:"total"`
			Page     int                      `json:"page"`
			PageSize int                      `json:"pageSize"`
		}{
			Items:    items,
			Total:    total,
			Page:     page,
			PageSize: pageSize,
		},
	}, nil
}

// ========== 申请/创建 ==========

type selfCreateClientBody struct {
	Name          string   `json:"name" doc:"应用名称" minLength:"1"`
	Description   string   `json:"description,omitempty" doc:"应用描述"`
	HomepageURL   string   `json:"homepageUrl,omitempty" doc:"应用主页"`
	LogoURL       string   `json:"logoUrl,omitempty" doc:"应用 Logo"`
	RedirectURIs  []string `json:"redirectUris" doc:"回调地址列表" minItems:"1"`
	AllowedScopes []string `json:"allowedScopes,omitempty" doc:"允许的 scopes（为空则不限制）"`
}

type selfCreateClientInput struct {
	Body selfCreateClientBody
}

type selfCreateClientOutput struct {
	Body struct {
		Client       *oauthServer.ClientDTO `json:"client"`
		ClientID     string                 `json:"clientId"`
		ClientSecret string                 `json:"clientSecret"`
	}
}

func selfCreateClientHandler(ctx context.Context, input *selfCreateClientInput) (*selfCreateClientOutput, error) {
	u, ok := ctx.Value(ctxUserKey).(*model.UserModel)
	if !ok || u == nil {
		return nil, huma.NewError(http.StatusUnauthorized, "未登录")
	}
	ip, userAgent := h.GetClientIP(ctx), h.GetUserAgent(ctx)
	fail := func(message string) (*selfCreateClientOutput, error) {
		audit.LogFailure(u.ID, u.Username, audit.ActionUserOAuthClientCreate, "oauth_client", "", ip, userAgent, message, nil)
		return nil, huma.NewError(http.StatusBadRequest, message)
	}

	if strings.TrimSpace(input.Body.Name) == "" {
		return fail("name 不能为空")
	}

	if !oauthServer.ValidateScopes(input.Body.AllowedScopes) {
		return fail("allowedScopes 包含无效 scope")
	}

	// 校验并去重 redirect URIs（保留原始路径，避免末尾斜杠不一致导致回调校验失败）
	redirectURIs, err := oauthServer.ValidateRedirectURIs(input.Body.RedirectURIs)
	if err != nil {
		return fail("redirectUris 格式不正确（仅支持不含 #fragment 的 http/https 地址）")
	}
	if len(redirectURIs) > 10 {
		return fail("redirectUris 数量过多（最多 10 个）")
	}

	req := &oauthServer.ClientCreateRequest{
		Name:          strings.TrimSpace(input.Body.Name),
		Description:   strings.TrimSpace(input.Body.Description),
		HomepageURL:   strings.TrimSpace(input.Body.HomepageURL),
		LogoURL:       strings.TrimSpace(input.Body.LogoURL),
		RedirectURIs:  redirectURIs,
		AllowedScopes: input.Body.AllowedScopes,
		Trusted:       false, // 自助接入默认不可信（不跳过授权确认）
	}

	resp, err := oauthServer.CreateClient(u.ID, req)
	if err != nil {
		return fail(err.Error())
	}

	client, _ := oauthServer.GetClientByClientID(resp.ClientID)
	audit.LogSuccess(u.ID, u.Username, audit.ActionUserOAuthClientCreate, "oauth_client", resp.ClientID, ip, userAgent, nil)

	return &selfCreateClientOutput{
		Body: struct {
			Client       *oauthServer.ClientDTO `json:"client"`
			ClientID     string                 `json:"clientId"`
			ClientSecret string                 `json:"clientSecret"`
		}{
			Client:       oauthServer.ToClientDTO(client),
			ClientID:     resp.ClientID,
			ClientSecret: resp.ClientSecret,
		},
	}, nil
}
