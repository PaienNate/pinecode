package contractimpl

import (
	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/statistics"
)

func (d Deps) statisticsReport(in *contract.StatisticsReportRequest) (any, error) {
	if d.Statistics == nil {
		return nil, huma.Error503ServiceUnavailable("statistics store is unavailable")
	}
	filter := statistics.Filter{From: in.From, To: in.To, Timezone: in.Timezone, Provider: in.Provider, Model: in.Model, Project: in.Project}
	if err := filter.Validate(); err != nil {
		return nil, humaBadRequest(err.Error())
	}
	result, err := d.Statistics.Query(filter)
	if err != nil {
		return nil, err
	}
	return &contract.StatisticsReportResponse{Body: result}, nil
}
