//go:build !no_dingtalk

package platform

import (
	"auth/internal/gateway"
	"auth/internal/gateway/platform/dingtalk"
)

func registerDingTalk(reg *gateway.Registry) {
	reg.Register(gateway.PlatformDingTalk, dingtalk.New)
}
