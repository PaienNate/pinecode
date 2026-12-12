package contractimpl

import (
	"context"
	"sync"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/host/search"
)

var (
	activeSearchMu sync.RWMutex
	activeSearch   *search.Manager
)

func setActiveSearchManager(mgr *search.Manager) {
	activeSearchMu.Lock()
	activeSearch = mgr
	activeSearchMu.Unlock()
}

func notifyGlobalSearchTitleChanged(sessionID string) {
	activeSearchMu.RLock()
	mgr := activeSearch
	activeSearchMu.RUnlock()
	if mgr != nil {
		mgr.NotifySessionTitleChanged(sessionID)
	}
}

func (d Deps) searchManager() (*search.Manager, error) {
	if d.Search == nil {
		return nil, huma.Error503ServiceUnavailable("global search manager is not initialized")
	}
	return d.Search, nil
}

func (d Deps) searchStatus() (*contract.SearchStatusResponse, error) {
	mgr, err := d.searchManager()
	if err != nil {
		return nil, err
	}
	return &contract.SearchStatusResponse{Body: mgr.Status()}, nil
}

func (d Deps) searchSettingsUpdate(req *contract.SearchSettingsUpdateRequest) (*contract.SearchStatusResponse, error) {
	mgr, err := d.searchManager()
	if err != nil {
		return nil, err
	}
	if req.Body.Enabled != nil {
		st, err := mgr.SetEnabled(*req.Body.Enabled)
		if err != nil {
			return nil, huma.Error500InternalServerError(err.Error())
		}
		return &contract.SearchStatusResponse{Body: st}, nil
	}
	return &contract.SearchStatusResponse{Body: mgr.Status()}, nil
}

func (d Deps) searchRebuild() (*contract.SearchStatusResponse, error) {
	mgr, err := d.searchManager()
	if err != nil {
		return nil, err
	}
	st, err := mgr.Rebuild()
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &contract.SearchStatusResponse{Body: st}, nil
}

func (d Deps) searchIndexClear() (*contract.SearchStatusResponse, error) {
	mgr, err := d.searchManager()
	if err != nil {
		return nil, err
	}
	st, err := mgr.Clear()
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &contract.SearchStatusResponse{Body: st}, nil
}

func (d Deps) searchMessages(ctx context.Context, req *contract.SearchMessagesRequest) (*contract.SearchMessagesResponse, error) {
	mgr, err := d.searchManager()
	if err != nil {
		return nil, err
	}
	res, err := mgr.Search(ctx, search.QueryRequest{
		Query:     req.Query,
		Role:      req.Role,
		ProjectID: req.ProjectID,
		From:      search.ParseOptionalInt64(req.From),
		To:        search.ParseOptionalInt64(req.To),
		Sort:      req.Sort,
		GroupBy:   req.GroupBy,
		Limit:     req.Limit,
		Offset:    req.Offset,
	})
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &contract.SearchMessagesResponse{Body: res}, nil
}
