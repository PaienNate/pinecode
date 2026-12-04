package attachment

// ParentIDType 附件父级类型
// 用于标识附件所属的业务实体类型
type ParentIDType string

const (
	// ParentIDTypeGeneric 通用类型
	ParentIDTypeGeneric ParentIDType = "generic"
	// ParentIDTypeUser 用户
	ParentIDTypeUser ParentIDType = "user"
	// ParentIDTypeProject 项目
	ParentIDTypeProject ParentIDType = "project"
	// ParentIDTypeDocument 文档
	ParentIDTypeDocument ParentIDType = "document"
	// ParentIDTypeComment 评论
	ParentIDTypeComment ParentIDType = "comment"
	// ParentIDTypeMessage 消息
	ParentIDTypeMessage ParentIDType = "message"
	// ParentIDTypeTask 任务
	ParentIDTypeTask ParentIDType = "task"
	// ParentIDTypeAudit 审计
	ParentIDTypeAudit ParentIDType = "audit"
	// ParentIDTypeIssue 问题
	ParentIDTypeIssue ParentIDType = "issue"
)

// String 返回字符串值
func (t ParentIDType) String() string {
	return string(t)
}

// IsValid 检查类型是否有效
func (t ParentIDType) IsValid() bool {
	switch t {
	case ParentIDTypeGeneric, ParentIDTypeUser, ParentIDTypeProject,
		ParentIDTypeDocument, ParentIDTypeComment, ParentIDTypeMessage,
		ParentIDTypeTask, ParentIDTypeAudit, ParentIDTypeIssue:
		return true
	}
	return false
}
