// These types are the wire contract the web UI expects, and this package is the
// authority the TypeScript client is generated from: the UI is built out of what
// this package serves. Field names, optionality and shapes must match the
// frontend exactly, because it deserialises them without a schema check: a
// renamed field fails silently in the browser.

package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"auth/internal/statistics"
)

// RegisterUsage mounts the workbench statistics query.
func RegisterUsage(api huma.API, h Handler) {
	huma.Register(api, huma.Operation{Method: http.MethodGet, Path: "/api/statistics", OperationID: "statistics.report", Summary: "Query recorded workbench usage", Tags: []string{"statistics"}}, wrap[StatisticsReportRequest, StatisticsReportResponse]("statistics.report", h))
}

// StatisticsReportRequest selects a range of recorded model usage.
type StatisticsReportRequest struct {
	From     string `query:"from"`
	To       string `query:"to"`
	Timezone string `query:"timezone"`
	Provider string `query:"provider"`
	Model    string `query:"model"`
	Project  string `query:"project"`
}
type StatisticsReportResponse struct{ Body statistics.Report }
