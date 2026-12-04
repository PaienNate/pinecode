package oauth_server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/h"
	"auth/model"
	"auth/service/audit"
	oauthServer "auth/service/oauth_server"
	"auth/utils"
)

const (
	adminTag  = "admin-OAuth应用管理"
	adminPath = "/api/v1/admin/oauth/clients"
)

// RegisterAdmin 注册 OAuth 应用管理路由（管理员）
func RegisterAdmin(api huma.API, cfg *utils.AppConfig) {
	adminMiddleware := h.AdminTokenMiddleware(cfg.AdminTokens)

	// 列出所有 OAuth 应用
	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        adminPath,
		Summary:     "获取 OAuth 应用列表",
		Description: "获取所有 OAuth 应用列表",
		OperationID: "admin-oauth-clients-list",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, listClientsHandler)

	// 创建 OAuth 应用
	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminPath,
		Summary:     "创建 OAuth 应用",
		Description: "创建新的 OAuth 应用",
		OperationID: "admin-oauth-clients-create",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, createClientHandler)

	// 获取 OAuth 应用详情
	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        adminPath + "/{id}",
		Summary:     "获取 OAuth 应用详情",
		Description: "获取指定 OAuth 应用的详细信息",
		OperationID: "admin-oauth-clients-get",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, getClientHandler)

	// 更新 OAuth 应用
	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminPath + "/{id}/update",
		Summary:     "更新 OAuth 应用",
		Description: "更新指定 OAuth 应用的信息",
		OperationID: "admin-oauth-clients-update",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, updateClientHandler)

	// 删除 OAuth 应用
	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminPath + "/{id}/delete",
		Summary:     "删除 OAuth 应用",
		Description: "删除指定 OAuth 应用",
		OperationID: "admin-oauth-clients-delete",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, deleteClientHandler)

	// 重新生成密钥
	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminPath + "/{id}/regenerate-secret",
		Summary:     "重新生成客户端密钥",
		Description: "重新生成 OAuth 应用的客户端密钥",
		OperationID: "admin-oauth-clients-regenerate-secret",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, regenerateSecretHandler)
}

// ========== 列表 ==========

type listClientsInput struct {
	Page     int `query:"page" default:"1" doc:"页码"`
	PageSize int `query:"pageSize" default:"20" doc:"每页数量"`
}

type listClientsOutput struct {
	Body struct {
		Items    []*oauthServer.ClientDTO `json:"items"`
		Total    int64                    `json:"total"`
		Page     int                      `json:"page"`
		PageSize int                      `json:"pageSize"`
	}
}

func listClientsHandler(ctx context.Context, input *listClientsInput) (*listClientsOutput, error) {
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

	clients, total, err := oauthServer.ListClients(page, pageSize)
	if err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, err.Error())
	}

	items := make([]*oauthServer.ClientDTO, len(clients))
	for i, client := range clients {
		items[i] = oauthServer.ToClientDTO(client)
	}

	return &listClientsOutput{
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

// ========== 创建 ==========

type createClientInput struct {
	Body oauthServer.ClientCreateRequest
}

type createClientOutput struct {
	Body struct {
		Client       *oauthServer.ClientDTO `json:"client"`
		ClientID     string                 `json:"clientId"`
		ClientSecret string                 `json:"clientSecret"`
	}
}

func createClientHandler(ctx context.Context, input *createClientInput) (*createClientOutput, error) {
	// 使用系统管理员作为 owner
	ownerID := "system"

	resp, err := oauthServer.CreateClient(ownerID, &input.Body)
	if err != nil {
		return nil, huma.NewError(http.StatusBadRequest, err.Error())
	}

	// 获取创建的客户端
	client, _ := oauthServer.GetClientByClientID(resp.ClientID)
	resourceID := resp.ClientID
	if client != nil {
		resourceID = client.ID
	}

	audit.LogSuccess("", "admin", audit.ActionAdminOAuthClientCreate, "oauth_client", resourceID, h.GetClientIP(ctx), h.GetUserAgent(ctx), map[string]string{
		"name":     input.Body.Name,
		"clientId": resp.ClientID,
	})

	return &createClientOutput{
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

// ========== 获取详情 ==========

type getClientInput struct {
	ID string `path:"id" doc:"OAuth 应用内部 ID"`
}

type getClientOutput struct {
	Body *oauthServer.ClientDTO
}

func getClientHandler(ctx context.Context, input *getClientInput) (*getClientOutput, error) {
	client, err := oauthServer.GetClientByID(input.ID)
	if err != nil {
		return nil, huma.NewError(http.StatusNotFound, "OAuth client not found")
	}

	return &getClientOutput{
		Body: oauthServer.ToClientDTO(client),
	}, nil
}

// ========== 更新 ==========

type updateClientInput struct {
	ID   string `path:"id" doc:"OAuth 应用内部 ID"`
	Body oauthServer.ClientUpdateRequest
}

type updateClientOutput struct {
	Body *oauthServer.ClientDTO
}

func updateClientHandler(ctx context.Context, input *updateClientInput) (*updateClientOutput, error) {
	client, err := oauthServer.UpdateClient(input.ID, &input.Body)
	if err != nil {
		return nil, huma.NewError(http.StatusBadRequest, err.Error())
	}

	audit.LogSuccess("", "admin", audit.ActionAdminOAuthClientUpdate, "oauth_client", client.ID, h.GetClientIP(ctx), h.GetUserAgent(ctx), nil)

	return &updateClientOutput{
		Body: oauthServer.ToClientDTO(client),
	}, nil
}

// ========== 删除 ==========

type deleteClientInput struct {
	ID string `path:"id" doc:"OAuth 应用内部 ID"`
}

type deleteClientOutput struct {
	Body struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
}

func deleteClientHandler(ctx context.Context, input *deleteClientInput) (*deleteClientOutput, error) {
	// 先获取客户端信息用于日志
	client, err := oauthServer.GetClientByID(input.ID)
	if err != nil {
		return nil, huma.NewError(http.StatusNotFound, "OAuth client not found")
	}

	if err := oauthServer.DeleteClient(input.ID); err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, err.Error())
	}

	audit.LogSuccess("", "admin", audit.ActionAdminOAuthClientDelete, "oauth_client", input.ID, h.GetClientIP(ctx), h.GetUserAgent(ctx), map[string]string{
		"name":     client.Name,
		"clientId": client.ClientID,
	})

	return &deleteClientOutput{
		Body: struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}{
			Success: true,
			Message: "OAuth 应用已删除",
		},
	}, nil
}

// ========== 重新生成密钥 ==========

type regenerateSecretInput struct {
	ID string `path:"id" doc:"OAuth 应用内部 ID"`
}

type regenerateSecretOutput struct {
	Body struct {
		ClientID     string `json:"clientId"`
		ClientSecret string `json:"clientSecret"`
	}
}

func regenerateSecretHandler(ctx context.Context, input *regenerateSecretInput) (*regenerateSecretOutput, error) {
	resp, err := oauthServer.RegenerateClientSecret(input.ID)
	if err != nil {
		return nil, huma.NewError(http.StatusBadRequest, err.Error())
	}

	// 获取客户端用于审计日志
	client, _ := oauthServer.GetClientByID(input.ID)
	if client != nil {
		audit.LogSuccess("", "admin", audit.ActionAdminOAuthClientRegenerateSecret, "oauth_client", input.ID, h.GetClientIP(ctx), h.GetUserAgent(ctx), map[string]string{
			"name": client.Name,
		})
	}

	return &regenerateSecretOutput{
		Body: struct {
			ClientID     string `json:"clientId"`
			ClientSecret string `json:"clientSecret"`
		}{
			ClientID:     resp.ClientID,
			ClientSecret: resp.ClientSecret,
		},
	}, nil
}

// ========== 辅助函数 ==========

// getUserFromContext 从上下文获取用户
func getUserFromContext(ctx context.Context) *model.UserModel {
	if u := ctx.Value(ctxUserKey); u != nil {
		if user, ok := u.(*model.UserModel); ok {
			return user
		}
	}
	return nil
}
