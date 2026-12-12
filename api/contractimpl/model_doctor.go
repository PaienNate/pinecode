package contractimpl

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"auth/api/contract"
	"auth/internal/host/agentconfig"
	"auth/internal/host/doctor"
	"auth/internal/llm"
	"auth/service/provider"
)

var sharedDoctorStore = doctor.NewStore(filepath.Join(agentconfig.Home(), "doctor-cache.json"))

func (d Deps) doctorStore() *doctor.Store {
	if d.Doctor != nil {
		return d.Doctor
	}
	return sharedDoctorStore
}

func doctorReportDTO(rep doctor.Report) contract.ModelDoctorReport {
	checks := make([]contract.ModelDoctorCheck, 0, len(rep.Checks))
	for _, c := range rep.Checks {
		checks = append(checks, contract.ModelDoctorCheck{
			Name:         c.Name,
			OK:           c.OK,
			Skipped:      c.Skipped,
			Detail:       c.Detail,
			LatencyMS:    c.LatencyMS,
			FirstTokenMS: c.FirstTokenMS,
		})
	}
	return contract.ModelDoctorReport{
		Model:    rep.Model,
		ProbedAt: rep.ProbedAt.UTC().Format(time.RFC3339),
		AllOK:    rep.AllOK,
		Checks:   checks,
		Usage: contract.ModelDoctorUsage{
			InputTokens:  rep.Usage.InputTokens,
			OutputTokens: rep.Usage.OutputTokens,
		},
	}
}

func (d Deps) modelDoctorList() (any, error) {
	reports := d.doctorStore().List()
	out := &contract.ModelDoctorListResponse{}
	out.Body.Data = make([]contract.ModelDoctorReport, 0, len(reports))
	for _, rep := range reports {
		out.Body.Data = append(out.Body.Data, doctorReportDTO(rep))
	}
	return out, nil
}

func (d Deps) modelDoctorRun(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.ModelDoctorRunRequest)
	if !ok {
		return nil, humaBadRequest("invalid model doctor request")
	}
	ref := strings.TrimSpace(req.Body.Model)
	if ref == "" {
		return nil, humaBadRequest("model reference is required")
	}

	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}
	rows, err := provider.List(rdb)
	if err != nil {
		return nil, err
	}
	row, modelID, err := resolveTeamModel(rows, ref)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	if !row.Enabled {
		return nil, humaBadRequest("provider is disabled")
	}

	settings, _ := agentConfig().ModelSettingsFor(modelReference(row, modelID))
	// Bound probe output tokens so a chatty model stays cheap and fast.
	probeSettings := settings
	if probeSettings.MaxTokens == 0 || probeSettings.MaxTokens > 256 {
		probeSettings.MaxTokens = 256
	}
	p, err := llm.NewProvider(providerInputFromRow(row, modelID, probeSettings))
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}

	canonRef := modelReference(row, modelID)
	rep := doctor.Prober{
		Provider: p,
		Model:    canonRef,
		IsACP:    row.Type == "acp",
	}.Run(ctx)

	_ = d.doctorStore().Save(rep)

	out := &contract.ModelDoctorRunResponse{}
	out.Body.Data = doctorReportDTO(rep)
	return out, nil
}
