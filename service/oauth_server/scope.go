package oauth_server

import (
	"strings"
)

// Scope 定义
const (
	ScopeOpenID  = "openid"  // 基础 scope，返回 sub
	ScopeProfile = "profile" // 基本资料，返回 name, picture
	ScopeEmail   = "email"   // 邮箱，返回 email, email_verified
)

// DefaultScopes 默认 scope
var DefaultScopes = []string{ScopeOpenID}

// AllScopes 所有支持的 scope
var AllScopes = []string{ScopeOpenID, ScopeProfile, ScopeEmail}

// ValidateScopes 验证 scope 是否有效
func ValidateScopes(scopes []string) bool {
	if len(scopes) == 0 {
		return true // 空 scope 会使用默认值
	}

	for _, scope := range scopes {
		if !isValidScope(scope) {
			return false
		}
	}
	return true
}

// isValidScope 检查单个 scope 是否有效
func isValidScope(scope string) bool {
	for _, valid := range AllScopes {
		if scope == valid {
			return true
		}
	}
	return false
}

// ParseScopes 解析 scope 字符串（空格分隔）
func ParseScopes(scopeStr string) []string {
	if scopeStr == "" {
		return DefaultScopes
	}

	scopes := strings.Fields(scopeStr)
	if len(scopes) == 0 {
		return DefaultScopes
	}

	// 过滤无效的 scope
	var validScopes []string
	for _, scope := range scopes {
		if isValidScope(scope) {
			validScopes = append(validScopes, scope)
		}
	}

	// 确保至少有 openid
	hasOpenID := false
	for _, scope := range validScopes {
		if scope == ScopeOpenID {
			hasOpenID = true
			break
		}
	}
	if !hasOpenID {
		validScopes = append([]string{ScopeOpenID}, validScopes...)
	}

	return validScopes
}

// ScopesToString 将 scope 列表转为字符串
func ScopesToString(scopes []string) string {
	return strings.Join(scopes, " ")
}

// ScopeContains 检查 scope 列表是否包含指定 scope
func ScopeContains(scopes []string, target string) bool {
	for _, scope := range scopes {
		if scope == target {
			return true
		}
	}
	return false
}

// FilterScopes 过滤出有效的 scope（交集）
func FilterScopes(requested []string, allowed []string) []string {
	if len(allowed) == 0 {
		// 如果没有限制，返回所有有效的请求 scope
		var valid []string
		for _, scope := range requested {
			if isValidScope(scope) {
				valid = append(valid, scope)
			}
		}
		return valid
	}

	allowedSet := make(map[string]bool)
	for _, scope := range allowed {
		allowedSet[scope] = true
	}

	var result []string
	for _, scope := range requested {
		if allowedSet[scope] && isValidScope(scope) {
			result = append(result, scope)
		}
	}

	return result
}
