// Session migration endpoints (importing conversations from coddy-agent and OpenCode).

package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// RegisterMigration mounts the coddy-agent and OpenCode session migration endpoints.
func RegisterMigration(api huma.API, h Handler) {
	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/migration/coddy/scan",
		OperationID: "migration.coddy.scan",
		Summary:     "Scan a coddy-agent sessions directory",
		Tags:        []string{"migration"},
	}, wrap[MigrationCoddyScanRequest, MigrationCoddyScanResponse]("migration.coddy.scan", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/migration/coddy/run",
		OperationID: "migration.coddy.run",
		Summary:     "Start importing sessions from a coddy-agent sessions directory",
		Tags:        []string{"migration"},
	}, wrap[MigrationCoddyRunRequest, MigrationCoddyJobResponse]("migration.coddy.run", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        "/api/migration/coddy/status",
		OperationID: "migration.coddy.status",
		Summary:     "Get current coddy-agent migration job progress and result",
		Tags:        []string{"migration"},
	}, wrap[struct{}, MigrationCoddyJobResponse]("migration.coddy.status", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/migration/opencode/scan",
		OperationID: "migration.opencode.scan",
		Summary:     "Scan an OpenCode SQLite database",
		Tags:        []string{"migration"},
	}, wrap[MigrationOpenCodeScanRequest, MigrationOpenCodeScanResponse]("migration.opencode.scan", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/migration/opencode/run",
		OperationID: "migration.opencode.run",
		Summary:     "Start importing sessions from an OpenCode SQLite database",
		Tags:        []string{"migration"},
	}, wrap[MigrationOpenCodeRunRequest, MigrationOpenCodeJobResponse]("migration.opencode.run", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        "/api/migration/opencode/status",
		OperationID: "migration.opencode.status",
		Summary:     "Get current OpenCode migration job progress and result",
		Tags:        []string{"migration"},
	}, wrap[struct{}, MigrationOpenCodeJobResponse]("migration.opencode.status", h))
}

type MigrationCoddyCandidate struct {
	Path         string `json:"path"`
	SessionCount int    `json:"sessionCount"`
}

type MigrationCoddyProject struct {
	CWD             string `json:"cwd"`
	SessionCount    int    `json:"sessionCount"`
	SubagentCount   int    `json:"subagentCount"`
	AlreadyImported int    `json:"alreadyImported"`
	Updatable       int    `json:"updatable"`
	MessageCount    int    `json:"messageCount"`
}

type MigrationCoddyScanRequest struct {
	Body struct {
		SourceDir        string `json:"sourceDir,omitempty" maxLength:"4096"`
		IncludeSubagents *bool  `json:"includeSubagents,omitempty"`
		IncludeArchived  *bool  `json:"includeArchived,omitempty"`
		IncludeScheduler *bool  `json:"includeScheduler,omitempty"`
	}
}

type MigrationCoddyScanResult struct {
	SourceDir        string                    `json:"sourceDir"`
	Candidates       []MigrationCoddyCandidate `json:"candidates"`
	TotalSessions    int                       `json:"totalSessions"`
	SubagentSessions int                       `json:"subagentSessions"`
	ArchivedSessions int                       `json:"archivedSessions"`
	SchedulerSkipped int                       `json:"schedulerSkipped"`
	AlreadyImported  int                       `json:"alreadyImported"`
	Updatable        int                       `json:"updatable"`
	TotalMessages    int                       `json:"totalMessages"`
	Projects         []MigrationCoddyProject   `json:"projects"`
	SourceModels     []string                  `json:"sourceModels"`
}

type MigrationCoddyScanResponse struct {
	Body MigrationCoddyScanResult
}

type MigrationCoddyRunRequest struct {
	Body struct {
		SourceDir        string            `json:"sourceDir" minLength:"1" maxLength:"4096"`
		CWDs             []string          `json:"cwds,omitempty"`
		IncludeSubagents *bool             `json:"includeSubagents,omitempty"`
		IncludeArchived  *bool             `json:"includeArchived,omitempty"`
		IncludeScheduler *bool             `json:"includeScheduler,omitempty"`
		Mode             string            `json:"mode,omitempty" enum:"skip,update,overwrite"`
		ModelMap         map[string]string `json:"modelMap,omitempty"`
	}
}

type MigrationCoddyError struct {
	SourceID string `json:"sourceId"`
	Title    string `json:"title,omitempty"`
	Error    string `json:"error"`
}

type MigrationCoddyRunResult struct {
	SourceDir        string                `json:"sourceDir"`
	Imported         int                   `json:"imported"`
	Updated          int                   `json:"updated"`
	Skipped          int                   `json:"skipped"`
	Failed           int                   `json:"failed"`
	EntriesWritten   int                   `json:"entriesWritten"`
	MediaSaved       int                   `json:"mediaSaved"`
	ProjectsResolved int                   `json:"projectsResolved"`
	Errors           []MigrationCoddyError `json:"errors"`
}

type MigrationCoddyJob struct {
	Status       string                   `json:"status" enum:"idle,running,completed,failed"`
	SourceDir    string                   `json:"sourceDir,omitempty"`
	Done         int                      `json:"done"`
	Total        int                      `json:"total"`
	CurrentTitle string                   `json:"currentTitle,omitempty"`
	Error        string                   `json:"error,omitempty"`
	Result       *MigrationCoddyRunResult `json:"result,omitempty"`
}

type MigrationCoddyJobResponse struct {
	Body MigrationCoddyJob
}

type MigrationOpenCodeCandidate struct {
	Path         string `json:"path"`
	SessionCount int    `json:"sessionCount"`
}

type MigrationOpenCodeProject struct {
	CWD             string `json:"cwd"`
	SessionCount    int    `json:"sessionCount"`
	SubagentCount   int    `json:"subagentCount"`
	AlreadyImported int    `json:"alreadyImported"`
	Updatable       int    `json:"updatable"`
	MessageCount    int    `json:"messageCount"`
}

type MigrationOpenCodeScanRequest struct {
	Body struct {
		SourcePath       string `json:"sourcePath,omitempty" maxLength:"4096"`
		IncludeSubagents *bool  `json:"includeSubagents,omitempty"`
		IncludeArchived  *bool  `json:"includeArchived,omitempty"`
	}
}

type MigrationOpenCodeScanResult struct {
	SourcePath       string                       `json:"sourcePath"`
	Candidates       []MigrationOpenCodeCandidate `json:"candidates"`
	TotalSessions    int                          `json:"totalSessions"`
	SubagentSessions int                          `json:"subagentSessions"`
	ArchivedSessions int                          `json:"archivedSessions"`
	AlreadyImported  int                          `json:"alreadyImported"`
	Updatable        int                          `json:"updatable"`
	TotalMessages    int                          `json:"totalMessages"`
	Projects         []MigrationOpenCodeProject   `json:"projects"`
	SourceModels     []string                     `json:"sourceModels"`
}

type MigrationOpenCodeScanResponse struct {
	Body MigrationOpenCodeScanResult
}

type MigrationOpenCodeRunRequest struct {
	Body struct {
		SourcePath       string            `json:"sourcePath" minLength:"1" maxLength:"4096"`
		CWDs             []string          `json:"cwds,omitempty"`
		IncludeSubagents *bool             `json:"includeSubagents,omitempty"`
		IncludeArchived  *bool             `json:"includeArchived,omitempty"`
		Mode             string            `json:"mode,omitempty" enum:"skip,update,overwrite"`
		ModelMap         map[string]string `json:"modelMap,omitempty"`
	}
}

type MigrationOpenCodeError struct {
	SourceID string `json:"sourceId"`
	Title    string `json:"title,omitempty"`
	Error    string `json:"error"`
}

type MigrationOpenCodeRunResult struct {
	SourcePath       string                   `json:"sourcePath"`
	Imported         int                      `json:"imported"`
	Updated          int                      `json:"updated"`
	Skipped          int                      `json:"skipped"`
	Failed           int                      `json:"failed"`
	EntriesWritten   int                      `json:"entriesWritten"`
	MediaSaved       int                      `json:"mediaSaved"`
	ProjectsResolved int                      `json:"projectsResolved"`
	Errors           []MigrationOpenCodeError `json:"errors"`
}

type MigrationOpenCodeJob struct {
	Status       string                      `json:"status" enum:"idle,running,completed,failed"`
	SourcePath   string                      `json:"sourcePath,omitempty"`
	Done         int                         `json:"done"`
	Total        int                         `json:"total"`
	CurrentTitle string                      `json:"currentTitle,omitempty"`
	Error        string                      `json:"error,omitempty"`
	Result       *MigrationOpenCodeRunResult `json:"result,omitempty"`
}

type MigrationOpenCodeJobResponse struct {
	Body MigrationOpenCodeJob
}
