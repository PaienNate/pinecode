package user

import (
	"context"
	"crypto/rand"
	"math/big"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/h"
	"auth/service/audit"
	userService "auth/service/user"
	"auth/utils"
)

const (
	adminTag  = "admin-管理员"
	adminPath = "/api/v1/admin/user"
)

// RegisterAdmin 注册管理员相关路由
func RegisterAdmin(api huma.API, cfg *utils.AppConfig) {
	adminMiddleware := h.AdminOrUserTokenMiddleware(cfg.AdminTokens)

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        adminPath + "/list",
		Summary:     "用户列表",
		Description: "获取所有用户列表",
		OperationID: "admin-user-list",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminUserListHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminPath + "/create",
		Summary:     "创建用户",
		Description: "管理员创建新用户",
		OperationID: "admin-user-create",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminUserCreateHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminPath + "/disable/{id}",
		Summary:     "禁用用户",
		Description: "禁用指定用户",
		OperationID: "admin-user-disable",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminUserDisableHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminPath + "/enable/{id}",
		Summary:     "启用用户",
		Description: "启用指定用户",
		OperationID: "admin-user-enable",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminUserEnableHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminPath + "/grant-admin/{id}",
		Summary:     "设为管理员",
		Description: "将指定用户设置为管理员",
		OperationID: "admin-user-grant-admin",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminUserGrantAdminHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminPath + "/revoke-admin/{id}",
		Summary:     "取消管理员",
		Description: "撤销指定用户管理员权限",
		OperationID: "admin-user-revoke-admin",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminUserRevokeAdminHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminPath + "/password-reset/{id}",
		Summary:     "重置密码",
		Description: "重置指定用户密码",
		OperationID: "admin-user-password-reset",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminUserPasswordResetHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        adminPath + "/delete/{id}",
		Summary:     "删除用户",
		Description: "删除指定用户",
		OperationID: "admin-user-delete",
		Tags:        []string{adminTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, adminUserDeleteHandler)
}

// ========== 请求/响应结构 ==========

type adminUserListInput struct {
	Page            int    `query:"page" default:"1" doc:"页码"`
	Size            int    `query:"size" default:"20" doc:"每页数量"`
	Keyword         string `query:"keyword" doc:"搜索关键词"`
	IncludeDisabled bool   `query:"includeDisabled" doc:"是否包含禁用用户"`
}

type adminUserListOutput struct {
	Body UserListResponse `json:"body"`
}

func adminUserListHandler(ctx context.Context, input *adminUserListInput) (*adminUserListOutput, error) {
	page := input.Page
	if page < 1 {
		page = 1
	}
	size := input.Size
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}

	req := &userService.UserListRequest{
		Keyword:         input.Keyword,
		IncludeDisabled: input.IncludeDisabled,
	}

	users, total, err := userService.UserList(req, page, size)
	if err != nil {
		return nil, mapError(err)
	}

	dtoList := make([]*userService.UserDTO, len(users))
	for i, u := range users {
		dtoList[i] = userService.ToUserDTO(u)
	}

	return &adminUserListOutput{
		Body: UserListResponse{
			Items: dtoList,
			Total: total,
			Page:  page,
			Size:  size,
		},
	}, nil
}

type adminUserCreateInput struct {
	Body struct {
		Id       string `json:"id,omitempty" doc:"用户ID（可选）"`
		Username string `json:"username" minLength:"2" maxLength:"50" doc:"用户名"`
		Password string `json:"password" minLength:"3" maxLength:"100" doc:"密码"`
		Nickname string `json:"nickname,omitempty" maxLength:"50" doc:"昵称"`
	}
}

type adminUserCreateOutput struct {
	Body UserResponse `json:"body"`
}

func adminActor(ctx context.Context) (string, string) {
	if u := h.GetUserInfo(ctx); u != nil {
		return u.ID, u.Username
	}
	return "", "admin"
}

func adminUserCreateHandler(ctx context.Context, input *adminUserCreateInput) (*adminUserCreateOutput, error) {
	actorID, actorName := adminActor(ctx)
	user, err := userService.UserCreateWithID(
		input.Body.Id,
		input.Body.Username,
		input.Body.Password,
		input.Body.Nickname,
	)
	if err != nil {
		audit.LogFailure(actorID, actorName, audit.ActionAdminUserCreate, "user", "", h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), map[string]string{"username": input.Body.Username})
		return nil, mapError(err)
	}

	audit.LogSuccess(actorID, actorName, audit.ActionAdminUserCreate, "user", user.ID, h.GetClientIP(ctx), h.GetUserAgent(ctx), map[string]string{"username": user.Username})

	return &adminUserCreateOutput{
		Body: UserResponse{Item: userService.ToUserDTO(user)},
	}, nil
}

type adminUserIdInput struct {
	Id string `path:"id" doc:"用户ID"`
}

type adminUserMessageOutput struct {
	Body struct {
		Message string `json:"message"`
	} `json:"body"`
}

func adminUserDisableHandler(ctx context.Context, input *adminUserIdInput) (*adminUserMessageOutput, error) {
	actorID, actorName := adminActor(ctx)
	_, err := userService.UserDisable(input.Id, true)
	if err != nil {
		audit.LogFailure(actorID, actorName, audit.ActionAdminUserDisable, "user", input.Id, h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), nil)
		return nil, mapError(err)
	}

	audit.LogSuccess(actorID, actorName, audit.ActionAdminUserDisable, "user", input.Id, h.GetClientIP(ctx), h.GetUserAgent(ctx), nil)

	return &adminUserMessageOutput{
		Body: struct {
			Message string `json:"message"`
		}{Message: "禁用成功"},
	}, nil
}

func adminUserEnableHandler(ctx context.Context, input *adminUserIdInput) (*adminUserMessageOutput, error) {
	actorID, actorName := adminActor(ctx)
	_, err := userService.UserDisable(input.Id, false)
	if err != nil {
		audit.LogFailure(actorID, actorName, audit.ActionAdminUserEnable, "user", input.Id, h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), nil)
		return nil, mapError(err)
	}

	audit.LogSuccess(actorID, actorName, audit.ActionAdminUserEnable, "user", input.Id, h.GetClientIP(ctx), h.GetUserAgent(ctx), nil)

	return &adminUserMessageOutput{
		Body: struct {
			Message string `json:"message"`
		}{Message: "启用成功"},
	}, nil
}

func adminUserGrantAdminHandler(ctx context.Context, input *adminUserIdInput) (*adminUserMessageOutput, error) {
	actorID, actorName := adminActor(ctx)
	_, err := userService.UserSetAdmin(input.Id, true)
	if err != nil {
		audit.LogFailure(actorID, actorName, audit.ActionAdminUserUpdate, "user", input.Id, h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), map[string]string{"action": "grant_admin"})
		return nil, mapError(err)
	}

	audit.LogSuccess(actorID, actorName, audit.ActionAdminUserUpdate, "user", input.Id, h.GetClientIP(ctx), h.GetUserAgent(ctx), map[string]string{"action": "grant_admin"})

	return &adminUserMessageOutput{
		Body: struct {
			Message string `json:"message"`
		}{Message: "已设为管理员"},
	}, nil
}

func adminUserRevokeAdminHandler(ctx context.Context, input *adminUserIdInput) (*adminUserMessageOutput, error) {
	actorID, actorName := adminActor(ctx)
	_, err := userService.UserSetAdmin(input.Id, false)
	if err != nil {
		audit.LogFailure(actorID, actorName, audit.ActionAdminUserUpdate, "user", input.Id, h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), map[string]string{"action": "revoke_admin"})
		return nil, mapError(err)
	}

	audit.LogSuccess(actorID, actorName, audit.ActionAdminUserUpdate, "user", input.Id, h.GetClientIP(ctx), h.GetUserAgent(ctx), map[string]string{"action": "revoke_admin"})

	return &adminUserMessageOutput{
		Body: struct {
			Message string `json:"message"`
		}{Message: "已取消管理员"},
	}, nil
}

type adminUserPasswordResetInput struct {
	Id   string `path:"id" doc:"用户ID"`
	Body struct {
		Password string `json:"password,omitempty" doc:"新密码"`
	} `required:"false"`
}

type adminUserPasswordResetOutput struct {
	Body struct {
		Message  string `json:"message"`
		Password string `json:"password"`
	}
}

func adminUserPasswordResetHandler(ctx context.Context, input *adminUserPasswordResetInput) (*adminUserPasswordResetOutput, error) {
	actorID, actorName := adminActor(ctx)
	password := input.Body.Password
	if password == "" {
		const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
		limit := big.NewInt(int64(len(alphabet)))
		var generated [16]byte
		for index := range generated {
			value, err := rand.Int(rand.Reader, limit)
			if err != nil {
				return nil, huma.NewError(http.StatusInternalServerError, "生成密码失败")
			}
			generated[index] = alphabet[value.Int64()]
		}
		password = string(generated[:])
	}

	if err := userService.UserUpdatePassword(input.Id, password); err != nil {
		audit.LogFailure(actorID, actorName, audit.ActionAdminUserUpdate, "user", input.Id, h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), map[string]string{"action": "password_reset"})
		return nil, mapError(err)
	}

	audit.LogSuccess(actorID, actorName, audit.ActionAdminUserUpdate, "user", input.Id, h.GetClientIP(ctx), h.GetUserAgent(ctx), map[string]string{"action": "password_reset"})

	output := &adminUserPasswordResetOutput{}
	output.Body.Message = "密码重置成功"
	output.Body.Password = password
	return output, nil
}

func adminUserDeleteHandler(ctx context.Context, input *adminUserIdInput) (*adminUserMessageOutput, error) {
	actorID, actorName := adminActor(ctx)
	if err := userService.UserDelete(input.Id); err != nil {
		audit.LogFailure(actorID, actorName, audit.ActionAdminUserDelete, "user", input.Id, h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), nil)
		return nil, mapError(err)
	}

	audit.LogSuccess(actorID, actorName, audit.ActionAdminUserDelete, "user", input.Id, h.GetClientIP(ctx), h.GetUserAgent(ctx), nil)

	return &adminUserMessageOutput{
		Body: struct {
			Message string `json:"message"`
		}{Message: "删除成功"},
	}, nil
}
