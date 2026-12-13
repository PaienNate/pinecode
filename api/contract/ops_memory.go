// Transparent long-term memory and Dream consolidation contract.
//
// Like every ops file in this package, these Go types are the single source of
// truth used to generate ui/openapi.huma.json and the TypeScript client.

package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"auth/internal/core/memory"
)

// RegisterMemory mounts the Memory & Dream management operations.
func RegisterMemory(api huma.API, h Handler) {
	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        "/api/memory/overview",
		OperationID: "memory.overview",
		Summary:     "Read Memory & Dream statistics, active config, and Chinese embedding presets",
		Tags:        []string{"memory"},
	}, wrap[MemoryOverviewRequest, MemoryOverviewResponse]("memory.overview", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPatch,
		Path:        "/api/memory/config",
		OperationID: "memory.config.update",
		Summary:     "Update Memory, Dream, and Chinese embedding settings",
		Tags:        []string{"memory"},
	}, wrap[MemoryConfigUpdateRequest, MemoryOverviewResponse]("memory.config.update", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        "/api/memory/item",
		OperationID: "memory.item.list",
		Summary:     "List and search long-term memories with live weight metadata",
		Tags:        []string{"memory"},
	}, wrap[MemoryItemListRequest, MemoryItemListResponse]("memory.item.list", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/memory/item",
		OperationID: "memory.item.create",
		Summary:     "Create a new long-term memory item",
		Tags:        []string{"memory"},
	}, wrap[MemoryItemCreateRequest, MemoryItemResponse]("memory.item.create", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPatch,
		Path:        "/api/memory/item/{itemID}",
		OperationID: "memory.item.update",
		Summary:     "Edit a memory item's content, tier, pin state, tags, or importance weight",
		Tags:        []string{"memory"},
	}, wrap[MemoryItemUpdateRequest, MemoryItemResponse]("memory.item.update", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/memory/item/{itemID}/weight",
		OperationID: "memory.item.weight",
		Summary:     "Boost or demote a memory item's importance weight",
		Tags:        []string{"memory"},
	}, wrap[MemoryItemWeightRequest, MemoryItemResponse]("memory.item.weight", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/memory/item/{itemID}/archive",
		OperationID: "memory.item.archive",
		Summary:     "Move a memory item softly into the shadow layer",
		Tags:        []string{"memory"},
	}, wrap[MemoryItemArchiveRequest, MemoryItemResponse]("memory.item.archive", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/memory/item/{itemID}/restore",
		OperationID: "memory.item.restore",
		Summary:     "Resurrect a shadow memory item back into active memory",
		Tags:        []string{"memory"},
	}, wrap[MemoryItemIDRequest, MemoryItemResponse]("memory.item.restore", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodDelete,
		Path:        "/api/memory/item/{itemID}",
		OperationID: "memory.item.delete",
		Summary:     "Permanently delete a memory item",
		Tags:        []string{"memory"},
	}, wrap[MemoryItemIDRequest, MemoryEmptyResponse]("memory.item.delete", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/memory/dream/run",
		OperationID: "memory.dream.run",
		Summary:     "Trigger a Dream consolidation cycle immediately",
		Tags:        []string{"memory"},
	}, wrap[struct{}, MemoryDreamRunResponse]("memory.dream.run", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        "/api/memory/dream/runs",
		OperationID: "memory.dream.runs",
		Summary:     "List Dream consolidation run history",
		Tags:        []string{"memory"},
	}, wrap[MemoryDreamRunsRequest, MemoryDreamRunsResponse]("memory.dream.runs", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        "/api/memory/dream/proposals",
		OperationID: "memory.dream.proposals",
		Summary:     "List Dream consolidation proposals",
		Tags:        []string{"memory"},
	}, wrap[MemoryDreamProposalsRequest, MemoryDreamProposalsResponse]("memory.dream.proposals", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/memory/dream/proposals/{proposalID}/approve",
		OperationID: "memory.dream.proposal.approve",
		Summary:     "Approve and apply a pending Dream proposal",
		Tags:        []string{"memory"},
	}, wrap[MemoryProposalIDRequest, MemoryProposalApproveResponse]("memory.dream.proposal.approve", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/memory/dream/proposals/{proposalID}/reject",
		OperationID: "memory.dream.proposal.reject",
		Summary:     "Reject a pending Dream proposal",
		Tags:        []string{"memory"},
	}, wrap[MemoryProposalIDRequest, MemoryProposalResponse]("memory.dream.proposal.reject", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/memory/embedding/test",
		OperationID: "memory.embedding.test",
		Summary:     "Probe an OpenAI-compatible Chinese/multilingual embedding endpoint",
		Tags:        []string{"memory"},
	}, wrap[MemoryEmbeddingTestRequest, MemoryEmbeddingTestResponse]("memory.embedding.test", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/memory/embedding/rebuild",
		OperationID: "memory.embedding.rebuild",
		Summary:     "Rebuild stored embeddings for all active memories using the configured model",
		Tags:        []string{"memory"},
	}, wrap[struct{}, MemoryEmbeddingRebuildResponse]("memory.embedding.rebuild", h))
}

type MemoryOverviewRequest struct {
	ProjectID string `query:"projectID"`
}

type MemoryOverviewBody struct {
	Stats   memory.Stats             `json:"stats"`
	Config  memory.Config            `json:"config"`
	Presets []memory.EmbeddingPreset `json:"presets"`
}

type MemoryOverviewResponse struct {
	Body MemoryOverviewBody
}

type MemoryConfigUpdateRequest struct {
	Body struct {
		Enabled              *bool   `json:"enabled,omitempty"`
		CoreTokenBudget      *int    `json:"coreTokenBudget,omitempty"`
		AutoRecall           *bool   `json:"autoRecall,omitempty"`
		DreamEnabled         *bool   `json:"dreamEnabled,omitempty"`
		DreamIntervalHours   *int    `json:"dreamIntervalHours,omitempty"`
		DreamMinSessions     *int    `json:"dreamMinSessions,omitempty"`
		DreamMergeMode       *string `json:"dreamMergeMode,omitempty" enum:"review,auto"`
		DreamModel           *string `json:"dreamModel,omitempty"`
		EmbeddingEnabled     *bool   `json:"embeddingEnabled,omitempty"`
		EmbeddingURL         *string `json:"embeddingURL,omitempty"`
		EmbeddingAPIKey      *string `json:"embeddingAPIKey,omitempty"`
		EmbeddingModel       *string `json:"embeddingModel,omitempty"`
		EmbeddingQueryPrefix *string `json:"embeddingQueryPrefix,omitempty"`
		EmbeddingDim         *int    `json:"embeddingDim,omitempty"`
	}
}

type MemoryItemListRequest struct {
	Scope     string `query:"scope" enum:",global,project"`
	ProjectID string `query:"projectID"`
	Tier      string `query:"tier" enum:",core,working,episodic,shadow"`
	Kind      string `query:"kind" enum:",preference,correction,fact,decision,workflow"`
	Status    string `query:"status" enum:",tentative,confirmed,conflicted,archived"`
	Query     string `query:"q"`
	Sort      string `query:"sort" enum:",weight,recent,recalled,created"`
	Limit     int    `query:"limit" minimum:"0" maximum:"500"`
	Offset    int    `query:"offset" minimum:"0"`
}

type MemoryItemListResponse struct {
	Body struct {
		Items []memory.Item `json:"items"`
	}
}

type MemoryItemCreateRequest struct {
	Body struct {
		Scope      string   `json:"scope,omitempty" enum:",global,project"`
		ProjectID  string   `json:"projectID,omitempty"`
		Tier       string   `json:"tier,omitempty" enum:",core,working,episodic"`
		Kind       string   `json:"kind,omitempty" enum:",preference,correction,fact,decision,workflow"`
		Pinned     bool     `json:"pinned,omitempty"`
		Title      string   `json:"title"`
		Content    string   `json:"content"`
		Tags       []string `json:"tags,omitempty"`
		Importance float64  `json:"importance,omitempty"`
	}
}

type MemoryItemUpdateRequest struct {
	ItemID string `path:"itemID"`
	Body   struct {
		Scope      *string   `json:"scope,omitempty" enum:"global,project"`
		ProjectID  *string   `json:"projectID,omitempty"`
		Tier       *string   `json:"tier,omitempty" enum:"core,working,episodic,shadow"`
		Kind       *string   `json:"kind,omitempty" enum:"preference,correction,fact,decision,workflow"`
		Status     *string   `json:"status,omitempty" enum:"tentative,confirmed,conflicted,archived"`
		Veracity   *string   `json:"veracity,omitempty" enum:"stated,confirmed,unknown,inferred,imported,tool,false"`
		Pinned     *bool     `json:"pinned,omitempty"`
		Title      *string   `json:"title,omitempty"`
		Content    *string   `json:"content,omitempty"`
		Tags       *[]string `json:"tags,omitempty"`
		Importance *float64  `json:"importance,omitempty"`
	}
}

type MemoryItemWeightRequest struct {
	ItemID string `path:"itemID"`
	Body   struct {
		Delta float64 `json:"delta"`
	}
}

type MemoryItemArchiveRequest struct {
	ItemID string `path:"itemID"`
	Body   struct {
		Reason        string `json:"reason,omitempty"`
		ReplacementID string `json:"replacementID,omitempty"`
	}
}

type MemoryItemIDRequest struct {
	ItemID string `path:"itemID"`
}

type MemoryItemResponse struct {
	Body memory.Item
}

type MemoryEmptyResponse struct{}

type MemoryDreamRunResponse struct {
	Body memory.Run
}

type MemoryDreamRunsRequest struct {
	Limit int `query:"limit" minimum:"0" maximum:"100"`
}

type MemoryDreamRunsResponse struct {
	Body struct {
		Runs []memory.Run `json:"runs"`
	}
}

type MemoryDreamProposalsRequest struct {
	Status string `query:"status" enum:",pending,approved,rejected"`
	Limit  int    `query:"limit" minimum:"0" maximum:"200"`
}

type MemoryDreamProposalsResponse struct {
	Body struct {
		Proposals []memory.Proposal `json:"proposals"`
	}
}

type MemoryProposalIDRequest struct {
	ProposalID string `path:"proposalID"`
}

type MemoryProposalResponse struct {
	Body memory.Proposal
}

type MemoryProposalApproveResponse struct {
	Body struct {
		Proposal memory.Proposal `json:"proposal"`
		Item     *memory.Item    `json:"item,omitempty"`
	}
}

type MemoryEmbeddingTestRequest struct {
	Body struct {
		URL         string `json:"url"`
		APIKey      string `json:"apiKey,omitempty"`
		Model       string `json:"model"`
		QueryPrefix string `json:"queryPrefix,omitempty"`
		Dim         int    `json:"dim,omitempty"`
	}
}

type MemoryEmbeddingTestResponse struct {
	Body struct {
		OK        bool   `json:"ok"`
		Dim       int    `json:"dim,omitempty"`
		LatencyMs int64  `json:"latencyMs,omitempty"`
		Error     string `json:"error,omitempty"`
	}
}

type MemoryEmbeddingRebuildResponse struct {
	Body struct {
		Updated int `json:"updated"`
	}
}
