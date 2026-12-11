//go:build !no_qqbot

package platform

import (
	"auth/internal/gateway"
	"auth/internal/gateway/platform/qqbot"
)

func registerQQBot(reg *gateway.Registry) {
	reg.Register(gateway.PlatformQQBot, qqbot.New)
}
