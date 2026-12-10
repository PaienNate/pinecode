package audit

import (
	"encoding/json"
	"time"

	"auth/model"
)

// Action 审计动作类型
const (
	// 用户操作
	ActionUserSignin               = "user.signin"
	ActionUserSigninFailed         = "user.signin.failed"
	ActionUserSignout              = "user.signout"
	ActionUserChangePassword       = "user.change_password"
	ActionUserPasswordResetRequest = "user.password_reset.request"
	ActionUserPasswordReset        = "user.password_reset.confirm"
	ActionUserUpdateInfo           = "user.update_info"
	ActionUserTokenRefresh         = "user.token_refresh"
	ActionUserBindEmail            = "user.bind_email"
	ActionUserOAuthClientCreate    = "user.oauth_client.create"

	// OAuth 操作
	ActionOAuthLogin     = "oauth.login"
	ActionOAuthBind      = "oauth.bind"
	ActionOAuthUnbind    = "oauth.unbind"
	ActionOAuthAuthorize = "oauth.authorize"
	ActionOAuthRevoke    = "oauth.revoke"

	// 管理员操作
	ActionAdminUserList    = "admin.user.list"
	ActionAdminUserGet     = "admin.user.get"
	ActionAdminUserCreate  = "admin.user.create"
	ActionAdminUserUpdate  = "admin.user.update"
	ActionAdminUserDelete  = "admin.user.delete"
	ActionAdminUserDisable = "admin.user.disable"
	ActionAdminUserEnable  = "admin.user.enable"

	// OAuth 管理
	ActionAdminOAuthList   = "admin.oauth.list"
	ActionAdminOAuthCreate = "admin.oauth.create"
	ActionAdminOAuthUpdate = "admin.oauth.update"
	ActionAdminOAuthDelete = "admin.oauth.delete"

	ActionAdminOAuthClientCreate           = "admin.oauth_client.create"
	ActionAdminOAuthClientUpdate           = "admin.oauth_client.update"
	ActionAdminOAuthClientDelete           = "admin.oauth_client.delete"
	ActionAdminOAuthClientRegenerateSecret = "admin.oauth_client.regenerate_secret"
)

// LogEntry 审计日志条目
type LogEntry struct {
	UserID     string
	Username   string
	Action     string
	Resource   string
	ResourceID string
	Detail     interface{}
	IP         string
	UserAgent  string
	Success    bool
	Error      string
}

// Log 记录审计日志
func Log(entry LogEntry) {
	db := model.GetDB()
	if db == nil {
		return
	}

	var detail string
	if entry.Detail != nil {
		if b, err := json.Marshal(entry.Detail); err == nil {
			detail = string(b)
		}
	}

	log := model.AuditLogModel{
		CreatedAt:  time.Now(),
		UserID:     entry.UserID,
		Username:   entry.Username,
		Action:     entry.Action,
		Resource:   entry.Resource,
		ResourceID: entry.ResourceID,
		Detail:     detail,
		IP:         entry.IP,
		UserAgent:  entry.UserAgent,
		Success:    entry.Success,
		Error:      entry.Error,
	}

	db.Create(&log)
}

// LogSuccess 记录成功的审计日志
func LogSuccess(userID, username, action, resource, resourceID, ip, userAgent string, detail interface{}) {
	Log(LogEntry{
		UserID:     userID,
		Username:   username,
		Action:     action,
		Resource:   resource,
		ResourceID: resourceID,
		Detail:     detail,
		IP:         ip,
		UserAgent:  userAgent,
		Success:    true,
	})
}

// LogFailure 记录失败的审计日志
func LogFailure(userID, username, action, resource, resourceID, ip, userAgent, errMsg string, detail interface{}) {
	Log(LogEntry{
		UserID:     userID,
		Username:   username,
		Action:     action,
		Resource:   resource,
		ResourceID: resourceID,
		Detail:     detail,
		IP:         ip,
		UserAgent:  userAgent,
		Success:    false,
		Error:      errMsg,
	})
}

// Query 查询审计日志
type QueryParams struct {
	UserID    string
	Action    string
	Resource  string
	Success   *bool
	StartTime *time.Time
	EndTime   *time.Time
	Page      int
	PageSize  int
}

type QueryResult struct {
	Items    []model.AuditLogModel `json:"items"`
	Total    int64                 `json:"total"`
	Page     int                   `json:"page"`
	PageSize int                   `json:"pageSize"`
}

func Query(params QueryParams) (*QueryResult, error) {
	db := model.GetReadDB()
	query := db.Model(&model.AuditLogModel{})

	if params.UserID != "" {
		query = query.Where("user_id = ?", params.UserID)
	}
	if params.Action != "" {
		query = query.Where("action = ?", params.Action)
	}
	if params.Resource != "" {
		query = query.Where("resource = ?", params.Resource)
	}
	if params.Success != nil {
		query = query.Where("success = ?", *params.Success)
	}
	if params.StartTime != nil {
		query = query.Where("created_at >= ?", *params.StartTime)
	}
	if params.EndTime != nil {
		query = query.Where("created_at <= ?", *params.EndTime)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, err
	}

	if params.Page <= 0 {
		params.Page = 1
	}
	if params.PageSize <= 0 {
		params.PageSize = 20
	}
	if params.PageSize > 100 {
		params.PageSize = 100
	}

	var items []model.AuditLogModel
	offset := (params.Page - 1) * params.PageSize
	if err := query.Order("created_at DESC").Offset(offset).Limit(params.PageSize).Find(&items).Error; err != nil {
		return nil, err
	}

	return &QueryResult{
		Items:    items,
		Total:    total,
		Page:     params.Page,
		PageSize: params.PageSize,
	}, nil
}
