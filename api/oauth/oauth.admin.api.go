package oauth

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/h"
	"auth/service/audit"
	oauthService "auth/service/oauth"
	"auth/utils"
)

const (
	adminOAuthTag  = "admin-OAuth配置"
	adminOAuthPath = "/api/v1/admin/oauth"
)

// RegisterAdmin 注册 OAuth 管理路由
func RegisterAdmin(api huma.API, cfg *utils.AppConfig) {
	adminMiddleware := h.AdminOrUserTokenMiddleware(cfg.AdminTokens)

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        adminOAuthPath + "/providers",
		Summary:     "获取 OAuth 提供者列表",
		Description: "获取所有 OAuth 提供者配置",
		OperationID: "admin-oauth-providers-list",
		Tags:        []string{adminOAuthTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminListProvidersHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        adminOAuthPath + "/providers/{id}",
		Summary:     "获取 OAuth 提供者详情",
		Description: "获取单个 OAuth 提供者配置",
		OperationID: "admin-oauth-providers-get",
		Tags:        []string{adminOAuthTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminGetProviderHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminOAuthPath + "/providers",
		Summary:     "创建 OAuth 提供者",
		Description: "创建新的 OAuth 提供者配置",
		OperationID: "admin-oauth-providers-create",
		Tags:        []string{adminOAuthTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminCreateProviderHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminOAuthPath + "/providers/{id}/update",
		Summary:     "更新 OAuth 提供者",
		Description: "更新 OAuth 提供者配置",
		OperationID: "admin-oauth-providers-update",
		Tags:        []string{adminOAuthTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminUpdateProviderHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminOAuthPath + "/providers/{id}/delete",
		Summary:     "删除 OAuth 提供者",
		Description: "删除 OAuth 提供者配置",
		OperationID: "admin-oauth-providers-delete",
		Tags:        []string{adminOAuthTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminDeleteProviderHandler)
}

// ========== Handlers ==========

type listProvidersInput struct{}

type listProvidersOutput struct {
	Body struct {
		Items []oauthService.ProviderDTO `json:"items"`
	}
}

func adminListProvidersHandler(ctx context.Context, input *listProvidersInput) (*listProvidersOutput, error) {
	providers, err := oauthService.ListProviders()
	if err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, err.Error())
	}
	audit.LogSuccess("", "admin", audit.ActionAdminOAuthList, "oauth", "", h.GetClientIP(ctx), h.GetUserAgent(ctx), nil)
	return &listProvidersOutput{
		Body: struct {
			Items []oauthService.ProviderDTO `json:"items"`
		}{Items: providers},
	}, nil
}

type getProviderInput struct {
	ID string `path:"id"`
}

type getProviderOutput struct {
	Body oauthService.ProviderDTO
}

func adminGetProviderHandler(ctx context.Context, input *getProviderInput) (*getProviderOutput, error) {
	provider, err := oauthService.GetProviderConfig(input.ID)
	if err != nil {
		return nil, huma.NewError(http.StatusNotFound, "提供者不存在")
	}
	return &getProviderOutput{Body: *provider}, nil
}

type createProviderInput struct {
	Body struct {
		Name         string `json:"name" doc:"提供者名称 (github, google)" minLength:"1"`
		DisplayName  string `json:"displayName" doc:"显示名称"`
		Enabled      bool   `json:"enabled" doc:"是否启用"`
		ClientID     string `json:"clientId" doc:"OAuth Client ID" minLength:"1"`
		ClientSecret string `json:"clientSecret" doc:"OAuth Client Secret" minLength:"1"`
		RedirectURL  string `json:"redirectUrl" doc:"回调地址" minLength:"1"`
	}
}

type createProviderOutput struct {
	Body oauthService.ProviderDTO
}

func adminCreateProviderHandler(ctx context.Context, input *createProviderInput) (*createProviderOutput, error) {
	dto := &oauthService.ProviderDTO{
		Name:         input.Body.Name,
		DisplayName:  input.Body.DisplayName,
		Enabled:      input.Body.Enabled,
		ClientID:     input.Body.ClientID,
		ClientSecret: input.Body.ClientSecret,
		RedirectURL:  input.Body.RedirectURL,
	}

	provider, err := oauthService.CreateProvider(dto)
	if err != nil {
		audit.LogFailure("", "admin", audit.ActionAdminOAuthCreate, "oauth", "", h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), map[string]string{"name": input.Body.Name})
		return nil, huma.NewError(http.StatusBadRequest, err.Error())
	}
	audit.LogSuccess("", "admin", audit.ActionAdminOAuthCreate, "oauth", provider.ID, h.GetClientIP(ctx), h.GetUserAgent(ctx), map[string]string{"name": provider.Name})
	return &createProviderOutput{Body: *provider}, nil
}

type updateProviderInput struct {
	ID   string `path:"id"`
	Body struct {
		DisplayName  string `json:"displayName" doc:"显示名称"`
		Enabled      bool   `json:"enabled" doc:"是否启用"`
		ClientID     string `json:"clientId" doc:"OAuth Client ID"`
		ClientSecret string `json:"clientSecret" doc:"OAuth Client Secret (留空则不更新)"`
		RedirectURL  string `json:"redirectUrl" doc:"回调地址"`
	}
}

type updateProviderOutput struct {
	Body oauthService.ProviderDTO
}

func adminUpdateProviderHandler(ctx context.Context, input *updateProviderInput) (*updateProviderOutput, error) {
	dto := &oauthService.ProviderDTO{
		DisplayName:  input.Body.DisplayName,
		Enabled:      input.Body.Enabled,
		ClientID:     input.Body.ClientID,
		ClientSecret: input.Body.ClientSecret,
		RedirectURL:  input.Body.RedirectURL,
	}

	provider, err := oauthService.UpdateProvider(input.ID, dto)
	if err != nil {
		audit.LogFailure("", "admin", audit.ActionAdminOAuthUpdate, "oauth", input.ID, h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), nil)
		return nil, huma.NewError(http.StatusBadRequest, err.Error())
	}
	audit.LogSuccess("", "admin", audit.ActionAdminOAuthUpdate, "oauth", input.ID, h.GetClientIP(ctx), h.GetUserAgent(ctx), map[string]string{"name": provider.Name})
	return &updateProviderOutput{Body: *provider}, nil
}

type deleteProviderInput struct {
	ID string `path:"id"`
}

type deleteProviderOutput struct {
	Body struct {
		Message string `json:"message"`
	}
}

func adminDeleteProviderHandler(ctx context.Context, input *deleteProviderInput) (*deleteProviderOutput, error) {
	if err := oauthService.DeleteProvider(input.ID); err != nil {
		audit.LogFailure("", "admin", audit.ActionAdminOAuthDelete, "oauth", input.ID, h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), nil)
		return nil, huma.NewError(http.StatusBadRequest, err.Error())
	}
	audit.LogSuccess("", "admin", audit.ActionAdminOAuthDelete, "oauth", input.ID, h.GetClientIP(ctx), h.GetUserAgent(ctx), nil)
	return &deleteProviderOutput{
		Body: struct {
			Message string `json:"message"`
		}{Message: "删除成功"},
	}, nil
}
