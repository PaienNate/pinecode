package h

import "github.com/danielgtaylor/huma/v2"

// ProtectWebSearch applies the existing administrator boundary to settings and
// live engine diagnostics. The provider-options route exposes only public names.
func ProtectWebSearch(api huma.API, tokens []string) {
	admin := AdminOrUserTokenMiddleware(tokens)
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		switch ctx.Operation().OperationID {
		case "websearch.settings.get", "websearch.settings.update", "websearch.test":
			admin(ctx, next)
		default:
			next(ctx)
		}
	})
}
