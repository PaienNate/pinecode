package platform

import "auth/internal/gateway"

// RegisterAll registers every compiled-in IM platform adapter with reg.
func RegisterAll(reg *gateway.Registry) {
	registerFeishu(reg)
	registerDingTalk(reg)
	registerQQBot(reg)
}
