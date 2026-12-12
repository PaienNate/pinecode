package contractimpl

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm/clause"

	"auth/api/contract"
	"auth/internal/host/agentconfig"
	"auth/internal/security/egress"
	"auth/model"
	"auth/utils"
)

const settingsBackupVersion = 1

func (d Deps) configBackupExport(ctx context.Context) (any, error) {
	cfg := utils.Current()

	agentMap := map[string]any{}
	if raw, err := json.Marshal(cfg.Agent); err == nil {
		_ = json.Unmarshal(raw, &agentMap)
	}

	// Sanitize egress config: never export raw credential secrets.
	sanitizedEgress := cfg.Egress
	sanitizedEgress.Credentials = nil
	egressMap := map[string]any{}
	if raw, err := json.Marshal(sanitizedEgress); err == nil {
		_ = json.Unmarshal(raw, &egressMap)
	}

	promptsMap := map[string]string{}
	if db, err := d.rdb(); err == nil && db != nil {
		var rows []model.PromptOverrideModel
		if db.WithContext(ctx).Find(&rows).Error == nil {
			for _, r := range rows {
				if strings.TrimSpace(r.Source) != "" {
					promptsMap[r.Key] = r.Source
				}
			}
		}
	}

	sections := []string{"agent", "egress"}
	if len(promptsMap) > 0 {
		sections = append(sections, "prompts")
	}

	return &contract.ConfigBackupExportResponse{
		Body: contract.ConfigBackupBundle{
			Version:    settingsBackupVersion,
			ExportedAt: time.Now().UnixMilli(),
			Sections:   sections,
			Agent:      agentMap,
			Egress:     egressMap,
			Prompts:    promptsMap,
		},
	}, nil
}

func (d Deps) configBackupImport(ctx context.Context, req *contract.ConfigBackupImportRequest) (any, error) {
	bundle := req.Body.Bundle
	if bundle.Version <= 0 {
		return nil, humaBadRequest("invalid backup bundle version")
	}

	wanted := req.Body.Sections
	if len(wanted) == 0 {
		if len(bundle.Agent) > 0 {
			wanted = append(wanted, "agent")
		}
		if len(bundle.Egress) > 0 {
			wanted = append(wanted, "egress")
		}
		if len(bundle.Prompts) > 0 {
			wanted = append(wanted, "prompts")
		}
	}

	var planned []string
	var warnings []string
	for _, s := range wanted {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "agent":
			if len(bundle.Agent) > 0 {
				planned = append(planned, "agent")
			}
		case "egress":
			if len(bundle.Egress) > 0 {
				planned = append(planned, "egress")
			}
		case "prompts":
			if len(bundle.Prompts) > 0 {
				planned = append(planned, "prompts")
			}
		default:
			warnings = append(warnings, "ignored unknown section: "+s)
		}
	}

	if req.Body.DryRun {
		return &contract.ConfigBackupImportResponse{
			Body: contract.ConfigBackupImportResult{
				Applied:         false,
				PlannedSections: planned,
				AppliedSections: []string{},
				Warnings:        warnings,
			},
		}, nil
	}

	runtimeSettingsMu.Lock()
	cfg := utils.Current()
	applied := make([]string, 0, len(planned))
	configDirty := false

	if slices.Contains(planned, "agent") {
		if raw, err := json.Marshal(bundle.Agent); err == nil {
			var nextAgent agentconfig.Config
			if err := json.Unmarshal(raw, &nextAgent); err == nil {
				if vErr := nextAgent.ValidatePermissions(); vErr != nil {
					runtimeSettingsMu.Unlock()
					return nil, humaBadRequest(vErr.Error())
				}
				cfg.Agent = nextAgent
				configDirty = true
				applied = append(applied, "agent")
			} else {
				warnings = append(warnings, "failed to parse agent section: "+err.Error())
			}
		}
	}

	if slices.Contains(planned, "egress") {
		if raw, err := json.Marshal(bundle.Egress); err == nil {
			var nextEgress egress.Config
			if err := json.Unmarshal(raw, &nextEgress); err == nil {
				// Preserve existing credential secrets rather than wiping them.
				nextEgress.Credentials = cfg.Egress.Credentials
				if nextEgress.DefaultPolicy == "" {
					nextEgress.DefaultPolicy = egress.DecisionAllow
				}
				cfg.Egress = nextEgress
				configDirty = true
				applied = append(applied, "egress")
			} else {
				warnings = append(warnings, "failed to parse egress section: "+err.Error())
			}
		}
	}

	if configDirty {
		if err := utils.WriteConfig(cfg); err != nil {
			runtimeSettingsMu.Unlock()
			return nil, err
		}
		if d.Egress != nil && slices.Contains(applied, "egress") {
			d.Egress.UpdateConfig(cfg.Egress)
		}
	}
	runtimeSettingsMu.Unlock()

	if slices.Contains(planned, "prompts") {
		if db, err := d.db(); err == nil && db != nil {
			for k, v := range bundle.Prompts {
				key := strings.TrimSpace(k)
				if key == "" {
					continue
				}
				row := model.PromptOverrideModel{Key: key, Source: v}
				_ = db.WithContext(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
			}
			applied = append(applied, "prompts")
		}
	}

	return &contract.ConfigBackupImportResponse{
		Body: contract.ConfigBackupImportResult{
			Applied:         true,
			PlannedSections: planned,
			AppliedSections: applied,
			Warnings:        warnings,
		},
	}, nil
}
