//go:build no_dingtalk

package platform

import "auth/internal/gateway"

func registerDingTalk(_ *gateway.Registry) {}
