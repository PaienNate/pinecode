package audit

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/h"
	"auth/model"
	auditService "auth/service/audit"
	"auth/utils"
)

const (
	auditTag  = "admin-审计日志"
	auditPath = "/api/v1/admin/audit"
)

// Register 注册审计日志路由
func Register(api huma.API, cfg *utils.AppConfig) {
	adminMiddleware := h.AdminOrUserTokenMiddleware(cfg.AdminTokens)

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        auditPath + "/logs",
		Summary:     "查询审计日志",
		Description: "查询审计日志列表",
		OperationID: "admin-audit-logs",
		Tags:        []string{auditTag},
		Middlewares: huma.Middlewares{adminMiddleware},
	}, auditLogsHandler)
}

type logsInput struct {
	UserID   string `query:"userId" doc:"用户ID"`
	Action   string `query:"action" doc:"操作类型"`
	Resource string `query:"resource" doc:"资源类型"`
	Success  string `query:"success" doc:"是否成功(true/false)"`
	Page     int    `query:"page" doc:"页码" default:"1"`
	PageSize int    `query:"pageSize" doc:"每页数量" default:"20"`
}

type logsOutput struct {
	Body struct {
		Items    []model.AuditLogModel `json:"items"`
		Total    int64                 `json:"total"`
		Page     int                   `json:"page"`
		PageSize int                   `json:"pageSize"`
	}
}

func auditLogsHandler(ctx context.Context, input *logsInput) (*logsOutput, error) {
	// 解析 success 参数
	var success *bool
	if input.Success != "" {
		val := input.Success == "true"
		success = &val
	}

	result, err := auditService.Query(auditService.QueryParams{
		UserID:   input.UserID,
		Action:   input.Action,
		Resource: input.Resource,
		Success:  success,
		Page:     input.Page,
		PageSize: input.PageSize,
	})
	if err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, err.Error())
	}

	return &logsOutput{
		Body: struct {
			Items    []model.AuditLogModel `json:"items"`
			Total    int64                 `json:"total"`
			Page     int                   `json:"page"`
			PageSize int                   `json:"pageSize"`
		}{
			Items:    result.Items,
			Total:    result.Total,
			Page:     result.Page,
			PageSize: result.PageSize,
		},
	}, nil
}
