// These types are the wire contract the web UI expects, and this package is the
// authority the TypeScript client is generated from: the UI is built out of what
// this package serves. Field names, optionality and shapes must match the
// frontend exactly, because it deserialises them without a schema check: a
// renamed field fails silently in the browser.

package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// RegisterServer mounts the server operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterServer(api huma.API, h Handler) {
	huma.Register(api, ServerInfoOp, wrap[ServerInfoRequest, ServerInfoResponse]("server.info", h))
	huma.Register(api, ServerMetricsOp, wrap[ServerMetricsRequest, ServerMetricsResponse]("server.metrics", h))
	huma.Register(api, ServerGCOp, wrap[ServerGCRequest, ServerGCResponse]("server.gc", h))
	huma.Register(api, ServerGoroutinesOp, wrap[ServerGoroutinesRequest, ServerGoroutinesResponse]("server.goroutines", h))
	huma.Register(api, ServerVersionOp, wrap[ServerVersionRequest, ServerVersionResponse]("server.version.get", h))
	huma.Register(api, ServerVersionCheckOp, wrap[ServerVersionCheckRequest, ServerVersionResponse]("server.version.check", h))
}

// ServerInfoRequest is the request for GET /api/info.
type ServerInfoRequest struct {
	_ struct{} `json:"-"`
}

// ServerInfoResponseBody is the 200 body of server.info.
type ServerInfoResponseBody = ServerInfo

// ServerInfoResponse is the 200 response for server.info.
type ServerInfoResponse struct {
	Body ServerInfoResponseBody
}

var ServerInfoOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/info",
	OperationID: "server.info",
	Summary:     "Get server info",
	Tags:        []string{"server"},
}

// ServerMetricsRequest is the request for GET /api/server/metrics.
type ServerMetricsRequest struct {
	_ struct{} `json:"-"`
}

// ServerHostMetrics describes host machine CPU, memory, swap, disk, and uptime.
type ServerHostMetrics struct {
	Hostname     string  `json:"hostname"`
	OS           string  `json:"os"`
	Platform     string  `json:"platform"`
	Arch         string  `json:"arch"`
	CPUModel     string  `json:"cpuModel"`
	CPUCores     int     `json:"cpuCores"`
	CPUThreads   int     `json:"cpuThreads"`
	CPUPercent   float64 `json:"cpuPercent"`
	Load1        float64 `json:"load1"`
	Load5        float64 `json:"load5"`
	Load15       float64 `json:"load15"`
	MemTotal     uint64  `json:"memTotal"`
	MemUsed      uint64  `json:"memUsed"`
	MemAvailable uint64  `json:"memAvailable"`
	MemPercent   float64 `json:"memPercent"`
	SwapTotal    uint64  `json:"swapTotal"`
	SwapUsed     uint64  `json:"swapUsed"`
	SwapPercent  float64 `json:"swapPercent"`
	DiskPath     string  `json:"diskPath"`
	DiskTotal    uint64  `json:"diskTotal"`
	DiskUsed     uint64  `json:"diskUsed"`
	DiskFree     uint64  `json:"diskFree"`
	DiskPercent  float64 `json:"diskPercent"`
	UptimeSec    uint64  `json:"uptimeSec"`
}

// ServerProcessMetrics describes the running PineCode process and Go runtime.
type ServerProcessMetrics struct {
	PID           int32   `json:"pid"`
	GoVersion     string  `json:"goVersion"`
	UptimeSec     int64   `json:"uptimeSec"`
	CPUPercent    float64 `json:"cpuPercent"`
	RSSBytes      uint64  `json:"rssBytes"`
	HeapAlloc     uint64  `json:"heapAlloc"`
	HeapInuse     uint64  `json:"heapInuse"`
	HeapSys       uint64  `json:"heapSys"`
	StackInuse    uint64  `json:"stackInuse"`
	SysBytes      uint64  `json:"sysBytes"`
	Goroutines    int     `json:"goroutines"`
	NumGC         uint32  `json:"numGC"`
	LastGCPauseNS uint64  `json:"lastGCPauseNs"`
	NextGC        uint64  `json:"nextGC"`
}

// ServerStorageMetrics reports local SQLite DB and log directory sizes.
type ServerStorageMetrics struct {
	DBPath   string `json:"dbPath"`
	DBBytes  int64  `json:"dbBytes"`
	LogDir   string `json:"logDir"`
	LogBytes int64  `json:"logBytes"`
}

// ServerRuntimeMetrics summarizes active PineCode workload counters.
type ServerRuntimeMetrics struct {
	ActiveSessions int `json:"activeSessions"`
	SSEClients     int `json:"sseClients"`
	RunningShells  int `json:"runningShells"`
	MCPTotal       int `json:"mcpTotal"`
	MCPConnected   int `json:"mcpConnected"`
	LSPTotal       int `json:"lspTotal"`
	LSPRunning     int `json:"lspRunning"`
	Workers        int `json:"workers"`
}

// ServerMetricSample is one historical point from the in-memory ring buffer.
type ServerMetricSample struct {
	Timestamp      int64   `json:"timestamp"`
	HostCPUPercent float64 `json:"hostCpuPercent"`
	HostMemPercent float64 `json:"hostMemPercent"`
	ProcCPUPercent float64 `json:"procCpuPercent"`
	ProcRSSBytes   uint64  `json:"procRssBytes"`
	HeapAlloc      uint64  `json:"heapAlloc"`
	HeapInuse      uint64  `json:"heapInuse"`
	Goroutines     int     `json:"goroutines"`
	LastGCPauseMS  float64 `json:"lastGCPauseMs"`
}

// ServerSQLiteHealth reports live SQLite write-lock responsiveness, WAL/SHM sizes,
// freelist pages, and connection-pool wait statistics.
type ServerSQLiteHealth struct {
	OK               bool    `json:"ok"`
	WriteLockMs      float64 `json:"writeLockMs"`
	DBBytes          int64   `json:"dbBytes"`
	WALBytes         int64   `json:"walBytes"`
	SHMBytes         int64   `json:"shmBytes"`
	FreelistPages    int64   `json:"freelistPages"`
	PageSize         int64   `json:"pageSize"`
	OpenConnections  int     `json:"openConnections"`
	InUseConnections int     `json:"inUseConnections"`
	PoolWaitCount    int64   `json:"poolWaitCount"`
	PoolWaitMs       float64 `json:"poolWaitMs"`
	Error            string  `json:"error,omitempty"`
}

// ServerMetrics is the payload of GET /api/server/metrics.
type ServerMetrics struct {
	Timestamp int64                `json:"timestamp"`
	Host      ServerHostMetrics    `json:"host"`
	Process   ServerProcessMetrics `json:"process"`
	Storage   ServerStorageMetrics `json:"storage"`
	SQLite    *ServerSQLiteHealth  `json:"sqlite,omitempty"`
	Runtime   ServerRuntimeMetrics `json:"runtime"`
	History   []ServerMetricSample `json:"history"`
}

// ServerMetricsResponse is the 200 response for server.metrics.
type ServerMetricsResponse struct {
	Body ServerMetrics
}

var ServerMetricsOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/server/metrics",
	OperationID: "server.metrics",
	Summary:     "Get live host, Go runtime, and PineCode metrics with recent history",
	Tags:        []string{"server"},
}

// ServerGCRequest is the request for POST /api/server/gc.
type ServerGCRequest struct {
	_ struct{} `json:"-"`
}

// ServerGCResult reports heap and RSS sizes before and after GC + FreeOSMemory.
type ServerGCResult struct {
	HeapBefore uint64  `json:"heapBefore"`
	HeapAfter  uint64  `json:"heapAfter"`
	RSSBefore  uint64  `json:"rssBefore"`
	RSSAfter   uint64  `json:"rssAfter"`
	DurationMS float64 `json:"durationMs"`
}

// ServerGCResponse is the 200 response for server.gc.
type ServerGCResponse struct {
	Body ServerGCResult
}

var ServerGCOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/server/gc",
	OperationID: "server.gc",
	Summary:     "Trigger Go garbage collection and release unused OS memory",
	Tags:        []string{"server"},
}

// ServerGoroutinesRequest is the request for GET /api/server/goroutines.
type ServerGoroutinesRequest struct {
	_ struct{} `json:"-"`
}

// ServerGoroutines carries a live goroutine stack dump.
type ServerGoroutines struct {
	Count      int    `json:"count"`
	CapturedAt int64  `json:"capturedAt"`
	Dump       string `json:"dump"`
}

// ServerGoroutinesResponse is the 200 response for server.goroutines.
type ServerGoroutinesResponse struct {
	Body ServerGoroutines
}

var ServerGoroutinesOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/server/goroutines",
	OperationID: "server.goroutines",
	Summary:     "Capture a live Go goroutine stack dump",
	Tags:        []string{"server"},
}

// ServerVersionRequest is the request for GET /api/server/version.
type ServerVersionRequest struct {
	_ struct{} `json:"-"`
}

// ServerVersionCheckRequest is the request for POST /api/server/version/check.
type ServerVersionCheckRequest struct {
	_ struct{} `json:"-"`
}

// ServerVersionUpdate describes the cached or freshly fetched GitHub Release update status.
type ServerVersionUpdate struct {
	Checked           bool   `json:"checked"`
	CheckedAt         string `json:"checkedAt,omitempty"`
	LatestVersion     string `json:"latestVersion,omitempty"`
	LatestPublishedAt string `json:"latestPublishedAt,omitempty"`
	ReleaseURL        string `json:"releaseUrl,omitempty"`
	HasUpdate         bool   `json:"hasUpdate"`
	Error             string `json:"error,omitempty"`
}

// ServerVersionInfo carries PineCode's SemVer metadata and update check state.
type ServerVersionInfo struct {
	Version     string              `json:"version"`
	Core        string              `json:"core"`
	Channel     string              `json:"channel"               enum:"stable,prerelease,dev"`
	Commit      string              `json:"commit,omitempty"`
	Dirty       bool                `json:"dirty,omitempty"`
	PublishedAt string              `json:"publishedAt,omitempty"`
	GoVersion   string              `json:"goVersion"`
	Update      ServerVersionUpdate `json:"update"`
}

// ServerVersionResponse is the 200 response for server.version and server.version.check.
type ServerVersionResponse struct {
	Body ServerVersionInfo
}

var ServerVersionOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/server/version",
	OperationID: "server.version.get",
	Summary:     "Get PineCode SemVer metadata and cached update check state",
	Tags:        []string{"server"},
}

var ServerVersionCheckOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/server/version/check",
	OperationID: "server.version.check",
	Summary:     "Check GitHub Releases for a newer PineCode version",
	Tags:        []string{"server"},
}
