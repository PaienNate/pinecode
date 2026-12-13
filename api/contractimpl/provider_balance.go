package contractimpl

import (
	"context"
	"errors"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/llm/models"
	"auth/model"
	"auth/service/balance"
	"auth/service/provider"
)

func balanceInput(c *contract.ProviderBalanceConfig) *provider.BalanceConfig {
	if c == nil {
		return nil
	}
	return &provider.BalanceConfig{Adapter: c.Adapter, Endpoint: c.Endpoint, UserID: c.UserID, Unit: c.Unit, QuotaPerUnit: c.QuotaPerUnit}
}
func balanceDTO(row model.ProviderModel, s balance.Snapshot) contract.ProviderBalance {
	cfg, _ := provider.Balance(row)
	name := row.DisplayName
	if name == "" {
		name = row.Name
	}
	out := contract.ProviderBalance{ProviderID: contract.ProviderID(row.ID), Name: name, Adapter: cfg.Adapter, State: s.State, Entries: []contract.ProviderBalanceEntry{}, Warnings: append([]string{}, s.Reading.Warnings...), Plan: s.Reading.Plan, Available: s.Reading.Available, Error: s.Error, LastSuccessAt: s.LastSuccessAt, LastAttemptAt: s.LastAttemptAt, NextRefreshAt: s.NextRefreshAt}
	for _, e := range s.Reading.Entries {
		var value any
		if e.Kind == "window" {
			value = contract.ProviderBalanceWindow{Kind: "window", ID: e.ID, Label: e.Label, Window: e.Window, SourceUnit: e.SourceUnit, UsedPercent: e.UsedPercent, RemainingPercent: e.RemainingPercent, ResetsAt: e.ResetsAt}
		} else {
			value = contract.ProviderBalanceAmount{Kind: "balance", ID: e.ID, Remaining: e.Remaining, Unit: e.Unit, Used: e.Used, Granted: e.Granted, ToppedUp: e.ToppedUp}
		}
		out.Entries = append(out.Entries, contract.ProviderBalanceEntry{Value: value})
	}
	return out
}
func (d Deps) providerBalanceList() (any, error) {
	db, err := d.rdb()
	if err != nil {
		return nil, err
	}
	rows, err := provider.List(db)
	if err != nil {
		return nil, err
	}
	out := &contract.ProviderBalanceListResponse{}
	out.Body.Data = []contract.ProviderBalance{}
	for _, row := range rows {
		cfg, err := provider.Balance(row)
		if err != nil || cfg.Adapter != "off" {
			out.Body.Data = append(out.Body.Data, balanceDTO(row, d.Balances.Snapshot(row)))
		}
	}
	return out, nil
}
func (d Deps) providerBalanceRefresh(ctx context.Context, in *contract.ProviderBalanceRefreshRequest) (any, error) {
	db, err := d.rdb()
	if err != nil {
		return nil, err
	}
	row, err := provider.Get(db, string(in.ProviderID))
	if errors.Is(err, provider.ErrNotFound) {
		return nil, huma.Error404NotFound("provider not found")
	}
	if err != nil {
		return nil, err
	}
	prevPlan, hadPrevPlan := models.ProviderPlan(row.ID)
	s := d.Balances.Refresh(ctx, *row)
	nextPlan, hasNextPlan := models.ProviderPlan(row.ID)
	if hasNextPlan && (!hadPrevPlan || nextPlan != prevPlan) {
		contract.PublishTypedEvent("model.updated", map[string]any{})
	}
	// Re-read identity after the asynchronous fetch: a removed or edited account
	// must never publish its previous reading to an outstanding HTTP request.
	current, err := provider.Get(db, string(in.ProviderID))
	if errors.Is(err, provider.ErrNotFound) {
		return nil, huma.Error404NotFound("provider not found")
	}
	if err != nil {
		return nil, err
	}
	if current.BalanceConfig != row.BalanceConfig || current.BalanceToken != row.BalanceToken || current.APIKey != row.APIKey || current.APIKeyCommand != row.APIKeyCommand || current.Proxy != row.Proxy || current.Enabled != row.Enabled {
		s = d.Balances.Snapshot(*current)
	}
	out := &contract.ProviderBalanceRefreshResponse{}
	out.Body.Data = balanceDTO(*current, s)
	return out, nil
}
