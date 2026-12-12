package contractimpl

import (
	"strings"

	"auth/api/contract"
	"auth/internal/host/agentconfig"
	"auth/internal/llm/models"
	"auth/model"
	"auth/service/provider"
	"auth/utils"
)

// A logical model's settings are stored under the reference the model list
// reports, "<providerID>/<modelID>": the same string the settings screen holds
// when a model is opened, so nothing has to be translated on the way through.

func catalogMultimodal(modelID string) bool {
	limits, ok := models.Lookup(modelID)
	if !ok {
		limits, _ = models.Estimate(modelID)
	}
	return limits.Multimodal
}

// modelConfigOf projects a stored entry, or an empty one that only names the
// reference, onto the wire. When the catalog already marks a model as
// multimodal, the switch reflects that default instead of showing false.
func modelConfigOf(ref string, stored agentconfig.ModelSettings, found bool, reported int, defaultMultimodal bool) contract.ModelConfig {
	params := contract.ModelParams{Model: ref}
	if found {
		allowOff := stored.AllowReasoningOff
		maxContext := int64(stored.MaxContextTokens)
		maxTokens := int64(stored.MaxTokens)
		multimodal := stored.Multimodal || defaultMultimodal
		temperature := stored.Temperature
		defaultLevel := stored.ReasoningDefault
		toolset := stored.Toolset
		params.AllowReasoningOff = &allowOff
		params.FallbackModels = append([]string(nil), stored.FallbackModels...)
		params.MaxContextTokens = &maxContext
		params.MaxTokens = &maxTokens
		params.Multimodal = &multimodal
		params.Temperature = &temperature
		params.ReasoningDefault = &defaultLevel
		params.ReasoningLevels = stored.ReasoningLevels
		params.Stream = stored.Stream
		params.Toolset = &toolset
	} else if defaultMultimodal {
		multimodal := true
		params.Multimodal = &multimodal
	}

	return contract.ModelConfig{Params: params, ReportedContextWindow: int64(reported)}
}

// modelConfigList answers with the settings of every model the picker offers,
// beside the window its provider or the built-in catalog reports.
//
// The reported window is what the editor offers to pin: the file's own value
// overrides it, so the two have to travel together for the reader to see what
// they are choosing between.
func (d Deps) modelConfigList(in any) (any, error) {
	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}

	rows, err := provider.List(rdb)
	if err != nil {
		return nil, err
	}

	agent := utils.Current().Agent
	data := make([]contract.ModelConfig, 0, len(rows))

	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		for _, entry := range provider.KeptModels(row) {
			ref := row.ID + "/" + entry.ID
			stored, found := agent.ModelSettingsFor(ref)

			data = append(data, modelConfigOf(ref, stored, found, provider.Window(row, entry.ID), catalogMultimodal(entry.ID)))
		}
	}

	out := &contract.ModelConfigListResponse{}
	out.Body = contract.ModelConfigListResponseBody{Data: data}

	return out, nil
}

// modelConfigUpdate writes one model's settings.
//
// A body that says nothing about a field keeps what the file has; a zero value
// clears it, which is how the editor un-pins a window or drops a temperature.
// An entry left entirely empty is removed rather than stored as a line of
// zeros, so the file stays something a reader can make sense of.
func (d Deps) modelConfigUpdate(in any) (any, error) {
	req, ok := in.(*contract.ModelConfigUpdateRequest)
	if !ok {
		return nil, humaBadRequest("invalid model settings")
	}

	ref := strings.TrimSpace(req.Body.Model)
	if ref == "" {
		return nil, humaBadRequest("model reference is required")
	}

	cfg := utils.Current()
	existing, _ := cfg.Agent.ModelSettingsFor(ref)

	// A field the body does not mention keeps the value the file already has, so
	// a patch that pins only the window does not wipe the rest of the entry.
	entry := existing
	entry.Model = ref
	if req.Body.MaxTokens != nil && *req.Body.MaxTokens > 0 {
		entry.MaxTokens = int(*req.Body.MaxTokens)
	} else if req.Body.MaxTokens != nil {
		entry.MaxTokens = 0
	}
	if req.Body.Temperature != nil && *req.Body.Temperature > 0 {
		entry.Temperature = *req.Body.Temperature
	} else if req.Body.Temperature != nil {
		entry.Temperature = 0
	}
	if req.Body.MaxContextTokens != nil && *req.Body.MaxContextTokens > 0 {
		entry.MaxContextTokens = int(*req.Body.MaxContextTokens)
	} else if req.Body.MaxContextTokens != nil {
		entry.MaxContextTokens = 0
	}
	if req.Body.Multimodal != nil {
		entry.Multimodal = *req.Body.Multimodal
	}
	if req.Body.Stream != nil {
		// Only the exception is stored. Streaming is the default an absent key
		// already means, so writing it down would put a line in the file that
		// says nothing; turning it off is the value worth keeping.
		if *req.Body.Stream {
			entry.Stream = nil
		} else {
			stream := false
			entry.Stream = &stream
		}
	}
	if req.Body.ReasoningLevels != nil {
		entry.ReasoningLevels = append([]string{}, req.Body.ReasoningLevels...)
	}
	if req.Body.ReasoningDefault != nil {
		entry.ReasoningDefault = strings.TrimSpace(*req.Body.ReasoningDefault)
	}
	if req.Body.AllowReasoningOff != nil {
		entry.AllowReasoningOff = *req.Body.AllowReasoningOff
	}
	if req.Body.Toolset != nil {
		entry.Toolset = strings.TrimSpace(*req.Body.Toolset)
	}
	if req.Body.FallbackModels != nil {
		seen := map[string]bool{ref: true}
		cleaned := make([]string, 0, len(req.Body.FallbackModels))
		for _, item := range req.Body.FallbackModels {
			m := strings.TrimSpace(item)
			if m == "" || seen[m] {
				continue
			}
			seen[m] = true
			cleaned = append(cleaned, m)
		}
		entry.FallbackModels = cleaned
	}

	entries := make([]agentconfig.ModelSettings, 0, len(cfg.Agent.Models)+1)
	for _, item := range cfg.Agent.Models {
		if item.Model != ref {
			entries = append(entries, item)
		}
	}
	if !emptyModelSettings(entry) {
		entries = append(entries, entry)
	}
	cfg.Agent.Models = entries

	if err := utils.WriteConfig(cfg); err != nil {
		return nil, err
	}

	// The model list carries the window these settings decide, so the pickers
	// read it again instead of showing what they cached.
	contract.PublishTypedEvent("model.updated", map[string]any{})

	return &contract.ModelConfigUpdateResponse{}, nil
}

// emptyModelSettings reports whether an entry says nothing worth storing.
func emptyModelSettings(entry agentconfig.ModelSettings) bool {
	return entry.MaxTokens == 0 &&
		entry.Temperature == 0 &&
		entry.MaxContextTokens == 0 &&
		!entry.Multimodal &&
		entry.Stream == nil &&
		entry.ReasoningLevels == nil &&
		entry.ReasoningDefault == "" &&
		!entry.AllowReasoningOff &&
		entry.Toolset == "" &&
		len(entry.FallbackModels) == 0
}

// modelWindow is the window a model is measured against: the value the reader
// pinned, else what the provider's listing or the catalog reports.
func modelWindow(row model.ProviderModel, modelID string) (int, bool) {
	settings, _ := utils.Current().Agent.ModelSettingsFor(modelReference(row, modelID))
	return effectiveWindow(settings, row, modelID)
}

func effectiveWindow(settings agentconfig.ModelSettings, row model.ProviderModel, modelID string) (tokens int, estimated bool) {
	if settings.MaxContextTokens > 0 {
		return settings.MaxContextTokens, false
	}
	if n := provider.Window(row, modelID); n > 0 {
		return n, false
	}
	if n := reportedWindow(row, modelID); n > 0 {
		return n, false
	}
	if limits, ok := models.Estimate(modelID); ok && limits.ContextWindow > 0 {
		return limits.ContextWindow, true
	}
	return defaultContextWindow, true
}
