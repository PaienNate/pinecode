//go:build !no_feishu

package platform

import (
	"auth/internal/gateway"
	"auth/internal/gateway/platform/feishu"
)

func registerFeishu(reg *gateway.Registry) {
	reg.Register(gateway.PlatformFeishu, feishu.New)
}
