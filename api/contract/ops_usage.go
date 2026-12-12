// These types are the wire contract the web UI expects, and this package is the
// authority the TypeScript client is generated from: the UI is built out of what
// this package serves. Field names, optionality and shapes must match the
// frontend exactly, because it deserialises them without a schema check: a
// renamed field fails silently in the browser.

package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"auth/internal/llm/statistics"
)

// RegisterUsage mounts the workbench statistics operations.
func RegisterUsage(api huma.API, h Handler) {
	huma.Register(api, huma.Operation{Method: http.MethodGet, Path: "/api/statistics", OperationID: "statistics.report", Summary: "Query recorded workbench usage", Tags: []string{"statistics"}}, wrap[StatisticsReportRequest, StatisticsReportResponse]("statistics.report", h))
	huma.Register(api, huma.Operation{Method: http.MethodGet, Path: "/api/statistics/page", OperationID: "statistics.page", Summary: "Query statistics dashboard page (filtered + lifetime + settings + today spend)", Tags: []string{"statistics"}}, wrap[StatisticsReportRequest, StatisticsPageResponse]("statistics.page", h))
	huma.Register(api, huma.Operation{Method: http.MethodGet, Path: "/api/statistics/today", OperationID: "statistics.today", Summary: "Query today's spend summary and per-provider breakdown", Tags: []string{"statistics"}}, wrap[StatisticsTodayRequest, StatisticsTodayResponse]("statistics.today", h))
	huma.Register(api, huma.Operation{Method: http.MethodGet, Path: "/api/statistics/logs", OperationID: "statistics.logs", Summary: "Query paginated LLM request logs", Tags: []string{"statistics"}}, wrap[StatisticsLogsRequest, StatisticsLogsResponse]("statistics.logs", h))
	huma.Register(api, huma.Operation{Method: http.MethodPut, Path: "/api/statistics/settings", OperationID: "statistics.settings.update", Summary: "Update statistics collection, timezone and custom model prices", Tags: []string{"statistics"}}, wrap[StatisticsSettingsUpdateRequest, StatisticsSettingsResponse]("statistics.settings.update", h))
	huma.Register(api, huma.Operation{Method: http.MethodDelete, Path: "/api/statistics", OperationID: "statistics.clear", Summary: "Clear recorded usage statistics", Tags: []string{"statistics"}}, wrap[StatisticsClearRequest, StatisticsClearResponse]("statistics.clear", h))
}

// StatisticsReportRequest selects a range of recorded model usage.
type StatisticsReportRequest struct {
	From     string `query:"from"`
	To       string `query:"to"`
	Timezone string `query:"timezone"`
	Provider string `query:"provider"`
	Model    string `query:"model"`
	Project  string `query:"project"`
	Source   string `query:"source"`
}

type StatisticsReportResponse struct{ Body statistics.Report }

// StatisticsPageBody mirrors coddy-agent's full statistics dashboard payload:
// the filtered report, the lifetime summary (for calendar + filter options),
// persisted settings, and human-readable project names for project IDs.
type StatisticsPageBody struct {
	Report       statistics.Report     `json:"report"`
	AllTime      statistics.Report     `json:"allTime"`
	Today        statistics.TodaySpend `json:"today"`
	Settings     statistics.Settings   `json:"settings"`
	ProjectNames map[string]string     `json:"projectNames"`
}

type StatisticsPageResponse struct{ Body StatisticsPageBody }

// StatisticsTodayRequest queries today's spend in the given timezone.
type StatisticsTodayRequest struct {
	Timezone string `query:"timezone"`
}

type StatisticsTodayResponse struct{ Body statistics.TodaySpend }

// StatisticsLogsRequest queries paginated LLM request logs.
type StatisticsLogsRequest struct {
	From     string `query:"from"`
	To       string `query:"to"`
	Timezone string `query:"timezone"`
	Provider string `query:"provider"`
	Model    string `query:"model"`
	Project  string `query:"project"`
	Source   string `query:"source"`
	Status   string `query:"status"`
	Page     int    `query:"page"`
	PageSize int    `query:"pageSize"`
}

type StatisticsLogsResponse struct{ Body statistics.LogsPage }

// StatisticsSettingsUpdateRequest updates collection enablement, default
// timezone, and custom per-model USD/1M-token tariffs.
type StatisticsSettingsUpdateRequest struct {
	Body struct {
		Enabled  *bool                       `json:"enabled,omitempty"`
		Timezone *string                     `json:"timezone,omitempty" maxLength:"128"`
		Prices   map[string]statistics.Price `json:"prices,omitempty"`
	}
}

type StatisticsSettingsResponse struct{ Body statistics.Settings }

// StatisticsClearRequest clears statistics older than the kept window ("none"
// clears everything).
type StatisticsClearRequest struct {
	Keep string `query:"keep" enum:"none,30d,90d,365d"`
}

type StatisticsClearBody struct {
	Cleared bool `json:"cleared"`
}

type StatisticsClearResponse struct{ Body StatisticsClearBody }
