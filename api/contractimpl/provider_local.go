package contractimpl

import (
	"context"

	"auth/api/contract"
	"auth/internal/llm"
)

func (d Deps) providerLocalDetect(ctx context.Context) (any, error) {
	found := llm.DetectLocalServers(ctx)
	out := &contract.ProviderLocalDetectResponse{}
	out.Body.Servers = make([]contract.ProviderLocalServer, 0, len(found))
	for _, srv := range found {
		out.Body.Servers = append(out.Body.Servers, contract.ProviderLocalServer{
			Name:           srv.Name,
			BaseURL:        srv.BaseURL,
			Models:         srv.Models,
			SuggestedModel: srv.SuggestedModel,
		})
	}
	return out, nil
}
