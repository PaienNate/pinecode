//go:build no_feishu

package platform

import "auth/internal/gateway"

func registerFeishu(_ *gateway.Registry) {}
