package h

import (
	"context"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"

	"auth/utils"
)

// NewConfig builds the huma configuration shared by the running server and by
// the document dump (go run . --dump-openapi). Keeping one constructor means the
// served API and the generated document cannot drift apart.
func NewConfig(title, version string) huma.Config {
	// huma 默认把每个切片都标成可空（type: ["array","null"]），而契约里的数组
	// 字段没有一个是可空的。不关掉它，生成的客户端会把每个列表都当成可能为
	// null，于是调用方到处要补判空。
	huma.DefaultArrayNullable = false //nolint:reassign // huma's schema defaults are process-wide by design

	cfg := huma.DefaultConfig(title, version)
	// huma 默认的 schema-link 钩子会给每个响应体注入 $schema 字段并加 Link 头，
	// 这会让实际输出与前端的契约不一致。关掉它，保证线上形状与契约逐字段相同，
	// heyapi 生成的客户端也不会多出额外字段。
	cfg.CreateHooks = nil
	return cfg
}

// NewAPI 会基于 Fiber 实例构建 Huma API，并按约定创建 /api/v1 分组。
func NewAPI(router *gin.Engine, cfg *utils.AppConfig) (huma.API, *huma.Group) {
	title := cfg.APITitle
	if title == "" {
		title = "Auth Service API"
	}

	version := cfg.APIVersion
	if version == "" {
		version = "1.0.0"
	}

	apiConfig := NewConfig(title, version)

	if !cfg.OpenAPIEnabled {
		apiConfig.OpenAPIPath = ""
		apiConfig.DocsPath = ""
		apiConfig.SchemasPath = ""
		apiConfig.Transformers = nil
		apiConfig.CreateHooks = nil
	}

	if cfg.OpenAPIEnabled && cfg.DocsPath != "" {
		apiConfig.DocsPath = cfg.DocsPath
	}

	// 让 Fiber 的 request logger 能拿到 Huma 的错误详情（否则只能看到 500 / "-"）。
	// 这里只记录 5xx，避免 4xx 过多刷屏。
	apiConfig.Transformers = append(apiConfig.Transformers, func(ctx huma.Context, status string, v any) (any, error) {
		if status != "" && status[0] == '5' {
			msg := ""
			if em, ok := v.(*huma.ErrorModel); ok {
				msg = em.Detail
				if len(em.Errors) > 0 {
					parts := make([]string, 0, len(em.Errors))
					for _, d := range em.Errors {
						if d == nil {
							continue
						}
						if s := strings.TrimSpace(d.Error()); s != "" {
							parts = append(parts, s)
						}
					}
					if len(parts) > 0 {
						msg = strings.TrimSpace(msg) + ": " + strings.Join(parts, "; ")
					}
				}
			} else if err, ok := v.(error); ok {
				msg = err.Error()
			}

			msg = strings.TrimSpace(msg)
			if msg != "" {
				// Best-effort: 如果未来换 adapter，不要因为 unwrap panic 影响接口响应。
				func() {
					defer func() { _ = recover() }()
					humagin.Unwrap(ctx).Set("huma_error", msg)
				}()
			}
		}
		return v, nil
	})

	api := humagin.New(router, apiConfig)
	api.UseMiddleware(ClientMetaMiddleware(cfg.TrustedProxies))
	group := huma.NewGroup(api, "/api/v1")

	return api, group
}

// HumaRegister 简化 huma.Register 调用
// 注意：Huma v2 使用 context.Context 作为处理函数参数
func HumaRegister[I, O any](api huma.API, op huma.Operation, handler func(ctx context.Context, input *I) (*O, error)) {
	huma.Register(api, op, handler)
}
