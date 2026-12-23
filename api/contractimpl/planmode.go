package contractimpl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/core/planmode"
	"auth/internal/workspace/tooling"
	"auth/internal/workspace/tools"
	"auth/internal/workspace/tools/fs"
	plantool "auth/internal/workspace/tools/plan"
	"auth/model"
	"auth/service/session"
	"auth/utils"
)

// localRoot is where a session's `local://` names resolve.
//
// Under the OS temp root rather than the working tree: a plan is not a project
// artifact, and a workspace that suddenly grows a plan file is a workspace whose
// diff nobody asked for. The session id keeps two sessions apart.
func localRoot(sessionID string) string {
	dirName := sessionID
	if err := session.ValidateID(sessionID); err != nil {
		sum := sha256.Sum256([]byte(sessionID))
		dirName = fmt.Sprintf("invalid_%x", sum[:16])
	}
	return filepath.Join(os.TempDir(), "pinecode-local", dirName)
}

// planApproved reports whether the active branch of this session already
// approved a plan, which is what ends plan mode. Walking the active branch
// keeps rewinding or switching branches before an approval consistent.
func planApproved(db *gorm.DB, sessionID string) bool {
	entries, err := session.ListEntries(db, sessionID, "asc", 0)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.Type == planmode.EntryType {
			return true
		}
	}
	return false
}

// planProposal keeps the approved choice pending until all tool calls finish.
type planProposal struct {
	mu      sync.Mutex
	slug    string
	content string
	digest  [sha256.Size]byte
}

func (p *planProposal) propose(ctx context.Context, slug, root string, auto bool, ask tooling.AskQuestions) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.slug != "" {
		return "", errors.New("propose: a plan is already pending")
	}
	name := "local://" + slug + "-plan.md"
	path, err := fs.ResolveLocal(name, root)
	if err != nil {
		return "", err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("propose: read %s: %w", name, err)
	}
	if strings.TrimSpace(string(body)) == "" {
		return "", fmt.Errorf("propose: %s is empty", name)
	}
	if !auto {
		if ask == nil {
			return "", errors.New("propose: approval is unavailable")
		}
		answer, err := ask(ctx, []tooling.QuestionPrompt{{
			Header: "Plan approval", Question: string(body), Custom: true,
			Options: []tooling.QuestionOption{{Label: "Approve"}, {Label: "Keep planning"}},
		}})
		if err != nil {
			return "", err
		}
		if answer.Cancelled || len(answer.Answers) != 1 || len(answer.Answers[0]) != 1 || answer.Answers[0][0] != "Approve" {
			if !answer.Cancelled && len(answer.Answers) == 1 && len(answer.Answers[0]) > 0 {
				note := strings.TrimSpace(strings.Join(answer.Answers[0], "; "))
				if note != "" && note != "Keep planning" {
					return "", fmt.Errorf("propose: the reader requested changes to %s: %s", name, note)
				}
			}
			return "", fmt.Errorf("propose: the reader did not approve %s", name)
		}
	}
	p.slug = slug
	p.content = string(body)
	p.digest = sha256.Sum256(body)
	return fmt.Sprintf("Approved %s for the next turn (%d bytes). Read it before implementing.", name, len(body)), nil
}

func (p *planProposal) verify(root string) (string, error) {
	name := "local://" + p.slug + "-plan.md"
	path, err := fs.ResolveLocal(name, root)
	if err != nil {
		return "", err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("verify approved plan %s: %w", name, err)
	}
	if sha256.Sum256(body) != p.digest {
		return "", fmt.Errorf("approved plan %s changed before commit", name)
	}
	return string(body), nil
}

// planToolSurface captures the session's original tool surface before plan mode
// narrows it, and restores it verbatim once a plan is approved.
type planToolSurface struct {
	saved []piagent.AgentTool
}

func enterPlanToolSurface(full []piagent.AgentTool, env *tooling.Env) (planToolSurface, []piagent.AgentTool) {
	saved := make([]piagent.AgentTool, 0, len(full))
	planTools := make([]piagent.AgentTool, 0, len(full)+3)
	present := make(map[string]bool, len(full))
	for _, tool := range full {
		// Saved surface omits plan-mode-only `propose` so post-approval runs with
		// the normal tool set it would have had outside plan mode.
		if tool.Name() != "propose" {
			saved = append(saved, tool)
		}
		if planToolAllowed(tool.Name(), full, env) {
			planTools = append(planTools, tool)
			present[tool.Name()] = true
		}
	}
	// A restricted face (such as Team Leader, which intentionally has no workspace
	// write tools) still needs local://-confined write/edit + propose while plan
	// mode is active; CheckWritable blocks every non-local:// path, and `saved`
	// restores the original write-free leader face immediately upon approval.
	if env != nil && env.PlanMode {
		for _, extra := range []func() *tooling.Tool{fs.WriteTool, fs.EditTool, plantool.ProposeTool} {
			def := extra()
			if !present[def.Definition.Name] {
				planTools = append(planTools, &tools.Tool{Tool: def, Env: env})
				present[def.Definition.Name] = true
			}
		}
	}
	return planToolSurface{saved: saved}, planTools
}

func (s planToolSurface) restore() []piagent.AgentTool {
	return append([]piagent.AgentTool(nil), s.saved...)
}

func planToolAllowed(name string, loadout []piagent.AgentTool, env *tooling.Env) bool {
	switch name {
	case "read", "grep", "glob", "list", "write", "edit", "propose", "todowrite", "question", "skill", "webfetch", "websearch", "lsp_goto_definition", "lsp_find_references", "lsp_diagnostics":
	default:
		return false
	}
	for _, candidate := range loadout {
		if candidate.Name() == name {
			builtin, ok := candidate.(*tools.Tool)
			return ok && builtin.Env == env
		}
	}
	return false
}

func planApprovalEntry(slug string) session.Entry {
	return session.Entry{Type: planmode.EntryType, Data: planmode.Approval{Slug: slug}}
}

// planPrefix matches `/plan` typed directly in the prompt box.
func planPrefix(text string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "/plan" {
		return "", true
	}
	if strings.HasPrefix(trimmed, "/plan ") || strings.HasPrefix(trimmed, "/plan\t") {
		return strings.TrimSpace(trimmed[len("/plan"):]), true
	}
	return "", false
}

// parseModelRefString parses a "provider/model[#variant]" selector into the
// contract's model reference shape. It returns nil for an incomplete selector.
func parseModelRefString(raw string) *contract.ModelRef {
	provider, modelID, variant := splitModelRefWithVariant(raw)
	if provider == "" || modelID == "" {
		return nil
	}
	ref := contract.ModelRef{ID: modelID, ProviderID: contract.ProviderID(provider)}
	if variant != "" {
		ref.Variant = &variant
	}
	return &ref
}

// planModelRef is the configured model the Plan agent runs on.
func planModelRef() *contract.ModelRef {
	return parseModelRefString(agentConfig().PlanMode.Model)
}

func encodeModelRef(ref contract.ModelRef) (string, error) {
	encoded, err := json.Marshal(ref)
	if err != nil {
		return "", fmt.Errorf("encode model: %w", err)
	}
	return string(encoded), nil
}

// configuredDefaultModelJSON is the deployment's default chat model as the
// JSON stored on a session, empty when none is configured.
func configuredDefaultModelJSON() string {
	configured := agentConfig().Model
	if strings.TrimSpace(configured.ID) == "" || strings.TrimSpace(configured.ProviderID) == "" {
		return ""
	}
	encoded, err := encodeModelRef(contract.ModelRef{
		ID:         configured.ID,
		ProviderID: contract.ProviderID(configured.ProviderID),
		Variant:    variantPtr(configured.Variant),
	})
	if err != nil {
		return ""
	}
	return encoded
}

// switchSessionAgent persists a session's agent, snapshots the model the
// session used before entering Plan, applies the configured Plan model on
// entry, and restores the pre-plan model when moving back to Build.
func switchSessionAgent(db *gorm.DB, sessionID, agentID string) error {
	agent := strings.TrimSpace(agentID)
	if agent == "" {
		return humaBadRequest("agent id is required")
	}
	row, err := session.Get(db, sessionID)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return sessionNotFound(sessionID)
		}
		return err
	}

	wasPlan := planmode.Active(row.AgentID)
	nowPlan := planmode.Active(agent)
	updates := map[string]any{"agent": agent}
	var restored *contract.ModelRef
	modelChanged := false

	switch {
	case nowPlan && !wasPlan:
		if snapshot := strings.TrimSpace(row.Model); snapshot != "" {
			updates["pre_plan_model"] = row.Model
		} else if fallback := configuredDefaultModelJSON(); fallback != "" {
			updates["pre_plan_model"] = fallback
		}
		if ref := planModelRef(); ref != nil {
			encoded, encodeErr := encodeModelRef(*ref)
			if encodeErr != nil {
				return encodeErr
			}
			if encoded != strings.TrimSpace(row.Model) {
				updates["model"] = encoded
				updates["team"] = ""
				if team := strings.TrimSpace(row.Team); team != "" {
					updates["pre_plan_team"] = team
				}
				modelChanged = true
				restored = ref
			}
		}
	case wasPlan && !nowPlan:
		restore := strings.TrimSpace(row.PrePlanModel)
		if restore == "" {
			restore = configuredDefaultModelJSON()
		}
		updates["pre_plan_model"] = ""
		updates["pre_plan_team"] = ""
		if restore != "" && restore != strings.TrimSpace(row.Model) {
			updates["model"] = restore
			updates["team"] = strings.TrimSpace(row.PrePlanTeam)
			modelChanged = true
			var ref contract.ModelRef
			if json.Unmarshal([]byte(restore), &ref) == nil {
				restored = &ref
			}
		}
	}

	if err := db.Model(&model.SessionModel{}).Where("id = ?", sessionID).Updates(updates).Error; err != nil {
		return fmt.Errorf("store agent: %w", err)
	}
	contract.PublishTypedEvent("session.agent.selected", map[string]any{
		"sessionID": sessionID,
		"agent":     agent,
	})
	if modelChanged && restored != nil {
		contract.PublishTypedEvent("session.model.selected", map[string]any{
			"sessionID": sessionID,
			"model":     *restored,
		})
	}
	return nil
}

// recordPlanApproval closes the planning phase: the plan entry is written, the
// session returns to the Build agent, and the pre-plan model is restored.
func recordPlanApproval(db *gorm.DB, sessionID, slug string) error {
	row, err := session.Get(db, sessionID)
	if err != nil {
		return err
	}
	updates := map[string]any{
		"agent":          planmode.BuildAgentID,
		"pre_plan_model": "",
		"pre_plan_team":  "",
	}
	restore := strings.TrimSpace(row.PrePlanModel)
	if restore == "" {
		restore = configuredDefaultModelJSON()
	}
	var restored *contract.ModelRef
	if restore != "" && restore != strings.TrimSpace(row.Model) {
		updates["model"] = restore
		updates["team"] = strings.TrimSpace(row.PrePlanTeam)
		var ref contract.ModelRef
		if json.Unmarshal([]byte(restore), &ref) == nil {
			restored = &ref
		}
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := session.Append(tx, sessionID, planApprovalEntry(slug)); err != nil {
			return err
		}
		return tx.Model(&model.SessionModel{}).Where("id = ?", sessionID).Updates(updates).Error
	}); err != nil {
		return err
	}
	contract.PublishTypedEvent("session.agent.selected", map[string]any{
		"sessionID": sessionID,
		"agent":     planmode.BuildAgentID,
	})
	if restored != nil {
		contract.PublishTypedEvent("session.model.selected", map[string]any{
			"sessionID": sessionID,
			"model":     *restored,
		})
	}
	return nil
}

// planCommand toggles or inspects the session's Plan agent
// (`/plan [on|off|yolo|status]`).
func (d Deps) planCommand(db *gorm.DB, sessionID, rawArgs string) (string, error) {
	arg := strings.ToLower(strings.TrimSpace(rawArgs))
	switch arg {
	case "", "status":
		row, err := session.Get(db, sessionID)
		if err != nil {
			return "", err
		}
		agent := row.AgentID
		if agent == "" {
			agent = string(defaultAgent().ID)
		}
		pm := utils.Current().Agent.PlanMode
		if !planmode.Active(agent) {
			return "Plan mode is off. Select the Plan agent or run `/plan on`.", nil
		}
		if pm.Yolo {
			return "Plan mode is on (yolo: approved plan hands off to prewalk target).", nil
		}
		return "Plan mode is on (working tree read-only until a plan is proposed and approved).", nil
	case "on":
		if err := setPlanModeYolo(false); err != nil {
			return "", err
		}
		if err := switchSessionAgent(db, sessionID, planmode.AgentID); err != nil {
			return "", err
		}
		return "Plan mode turned on for this session.", nil
	case "off":
		if err := switchSessionAgent(db, sessionID, string(defaultAgent().ID)); err != nil {
			return "", err
		}
		return "Plan mode turned off for this session.", nil
	case "yolo":
		if err := setPlanModeYolo(true); err != nil {
			return "", err
		}
		if err := switchSessionAgent(db, sessionID, planmode.AgentID); err != nil {
			return "", err
		}
		return "Plan mode (yolo) turned on for this session.", nil
	default:
		return "", humaBadRequest("Usage: /plan [on|off|yolo|status]")
	}
}

func setPlanModeYolo(yolo bool) error {
	runtimeSettingsMu.Lock()
	staged := *utils.Current()
	if staged.Agent.PlanMode.Yolo == yolo {
		runtimeSettingsMu.Unlock()
		return nil
	}
	staged.Agent.PlanMode.Yolo = yolo
	err := utils.WriteConfig(&staged)
	runtimeSettingsMu.Unlock()
	if err != nil {
		return err
	}
	contract.PublishTypedEvent("config.updated", map[string]any{})
	return nil
}
