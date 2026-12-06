package h

import "github.com/danielgtaylor/huma/v2"

// ProtectWebSearch applies the existing administrator boundary to settings and
// live engine diagnostics. The provider-options route exposes only public names.
//
// A local test instance has no login to obtain an administrator token with, and
// its workbench is already open on loopback, so the boundary is dropped there
// with the rest of the workbench gate.
func ProtectWebSearch(api huma.API, tokens []string, noAuth bool) {
	if noAuth {
		return
	}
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
