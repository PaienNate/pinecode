package contractimpl

import (
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
	"auth/internal/llm/statistics"
	"auth/model"
)

func statisticsFilterOf(in *contract.StatisticsReportRequest) statistics.Filter {
	return statistics.Filter{
		From:     in.From,
		To:       in.To,
		Timezone: in.Timezone,
		Provider: in.Provider,
		Model:    in.Model,
		Project:  in.Project,
		Source:   in.Source,
	}
}

func (d Deps) statisticsReport(in *contract.StatisticsReportRequest) (any, error) {
	if d.Statistics == nil {
		return nil, huma.Error503ServiceUnavailable("statistics store is unavailable")
	}
	filter := statisticsFilterOf(in)
	if err := filter.Validate(); err != nil {
		return nil, humaBadRequest(err.Error())
	}
	result, err := d.Statistics.Query(filter)
	if err != nil {
		return nil, err
	}
	return &contract.StatisticsReportResponse{Body: result}, nil
}

func (d Deps) statisticsPage(in *contract.StatisticsReportRequest) (any, error) {
	if d.Statistics == nil {
		return nil, huma.Error503ServiceUnavailable("statistics store is unavailable")
	}
	filter := statisticsFilterOf(in)
	if err := filter.Validate(); err != nil {
		return nil, humaBadRequest(err.Error())
	}
	report, allTime, err := d.Statistics.Page(filter)
	if err != nil {
		return nil, err
	}
	settings, err := d.Statistics.Settings()
	if err != nil {
		return nil, err
	}

	projectNames := map[string]string{}
	if db, dbErr := d.rdb(); dbErr == nil && db != nil {
		var rows []model.ProjectModel
		if err := db.Select("id, name, worktree").Find(&rows).Error; err == nil {
			for _, p := range rows {
				label := strings.TrimSpace(p.Name)
				if label == "" && strings.TrimSpace(p.Worktree) != "" {
					label = filepath.Base(strings.TrimRight(p.Worktree, "/\\"))
				}
				if label != "" {
					projectNames[p.ID] = label
				}
			}
		}
	}

	today, err := d.Statistics.Today(filter.Timezone)
	if err != nil {
		return nil, err
	}

	return &contract.StatisticsPageResponse{
		Body: contract.StatisticsPageBody{
			Report:       report,
			AllTime:      allTime,
			Today:        today,
			Settings:     settings,
			ProjectNames: projectNames,
		},
	}, nil
}

func (d Deps) statisticsToday(in *contract.StatisticsTodayRequest) (any, error) {
	if d.Statistics == nil {
		return nil, huma.Error503ServiceUnavailable("statistics store is unavailable")
	}
	tz := ""
	if in != nil {
		tz = strings.TrimSpace(in.Timezone)
	}
	today, err := d.Statistics.Today(tz)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	return &contract.StatisticsTodayResponse{Body: today}, nil
}

func (d Deps) statisticsLogs(in *contract.StatisticsLogsRequest) (any, error) {
	if d.Statistics == nil {
		return nil, huma.Error503ServiceUnavailable("statistics store is unavailable")
	}
	filter := statistics.LogFilter{
		Filter: statistics.Filter{
			From:     in.From,
			To:       in.To,
			Timezone: in.Timezone,
			Provider: in.Provider,
			Model:    in.Model,
			Project:  in.Project,
			Source:   in.Source,
		},
		Status:   in.Status,
		Page:     in.Page,
		PageSize: in.PageSize,
	}
	page, err := d.Statistics.Logs(filter)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	return &contract.StatisticsLogsResponse{Body: page}, nil
}

func (d Deps) statisticsSettingsUpdate(in *contract.StatisticsSettingsUpdateRequest) (any, error) {
	if d.Statistics == nil {
		return nil, huma.Error503ServiceUnavailable("statistics store is unavailable")
	}
	if in == nil {
		return nil, humaBadRequest("invalid statistics settings payload")
	}
	if in.Body.Timezone != nil && strings.TrimSpace(*in.Body.Timezone) != "" {
		if _, err := time.LoadLocation(strings.TrimSpace(*in.Body.Timezone)); err != nil {
			return nil, humaBadRequest("invalid timezone: " + err.Error())
		}
	}
	validNum := func(v float64) bool { return v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0) }
	var cleanedPrices map[string]statistics.Price
	if in.Body.Prices != nil {
		cleanedPrices = make(map[string]statistics.Price, len(in.Body.Prices))
		for rawName, p := range in.Body.Prices {
			name := strings.TrimSpace(rawName)
			if name == "" {
				return nil, humaBadRequest("price model name must not be empty")
			}
			if !validNum(p.Input) || !validNum(p.Output) || (p.Cached != nil && !validNum(*p.Cached)) {
				return nil, humaBadRequest("price values must be finite non-negative numbers")
			}
			cleanedPrices[name] = p
		}
	}

	var updated statistics.Settings
	if err := d.Statistics.UpdateSettings(func(st *statistics.Settings) error {
		if in.Body.Enabled != nil {
			st.Disabled = !*in.Body.Enabled
		}
		if in.Body.Timezone != nil {
			st.Timezone = strings.TrimSpace(*in.Body.Timezone)
		}
		if cleanedPrices != nil {
			st.Prices = cleanedPrices
		}
		updated = *st
		return nil
	}); err != nil {
		return nil, err
	}
	return &contract.StatisticsSettingsResponse{Body: updated}, nil
}

func (d Deps) statisticsClear(in *contract.StatisticsClearRequest) (any, error) {
	if d.Statistics == nil {
		return nil, huma.Error503ServiceUnavailable("statistics store is unavailable")
	}
	now := time.Now().UTC()
	var cutoff time.Time
	keep := ""
	if in != nil {
		keep = strings.TrimSpace(in.Keep)
	}
	switch keep {
	case "", "none":
		cutoff = now
	case "30d":
		cutoff = now.AddDate(0, 0, -30)
	case "90d":
		cutoff = now.AddDate(0, 0, -90)
	case "365d":
		cutoff = now.AddDate(0, 0, -365)
	default:
		return nil, humaBadRequest("unsupported keep value")
	}
	if err := d.Statistics.Clear(cutoff); err != nil {
		return nil, err
	}
	return &contract.StatisticsClearResponse{Body: contract.StatisticsClearBody{Cleared: true}}, nil
}
