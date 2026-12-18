package contractimpl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"log"

	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"
	"github.com/PaienNate/pineagent/redact"
	"github.com/PaienNate/pineagent/skills"

	"auth/api/contract"
	"auth/internal/core/agent"
	hookspkg "auth/internal/core/hooks"
	"auth/internal/core/instructions"
	"auth/internal/core/permission"
	"auth/internal/core/piagentcoddy"
	"auth/internal/core/planmode"
	"auth/internal/core/prewalk"
	"auth/internal/core/prompts"
	"auth/internal/llm"
	"auth/internal/llm/models"
	"auth/internal/llm/statistics"
	"auth/internal/security/shellpolicy"
	"auth/internal/workspace/hashline"
	"auth/internal/workspace/redisbox"
	bundledskills "auth/internal/workspace/skills"
	"auth/internal/workspace/sshbox"
	"auth/internal/workspace/tooling"
	"auth/internal/workspace/tools"
	"auth/internal/workspace/tools/fs"
	"auth/internal/workspace/tools/mqtttool"
	"auth/internal/workspace/tools/redistool"
	"auth/internal/workspace/tools/sshtool"
	"auth/model"
	"auth/service/provider"
	"auth/service/session"
	"auth/utils"
)

// replayLimit bounds how much history a prompt replays into the agent.
const replayLimit = 2000

func promptWithCatalog(base string, loadout []piagent.AgentTool, skillCatalog string, profile models.ModelProfile, toolset string, hasCustomBase bool) string {
	guidance := prompts.ProfileGuidance(profile, profile.EffectiveEditStyle(toolset), prewalkToolNames(loadout), hasCustomBase)
	if len(loadout) == 0 && skillCatalog == "" && guidance == "" {
		return base
	}

	var prompt strings.Builder
	prompt.WriteString(strings.TrimRight(base, "\n"))

	if guidance != "" {
		prompt.WriteString("\n\n")
		prompt.WriteString(guidance)
	}

	if skillCatalog != "" {
		prompt.WriteString("\n\n<skills>\n")
		prompt.WriteString(skillCatalog)
		prompt.WriteString("\n</skills>")
	}

	// Tools travel with their descriptions and schemas, in the reference prompt's
	// own layout, so a model reads what each tool is for before it reads the wire
	// declaration the provider carries beside it. On compact context windows the
	// full JSON schemas (already sent in the API tools field) are omitted from the
	// prompt prose to preserve working context.
	if len(loadout) > 0 {
		prompt.WriteString("\n\n# Tools\n")
		if profile.PromptTier == models.PromptTierCompact {
			for _, tool := range loadout {
				prompt.WriteString("\n- `")
				prompt.WriteString(tool.Name())
				prompt.WriteString("`")
				if summary := firstSentence(tool.Description()); summary != "" {
					prompt.WriteString(": ")
					prompt.WriteString(summary)
				}
			}
		} else {
			for _, tool := range loadout {
				prompt.WriteString("\n## ")
				prompt.WriteString(tool.Name())
				prompt.WriteString("\n\n")
				if description := strings.TrimSpace(tool.Description()); description != "" {
					prompt.WriteString(description)
					prompt.WriteString("\n\n")
				}
				prompt.WriteString("```json\n")
				prompt.WriteString(toolDeclaration(tool))
				prompt.WriteString("\n```")
			}
		}
	}

	return strings.TrimRight(prompt.String(), "\n")
}

func firstSentence(text string) string {
	s := strings.TrimSpace(text)
	if s == "" {
		return ""
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if i := strings.Index(s, ". "); i >= 0 {
		return s[:i+1]
	}
	return s
}

const (
	maxMCPInstructionsPerServer = 8 * 1024
	maxMCPInstructionsTotal     = 16 * 1024
)

// appendMCPInstructions appends handshake instructions returned by connected MCP
// servers in deterministic server-name order so prompt caching stays stable,
// capping per-server and total size to prevent context blowup.
func appendMCPInstructions(base string, instructions map[string]string) string {
	if len(instructions) == 0 {
		return base
	}
	names := make([]string, 0, len(instructions))
	for name, body := range instructions {
		if strings.TrimSpace(body) != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return base
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(strings.TrimRight(base, "\n"))
	b.WriteString("\n\n<mcp_instructions>\n")
	remaining := maxMCPInstructionsTotal
	for _, name := range names {
		if remaining <= 0 {
			b.WriteString("...[additional MCP instructions omitted]\n")
			break
		}
		body := strings.TrimSpace(instructions[name])
		capBytes := min(maxMCPInstructionsPerServer, remaining)
		if len(body) > capBytes {
			cut := tooling.SafeUTF8Prefix(body, capBytes)
			body = strings.TrimRight(body[:cut], "\r\n") + "\n...[truncated]"
		}
		b.WriteString("## ")
		b.WriteString(name)
		b.WriteByte('\n')
		b.WriteString(body)
		b.WriteString("\n\n")
		remaining -= len(body)
	}
	return strings.TrimRight(b.String(), "\n") + "\n</mcp_instructions>"
}

// toolDeclaration is the name and schema a model reads in the tool reference.
//
// The schema is passed through as it is: it is already JSON Schema, which is
// what the rest of the request carries.
func toolDeclaration(tool piagent.AgentTool) string {
	encoded, err := json.Marshal(map[string]any{
		"name":       tool.Name(),
		"parameters": tool.Parameters(),
	})
	if err != nil {
		return string(tool.Parameters())
	}

	return string(encoded)
}

// skillRoots names where a session looks for skills.
//
// The bundled set ships with the server; the shared `npx skills` directory, this
// agent's own home and the workspace's copies let a reader add their own, and a
// later root replaces an earlier skill of the same name.
func skillRoots(cwd string) []skills.Root {
	base := utils.Current().Agent.SkillRoots(cwd)
	pluginRoots := getActivePluginsManager().SkillRoots(cwd)
	if len(pluginRoots) == 0 {
		return base
	}
	// Precedence: global plugin skills -> user global skills -> project plugin
	// skills -> project local skills, so user/project edits always win by name.
	out := make([]skills.Root, 0, len(base)+len(pluginRoots))
	for _, r := range pluginRoots {
		if r.Scope != skills.ScopeProject {
			out = append(out, r)
		}
	}
	for _, r := range base {
		if r.Scope != skills.ScopeProject {
			out = append(out, r)
		}
	}
	for _, r := range pluginRoots {
		if r.Scope == skills.ScopeProject {
			out = append(out, r)
		}
	}
	for _, r := range base {
		if r.Scope == skills.ScopeProject {
			out = append(out, r)
		}
	}
	return out
}

// skillList is every skill this turn may pull in: the bundled set, everything the
// roots hold, minus the ones the user switched off.
//
// It is the same list the settings page shows, built the same way, so a skill the
// page reports as on is one the model can actually load.
func availableSkills(cwd string) []skills.Skill {
	loaded := skills.Merge(bundledskills.Bundled(), skills.LoadScoped(skillRoots(cwd)))
	disabled := skills.ReadDisabled(utils.Current().Agent.DisabledSkillsFile())

	return skills.Filter(loaded, disabled)
}

// executePrompts runs a claimed batch independently of the submitting HTTP request.
func (d Deps) executePrompts(ctx context.Context, db *gorm.DB, sessionID string, w *goalWork) error {
	modelEpoch := d.Runs.modelEpoch(sessionID)
	row, err := d.sessionAt(db, sessionID)
	if err != nil {
		return err
	}
	turnTeam, err := d.resolveTeamTurn(db, row)
	if err != nil {
		return err
	}
	providers, err := provider.List(db)
	if err != nil {
		return err
	}
	if !w.synthetic {
		d.beginAutoTask(db, row, providers)
	}
	providerRow, modelID, err := pickProviderModel(providers, row.Model)
	if err != nil {
		return humaBadRequest(err.Error())
	}

	// The model's stored settings are what carry its reasoning level and token
	// budget to the adapter; an unconfigured model keeps the backend defaults.
	modelSettings, _ := agentConfig().ModelSettingsFor(modelReference(providerRow, modelID))
	modelSettings = applySessionVariant(modelSettings, row.Model)
	streamProvider, err := llm.NewProvider(withSessionIdentity(providerInputFromRow(providerRow, modelID, modelSettings), row))
	if err != nil {
		return humaBadRequest(fmt.Sprintf("provider %s: %v", providerRow.Name, err))
	}

	// The turn may change models at a turn boundary, so the provider seam
	// resolves per reference instead of handing back this one provider for
	// every request. Seeding it with the model the prompt starts on keeps the
	// common case on the very provider built above, and makes the recorded
	// current model the starting one.
	currentModel := piagent.ModelRef{
		ID:       modelID,
		Provider: providerRow.ID,
		API:      providerRow.Type,
		BaseURL:  providerRow.BaseURL,
	}
	resolver := newModelResolver(providers, row.Model)
	resolver.setSession(row)
	resolver.setOnFallback(func(from, to string, fbErr error) {
		log.Printf("session %s model fallback: %s -> %s (%v)", sessionID, from, to, fbErr)
		contract.PublishTypedEvent("session.model.fallback", map[string]any{
			"sessionID": sessionID,
			"from":      from,
			"to":        to,
			"error":     fbErr.Error(),
		})
	})
	resolver.seed(currentModel, resolver.wrapWithFallbacks(providerRow, modelID, modelSettings, streamProvider))

	ctx, stats := statistics.Begin(ctx, d.Statistics, statistics.Event{Session: sessionID, Project: row.ProjectID, Provider: providerRow.Name, Model: modelID, Source: "workbench", Requests: 1}, func(err error) { log.Printf("record workbench statistics: %v", err) })
	defer stats.Finish()

	// The context budget this turn folds against. The model's own setting wins,
	// then the window its provider reports, then the default.
	contextWindow, _ := effectiveWindow(modelSettings, providerRow, modelID)
	if turnTeam != nil && turnTeam.Team.Leadership.Lead.ContextWindowOverride > 0 {
		contextWindow = turnTeam.Team.Leadership.Lead.ContextWindowOverride
		resolver.setWindowOverride(currentModel, contextWindow)
	}
	compactionConfig := agentConfig().Compaction
	compactionEnabled := compactionConfig.Auto == nil || *compactionConfig.Auto
	keepRecentTokens := agent.DefaultKeepRecentTokens

	// Register the cancellable run early so Stop works during pre-prompt
	// compaction, MCP flush, and setup — not only after agent.Prompt starts.
	if w.synthetic {
		owned, err := d.ownsGoal(db, sessionID, w.state)
		if err != nil || !owned {
			return err
		}
	}
	flushACPDetachedTurn(sessionID)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Bind stable session prompt_cache_key and a fresh per-turn sticky state
	// (strictly reset on every user turn) for OpenAI Responses API optimization.
	runCtx = llm.WithSessionCacheKey(runCtx, sessionID)
	runCtx = llm.WithResponsesTurnState(runCtx, llm.NewResponsesTurnState())
	run := d.Runs.begin(sessionID, nil, cancel, nil, modelEpoch)
	activeRun := run
	defer d.Runs.end(sessionID)
	executionStarted := false
	finishEarly := func(outcome string) {
		if !executionStarted {
			return
		}
		idleID := newMessageID()
		now := time.Now().UnixMilli()
		_ = session.Append(db, sessionID, session.Entry{
			ID:      idleID,
			Type:    "idle",
			Data:    idleMarkerData(outcome, ""),
			Created: now,
		})
		_ = db.Model(&model.SessionModel{}).Where("id = ?", sessionID).Updates(map[string]any{
			"time_idle": now,
			"outcome":   outcome,
		}).Error
		data := map[string]any{"sessionID": sessionID}
		if outcome == "interrupted" {
			data["reason"] = "user"
		}
		contract.PublishEvent(map[string]any{
			"type":    "session.execution." + outcome,
			"id":      "evt_" + strings.TrimPrefix(idleID, "msg_"),
			"created": now,
			"data":    data,
		})
	}
	if err := db.Model(&model.SessionModel{}).Where("id = ?", sessionID).Update("time_busy", run.started.UnixMilli()).Error; err != nil {
		return err
	}
	contract.PublishTypedEvent("session.execution.started", map[string]any{"sessionID": sessionID})
	executionStarted = true

	replayed, err := replayMessages(db, sessionID)
	if err != nil {
		return err
	}

	var (
		initial    []piagent.AgentMessage
		claimedIDs []string
	)
	if w.synthetic {
		initial, claimedIDs, err = d.goalInput(db, sessionID, w)
	} else {
		initial, claimedIDs, err = d.claimPromptsWithIDs(db, sessionID, "input")
	}
	if err != nil {
		return err
	}
	if len(initial) == 0 {
		if run.wasAborted() {
			finishEarly("interrupted")
		} else {
			finishEarly("succeeded")
		}
		return nil
	}
	var claimedIDSet map[string]bool
	firstClaimedID := ""
	if len(claimedIDs) > 0 {
		firstClaimedID = claimedIDs[0]
		claimedIDSet = make(map[string]bool, len(claimedIDs))
		for _, id := range claimedIDs {
			claimedIDSet[id] = true
		}
	}
	beforeSnapshot, beforeManifest := d.captureTurn(ctx, row.Directory, d.latestSessionManifest(sessionID))
	turnUserMsgID := latestUserEntryID(db, sessionID)
	firstUserPromptText := ""
	if !w.synthetic {
		for _, message := range initial {
			if text := titleText(message); text != "" {
				firstUserPromptText = text
				startSessionTitle(db, *row, text, d.Statistics)
				break
			}
		}
	}
	// The loadout is per turn: the session's working directory decides where a
	// relative path points, so the tools carry this session's environment.
	// The shell comes from the agent's configuration, so a reader who picks one
	// in the settings runs the commands they expect.
	syncKnownSecrets(db)
	var extraShellEnv []string
	if d.Egress != nil {
		extraShellEnv = d.Egress.ShellEnv()
	}
	cfg := agentConfig()
	shellSnapshotPath := ""
	if d.ShellSnapshots != nil {
		d.ShellSnapshots.Warm(runCtx, sessionID, cfg.Shell.Command, row.Directory)
		shellSnapshotPath = d.ShellSnapshots.Path(sessionID)
	}
	toolEnv := &tooling.Env{
		SessionID:              sessionID,
		ProjectID:              row.ProjectID,
		CWD:                    row.Directory,
		Shell:                  cfg.Shell.Command,
		OutputLineLimits:       tooling.DefaultOutputLineLimits(),
		ImageRefusal:           resolver.imageRefusal,
		Jobs:                   d.Jobs,
		ExtraShellEnv:          extraShellEnv,
		SteerNotify:            run.steerSignal,
		SearchSessions:         d.sessionSearchFunc(db, sessionID, row.ProjectID),
		ReadSession:            d.sessionReadFunc(db),
		AutoGeneratedGuard:     cfg.Guardrails.AutoGeneratedGuardEnabled(),
		AutoFormat:             cfg.Guardrails.AutoFormatEnabled(),
		BashInterceptor:        cfg.Guardrails.BashInterceptorEnabled(),
		ShellSnapshotPath:      shellSnapshotPath,
		CodeMode:               cfg.CodeMode.NormalizedMode(),
		CodeModeTimeoutSeconds: cfg.CodeMode.EffectiveTimeoutSeconds(),
		CodeModeMemoryLimitMB:  cfg.CodeMode.EffectiveMemoryLimitMB(),
	}
	if cfg.Memory.IsEnabled() && d.Memory != nil {
		toolEnv.Memory = d.Memory
	}
	if cfg.Toolbox.SSHEnabled() && d.SSH != nil {
		toolEnv.SSH = d.SSH
	}
	if cfg.Toolbox.RedisEnabled() && d.Redis != nil {
		toolEnv.Redis = d.Redis
	}
	if cfg.Toolbox.MQTTEnabled() && d.MQTT != nil {
		toolEnv.MQTT = d.MQTT
	}

	// Plan mode: a read-only phase that ends when a plan is approved. Its local
	// root is per session, so two sessions planning at once cannot overwrite each
	// other's file, and the working tree stays clean either way.
	planModeConfig := agentConfig().PlanMode
	planActive := planmode.Active(planModeConfig.Enabled, planApproved(db, sessionID))
	toolEnv.LocalDir = localRoot(sessionID)
	toolEnv.SessionDir = toolEnv.LocalDir
	// Image attachments are delivered inline on the tool result by tools.Tool.
	toolEnv.AttachImage = func(_, _ string, _ []byte) error { return nil }
	var proposal planProposal
	var yolo bool
	var handoff *prewalk.Coordinator
	toolEnv.PlanMode = planActive
	if planActive {
		if err := fs.EnsureLocalRoot(toolEnv.LocalDir); err != nil {
			return fmt.Errorf("initialize plan workspace: %w", err)
		}
		toolEnv.ProposePlan = func(ctx context.Context, slug string) (string, error) {
			return proposal.propose(ctx, slug, toolEnv.LocalDir, yolo && handoff != nil && handoff.Armed(), toolEnv.AskQuestions)
		}
	}
	if root, err := d.fileRoot(row.Directory); err == nil {
		root.Close()
		toolEnv.CanvasSession = sessionID
	}
	// The catalog is what the model sees of the skills; a body is only read when
	// it asks for one.
	//
	// A session handed to a cadre team runs as a seat: its group decides what it
	// may know. A session on a single model keeps the face and the catalog it
	// always had, which is why the team resolution happens after the defaults.

	available := availableSkills(row.Directory)
	if turnTeam != nil {
		available = skills.Only(available, turnTeam.Team.Leadership.Scope.Skills)
	}
	skillCatalog := skills.Catalog(available)
	toolEnv.LoadSkillBody = func(name string) (string, []string, bool) {
		skill, ok := skills.Find(available, name)
		if !ok {
			return "", skills.Names(available), false
		}
		return skill.Content, skills.Names(available), true
	}
	// The question tool blocks on this until the reader answers in the UI.
	toolEnv.AskQuestions = askQuestions(sessionID)
	// The turn waits a bounded moment for servers still handshaking, so a server
	// that is slow to start contributes its tools to this turn when it can, and
	// costs the turn nothing when it cannot.
	d.mcpPool().Flush(runCtx, row.Directory)
	mcpInstructions := d.mcpPool().Instructions(row.Directory)

	face := tools.Face{}
	if turnTeam != nil {
		face = turnTeam.Face
	}
	loadout := tools.Loadout(toolEnv, d.searchFace(face))
	if turnTeam != nil {
		loadout = append(loadout, delegationTool(turnTeam.Tool, toolEnv))
	}
	var savedPlanTools planToolSurface
	var pendingRestoredTools []piagent.AgentTool
	var planYoloHandoffSlug string
	if planActive {
		savedPlanTools, loadout = enterPlanToolSurface(loadout, toolEnv)
	}

	// The hand-off. Armed only for a session that can act at all and has not
	// already spent its one: a session with no action tool would collect
	// steering it cannot act on, and a session that already handed off would
	// move a second time on its next edit.
	prewalkConfig := agentConfig().Prewalk.Defaults()
	currentThinking := prewalk.NormalizeThinking(modelSettings.ReasoningDefault)
	toolNames := prewalkToolNames(loadout)
	d.applyStartupPrewalk(sessionID, providers, prewalkConfig)
	pState := d.Runs.prewalkState(sessionID)
	pState.mu.Lock()
	var manualArm *prewalk.Arm
	if pState.manualArm != nil {
		armCopy := *pState.manualArm
		manualArm = &armCopy
	}
	startupDisabled := pState.startupDisabled
	autoSuppressed := pState.autoSuppressed
	pState.mu.Unlock()

	// pendingHandoff is a fired hand-off waiting for the next turn boundary to
	// be applied. It is set at the turn it fires on and taken by the next one.
	var pendingHandoff *prewalk.Arm
	if planActive && planModeConfig.Yolo && prewalk.HasTool(toolNames, "propose") {
		target, level, err := resolvePrewalkTarget(providers, prewalkConfig.Into)
		if err != nil {
			log.Printf("plan-yolo target unavailable: %v", err)
		} else {
			yolo = true
			arm := prewalk.Arm{Target: target, Thinking: level, Source: "plan-yolo"}
			handoff = prewalk.NewWithTrigger(&arm, false, map[string]bool{"propose": true}, true)
			publishPrewalkArmed(sessionID, arm)
		}
	}
	if !planActive && handoff == nil && manualArm != nil {
		switch {
		case !prewalk.HasActionTool(toolNames):
			log.Printf("prewalk not armed: session %s has no tool that edits", sessionID)
		case prewalk.WouldBeNoop(currentModel, currentThinking, manualArm.Target, manualArm.Thinking):
			pState.mu.Lock()
			pState.manualArm = nil
			pState.mu.Unlock()
			publishPrewalkDisarmed(sessionID, *manualArm, "noop")
		default:
			armCopy := *manualArm
			handoff = prewalk.New(&armCopy, prewalk.HasGateTool(toolNames))
			publishPrewalkArmed(sessionID, armCopy)
		}
	}
	if !planActive && handoff == nil && !startupDisabled && !autoSuppressed && prewalkConfig.Arms() && !prewalkSpent(db, sessionID) {
		target, level, resolveErr := resolvePrewalkTarget(providers, prewalkConfig.Into)
		switch {
		case resolveErr != nil:
			log.Printf("prewalk not armed: %v", resolveErr)
		case !prewalk.HasActionTool(toolNames):
			log.Printf("prewalk not armed: session %s has no tool that edits", sessionID)
		case prewalk.WouldBeNoop(currentModel, currentThinking, target, level):
			publishPrewalkDisarmed(sessionID, prewalk.Arm{Target: target, Thinking: level, Source: "configured"}, "noop")
		default:
			if warning := prewalkTargetWarning(providerRow, modelID, providers, prewalkConfig.Into); warning != "" {
				log.Printf("prewalk target: %s", warning)
			}
			arm := prewalk.Arm{Target: target, Thinking: level, Source: "configured"}
			handoff = prewalk.New(&arm, prewalk.HasGateTool(toolNames))
			publishPrewalkArmed(sessionID, arm)
		}
	}

	// Auto: a judge decides per task whether this one is worth a hand-off. It runs
	// only when nothing already armed one, because a configured arm is never
	// second-guessed, and it fails open: no judge, a slow judge or an answer that
	// does not parse all leave the session exactly as it was.
	if !planActive && !w.synthetic && handoff == nil && !autoSuppressed && prewalk.HasActionTool(toolNames) && prewalkConfig.Classifies() {
		outcome := d.prepareAutoPrewalk(ctx, db, row, providers, prewalkConfig, currentModel, currentThinking, toolNames, initial, replayed)
		handoff = outcome.handoff
		if outcome.escalatedModel != nil && outcome.escalatedRow != nil && outcome.escalatedProvider != nil {
			providerRow = *outcome.escalatedRow
			modelID = outcome.escalatedModel.ID
			currentModel = *outcome.escalatedModel
			currentThinking = outcome.escalatedThink
			streamProvider = outcome.escalatedProvider
			escSettings, _ := agentConfig().ModelSettingsFor(modelReference(providerRow, modelID))
			escSettings = applyThinkingOverride(escSettings, currentThinking)
			modelSettings = escSettings
			contextWindow, _ = effectiveWindow(escSettings, providerRow, modelID)
			resolver = newModelResolver(providers, outcome.escalatedEncoded)
			resolver.setOnFallback(func(from, to string, fbErr error) {
				log.Printf("session %s model fallback: %s -> %s (%v)", sessionID, from, to, fbErr)
				contract.PublishTypedEvent("session.model.fallback", map[string]any{
					"sessionID": sessionID,
					"from":      from,
					"to":        to,
					"error":     fbErr.Error(),
				})
			})
			resolver.seed(currentModel, resolver.wrapWithFallbacks(providerRow, modelID, escSettings, streamProvider))
		}
	}

	// Three layers: the mode prompt every session gets, the seat's role block,
	// and the roster a lead reads. An ordinary session stops at the first.
	templates, err := readTemplates(db)
	if err != nil {
		return err
	}
	// The data is built once and shared by the mode template and the role block,
	// so a leader and an ordinary session read the same environment.
	templateData := prompts.TemplateData{
		CWD:      row.Directory,
		OS:       prompts.OSName(runtime.GOOS),
		Shell:    prompts.ShellName(resolvedShellPromptName(agentConfig().Shell.Command)),
		Language: prompts.LanguageLabel(preferredLanguage(ctx)),
	}
	base, err := prompts.RenderSource("agent", prompts.Source("agent", templates.Overrides), templateData)
	if err != nil {
		return err
	}
	if w.kind == "wrapup" {
		loadout = nil
	}
	_, hasCustomAgentPrompt := templates.Overrides["agent"]
	var coreMemoryBlock string
	if cfg.Memory.IsEnabled() && d.Memory != nil {
		coreMemoryBlock = d.Memory.RenderCorePrompt(runCtx, row.ProjectID)
	}
	var sshHostBlock, redisConnBlock, mqttConnBlock string
	if cfg.Toolbox.SSHEnabled() {
		sshHostBlock = sshtool.RenderHostDirectory(runCtx, d.SSH)
	}
	if cfg.Toolbox.RedisEnabled() {
		redisConnBlock = redistool.RenderConnectionDirectory(runCtx, d.Redis)
	}
	if cfg.Toolbox.MQTTEnabled() {
		mqttConnBlock = mqtttool.RenderConnectionDirectory(runCtx, d.MQTT)
	}
	renderTurnPrompt := func(activeTools []piagent.AgentTool) (string, error) {
		effectiveTools := toolsForModel(currentModel, activeTools)
		profile := models.ProfileFor(modelID).WithContextWindow(contextWindow)
		prompt := promptWithCatalog(base, effectiveTools, skillCatalog, profile, modelSettings.Toolset, hasCustomAgentPrompt)
		prompt = appendMCPInstructions(prompt, mcpInstructions)
		if coreMemoryBlock != "" {
			prompt = strings.TrimRight(prompt, "\n") + "\n\n" + coreMemoryBlock
		}
		if sshHostBlock != "" {
			prompt = strings.TrimRight(prompt, "\n") + "\n\n" + sshHostBlock
		}
		if redisConnBlock != "" {
			prompt = strings.TrimRight(prompt, "\n") + "\n\n" + redisConnBlock
		}
		if mqttConnBlock != "" {
			prompt = strings.TrimRight(prompt, "\n") + "\n\n" + mqttConnBlock
		}
		if turnTeam != nil {
			var teamErr error
			prompt, teamErr = agent.SystemPrompt(agent.SystemPromptRequest{
				Role:      agent.RoleLeader,
				Base:      prompt,
				Templates: templates,
				Data:      templateData,
				Staff:     turnTeam.Roster,
			})
			if teamErr != nil {
				return "", teamErr
			}
		}
		return prompt, nil
	}
	turnPrompt, err := renderTurnPrompt(loadout)
	if err != nil {
		return err
	}

	// Fold before the request is built once we know the final model (after any
	// auto-prewalk escalation), the rendered system prompt/tools catalog, and
	// the claimed incoming prompt so their token overhead is counted accurately.
	// Exclude the just-claimed entries from both compaction and replay so
	// agent.Prompt(runCtx, initial...) never sees duplicate copies of initial.
	if compactionEnabled && providerRow.Type != "acp" {
		if ref, prov, win, targetErr := resolver.target(); targetErr == nil && ref.API != "acp" {
			extra := agent.EstimateText(turnPrompt) + agent.EstimateMessages(initial)
			if compactBeforePromptExcludingWithJobs(runCtx, db, sessionID, prov, ref.Provider, ref.ID,
				win, agent.DefaultReserveTokens, agent.DefaultThresholdPercent, keepRecentTokens,
				claimedIDSet, firstClaimedID, d.Jobs, extra) {
				if refreshed, replayErr := replayMessagesExcluding(db, sessionID, claimedIDSet); replayErr == nil {
					replayed = refreshed
				}
			}
		}
	}

	// The turn streams to the client as it is produced: one step per assistant
	// message, with the text, reasoning and tool blocks inside it, and one log
	// entry at the end under the same id the stream used. A reload therefore
	// reads the row the stream already built instead of a second copy of it.
	turnAgent := contract.AgentID(row.AgentID)
	if turnAgent == "" {
		turnAgent = defaultAgent().ID
	}
	turn := &streamTurn{
		sessionID: sessionID,
		cwd:       row.Directory,
		agent:     turnAgent,
		model: contract.ModelRef{
			ID:         catalogModelID(providerRow.ID, modelID),
			ProviderID: contract.ProviderID(providerRow.ID),
			Variant:    variantPtr(sessionModelVariant(row.Model)),
		},
	}
	run.setActiveTurn(turn)

	// Background context this turn shows the model but never stores. One entry per
	// kind of live state; the plan comes first because it is what decides whether
	// the model is still working on the task it was given.
	instrTracker := instructions.NewTracker(row.Directory, cfg.Instructions...)
	turnReminders := []agent.ReminderProvider{
		agent.TodoReminderProvider{},
		instrTracker,
	}

	// The operator's hooks for this turn, compiled once. A turn holds the set it
	// started with, so a reload changes the next turn rather than the rules a call
	// already in flight was judged by.
	turnHookSet := turnHooks(row.Directory)

	// A Stop hook may force one more turn, and exactly one. Without the bound, a
	// hook whose condition never comes true would keep the session running until
	// the reader closed the tab; with it, the hook gets to say "not finished" once
	// and the loop then honours the model.
	stopHookContinued := false
	emptyStopRecovered := false
	pendingEmptyStopNudge := false

	// SessionStart is observational: it runs before the first tool call and its
	// answer is not consulted, which is what a deployment uses it for (recording
	// that a session began, seeding a branch note).
	if !turnHookSet.Empty() && turnHookSet.Count(hookspkg.EventSessionStart) > 0 {
		turnHookSet.Dispatch(ctx, hookspkg.EventSessionStart, hookspkg.Input{
			SessionID:  sessionID,
			ProjectDir: row.Directory,
			Source:     "startup",
		})
	}

	// Per-turn loop guard (warns after 3 identical tool calls/batches, halts at 5)
	// and optional per-session cost ceiling (agent.experimental.maxCostUSD).
	loopGuard := agent.NewLoopGuard()
	costBudget := agent.NewCostBudget(agentConfig().Experimental.MaxCostUSD, row.Cost)
	var observedMu sync.Mutex
	observedToolCalls := map[string]bool{}
	markToolObserved := func(callID string) bool {
		if callID == "" {
			return false
		}
		observedMu.Lock()
		defer observedMu.Unlock()
		if observedToolCalls[callID] {
			return true
		}
		observedToolCalls[callID] = true
		return false
	}
	// Cooldown prevents autoCompact from re-calling the summarizer on every
	// single step when a fold was refused (e.g. not_worth_folding or PreCompact hook).
	autoCompactCooldownAt := -1
	specCompactor := newSpeculativeCompactor()

	const maxAgentStepsPerTurn = 200

	// gateToolCall enforces cost budget, loop guard, plan-mode surface, operator
	// PreToolUse hooks, shell AST danger checks, and user permission approvals
	// for both direct tool calls and inner calls made inside a Codemode script.
	gateToolCall := func(ctx context.Context, callID, toolName string, rawArgs json.RawMessage, activeTools []piagent.AgentTool) piagent.BeforeToolCallResult {
		if exceeded, _, _ := costBudget.Exceeded(); exceeded {
			return piagent.BeforeToolCallResult{Block: true, Terminate: true, Reason: costBudget.BlockReason()}
		}
		if stopped, reason := loopGuard.Stopped(); stopped {
			return piagent.BeforeToolCallResult{Block: true, Terminate: true, Reason: reason}
		}
		if planActive && activeTools != nil && !planToolAllowed(toolName, activeTools, toolEnv) {
			return piagent.BeforeToolCallResult{Block: true, Reason: "This tool is unavailable while plan mode is active."}
		}
		// An operator's hook answers before the reader is asked, and its refusal
		// is final: a rule written in the deployment's config is exactly the kind
		// of thing that must not be clickable away.
		if refused, reason := refusedByHook(ctx, turnHookSet, hookspkg.EventPreToolUse,
			hookInput(ctx, sessionID, row.Directory, toolName, rawArgs)); refused {
			return piagent.BeforeToolCallResult{Block: true, Reason: reason}
		}

		// Refresh policy per call so an "Allow Always" granted mid-turn takes
		// effect immediately for subsequent matching calls in the same turn.
		policy := permissionSet(db, row.ProjectID, row.Permissions)
		action, resources, save := permissionForTool(toolName, rawArgs, row.Directory)
		meta := map[string]any{"input": objectOf(rawArgs)}
		if toolName == "shell" {
			var fields map[string]any
			if len(rawArgs) > 0 {
				_ = json.Unmarshal(rawArgs, &fields)
			}
			analysis := shellpolicy.Analyze(textField(fields, "command"))
			if analysis.Dangerous {
				// Honour explicit shell Deny rules first; otherwise force an
				// interactive Ask under "shell_dangerous" so a wildcard
				// `shell: * -> allow` rule cannot silently execute destructive
				// commands without confirmation.
				if policy.EvaluateAll("shell", analysis.Resources) == permission.Deny {
					return piagent.BeforeToolCallResult{
						Block:  true,
						Reason: "This shell command is blocked by policy: " + analysis.DangerReason,
					}
				}
				action = "shell_dangerous"
				save = nil
				meta["dangerReason"] = analysis.DangerReason
			}
		}
		if toolName == "ssh_exec" || toolName == "ssh_sftp_write" {
			var fields map[string]any
			if len(rawArgs) > 0 {
				_ = json.Unmarshal(rawArgs, &fields)
			}
			hostQuery := textField(fields, "host")
			if d.SSH != nil && hostQuery != "" {
				if host, resolveErr := d.SSH.ResolveHost(ctx, hostQuery); resolveErr == nil {
					meta["sshHost"] = host.Name
					meta["sshPolicy"] = string(host.EffectiveAIPolicy())
					switch host.EffectiveAIPolicy() {
					case sshbox.AIPolicyDeny:
						return piagent.BeforeToolCallResult{
							Block:  true,
							Reason: fmt.Sprintf("AI access is denied on SSH host %q (aiPolicy=deny).", host.Name),
						}
					case sshbox.AIPolicyReadOnly:
						if toolName == "ssh_sftp_write" {
							return piagent.BeforeToolCallResult{
								Block:  true,
								Reason: fmt.Sprintf("SSH host %q is readonly for AI; refusing SFTP write.", host.Name),
							}
						}
						if !sshtool.IsReadOnlyCommand(textField(fields, "command")) {
							return piagent.BeforeToolCallResult{
								Block:  true,
								Reason: fmt.Sprintf("SSH host %q is readonly for AI; refusing non-readonly command.", host.Name),
							}
						}
						action = "read"
					case sshbox.AIPolicyAskWrite:
						if toolName == "ssh_exec" {
							cmd := textField(fields, "command")
							analysis := shellpolicy.Analyze(cmd)
							if analysis.Dangerous {
								action = "ssh_dangerous"
								save = nil
								meta["dangerReason"] = analysis.DangerReason
							} else if sshtool.IsReadOnlyCommand(cmd) {
								action = "read"
							}
						}
					case sshbox.AIPolicyAllowAll:
						if toolName == "ssh_exec" {
							if analysis := shellpolicy.Analyze(textField(fields, "command")); analysis.Dangerous {
								action = "ssh_dangerous"
								save = nil
								meta["dangerReason"] = analysis.DangerReason
							} else {
								action = "read"
							}
						} else {
							action = "read"
						}
					}
				}
			}
		}
		if toolName == "redis_exec" {
			var fields map[string]any
			if len(rawArgs) > 0 {
				_ = json.Unmarshal(rawArgs, &fields)
			}
			connQuery := textField(fields, "connection")
			verb := textField(fields, "command")
			if d.Redis != nil && connQuery != "" {
				if conn, resolveErr := d.Redis.Resolve(ctx, connQuery); resolveErr == nil {
					meta["redisConnection"] = conn.Name
					meta["redisPolicy"] = string(conn.EffectiveAIPolicy())
					switch conn.EffectiveAIPolicy() {
					case redisbox.AIPolicyDeny:
						return piagent.BeforeToolCallResult{
							Block:  true,
							Reason: fmt.Sprintf("AI access is denied on Redis connection %q (aiPolicy=deny).", conn.Name),
						}
					case redisbox.AIPolicyReadOnly:
						if !redistool.IsReadOnlyCommand(verb) {
							return piagent.BeforeToolCallResult{
								Block:  true,
								Reason: fmt.Sprintf("Redis connection %q is readonly for AI; refusing %s.", conn.Name, strings.ToUpper(verb)),
							}
						}
						action = "read"
					case redisbox.AIPolicyAskWrite:
						if dangerous, reason := redistool.IsDangerousCommand(verb); dangerous {
							action = "redis_dangerous"
							save = nil
							meta["dangerReason"] = reason
						} else if redistool.IsReadOnlyCommand(verb) {
							action = "read"
						}
					case redisbox.AIPolicyAllowAll:
						if dangerous, reason := redistool.IsDangerousCommand(verb); dangerous {
							action = "redis_dangerous"
							save = nil
							meta["dangerReason"] = reason
						} else {
							action = "read"
						}
					}
				}
			}
		}
		decision := permissions.Ask(ctx, permission.Request{
			SessionID: sessionID,
			Action:    action,
			Resources: resources,
			Save:      save,
			Metadata:  meta,
			Source: &permission.Source{
				Type:      "tool",
				MessageID: turn.messageID(),
				ID:        callID,
			},
		}, policy, unattendedTurn())
		if decision == permission.Reject {
			return piagent.BeforeToolCallResult{
				Block:  true,
				Reason: "The reader declined this call. Do not repeat it; ask what to do instead.",
			}
		}
		return piagent.BeforeToolCallResult{}
	}

	toolEnv.BeforeInnerToolCall = func(ctx context.Context, callID, toolName string, rawArgs []byte) error {
		res := gateToolCall(ctx, callID, toolName, json.RawMessage(rawArgs), nil)
		if res.Block {
			if strings.TrimSpace(res.Reason) != "" {
				return errors.New(res.Reason)
			}
			return errors.New("tool call blocked by policy")
		}
		return nil
	}

	var appendErrors []error
	agent := piagent.NewAgent(piagent.AgentOptions{
		// Only steering prompts enter an active turn; queued follow-ups wait for
		// the next drivePrompts cycle so they pick up fresh model/agent/plan/MCP
		// state and get their own idle boundary.
		SteeringSource: func() ([]piagent.AgentMessage, error) { return d.claimPrompts(db, sessionID, "steer") },
		SessionID:      sessionID,
		MaxSteps:       maxAgentStepsPerTurn,
		// Tool failures come back as error results, so a bad call is something the
		// model can read and correct rather than a turn that dies.
		Validate: tools.Validator{},
		// Superseded tool results are rewritten only once context pressure rises
		// past 55% of the window so ordinary turns keep their prompt-cache prefix
		// intact; stale tool images are always evicted past the 2 newest so base64
		// payloads cannot accumulate into HTTP 413 errors. Ephemeral reminders and
		// mode prompts travel as ephemeral user messages so providers place cache
		// breakpoints before them instead of hoisting them into system instructions.
		TransformContext: func(messages []piagent.AgentMessage) ([]piagent.AgentMessage, error) {
			messages = agent.EvictStaleImages(messages, 2)
			_, _, win, _ := resolver.target()
			if win <= 0 {
				win = contextWindow
			}
			if win > 0 && agent.ContextTokens(messages) >= win*55/100 {
				messages = agent.EvictSupersededReads(messages)
				messages = agent.EvictResults(messages, evictionOptions())
				if agent.ContextTokens(messages) >= win*70/100 {
					messages = agent.ProgressiveShake(messages, win*68/100, 4)
				}
			}
			messages = agent.InjectReminders(messages, turnReminders)
			if !planActive {
				if planYoloHandoffSlug != "" {
					slug := planYoloHandoffSlug
					planYoloHandoffSlug = ""
					messages = append(messages, piagent.UserMessage{
						Content:   piagent.UserText(agent.WrapSystemReminder(planmode.YoloHandoffPrompt(slug))),
						Ephemeral: true,
					})
				}
				messages = injectPrewalkSteering(messages, handoff)
			}
			if planActive {
				messages = append(messages, piagent.UserMessage{
					Content:   piagent.UserText(agent.WrapSystemReminder(planmode.Prompt)),
					Ephemeral: true,
				})
			}
			return messages, nil
		},
		// Between turns is where the context has just grown by a whole response
		// and its tool results, so that is where the threshold is checked. A fold
		// that cannot run never fails the turn.
		PrepareNextTurn: func(ctx context.Context, turnCtx piagent.AgentTurnContext) (*piagent.AgentLoopTurnUpdate, error) {
			// The hand-off moves the session here, because a turn boundary is the
			// only place it can: the turn's writes have landed and the next request
			// has not been built yet.
			update := takePrewalkUpdate(&pendingHandoff)
			if update != nil && update.Model != nil {
				var variant *string
				if update.ThinkingLevel != nil {
					variant = variantPtr(*update.ThinkingLevel)
				}
				turn.setModel(contract.ModelRef{
					ID:         catalogModelID(update.Model.Provider, update.Model.ID),
					ProviderID: contract.ProviderID(update.Model.Provider),
					Variant:    variant,
				})
			}
			if len(pendingRestoredTools) > 0 {
				restored := pendingRestoredTools
				pendingRestoredTools = nil
				if update == nil {
					update = &piagent.AgentLoopTurnUpdate{}
				}
				ctxCopy := turnCtx.Context
				ctxCopy.Tools = restored
				if refreshedPrompt, promptErr := renderTurnPrompt(restored); promptErr == nil && len(ctxCopy.Messages) > 0 {
					if sys, ok := ctxCopy.Messages[0].(piagent.SystemMessage); ok {
						msgsCopy := append([]piagent.AgentMessage(nil), ctxCopy.Messages...)
						sys.Content = refreshedPrompt
						msgsCopy[0] = sys
						ctxCopy.Messages = msgsCopy
					}
				}
				update.Context = &ctxCopy
			}

			if pendingEmptyStopNudge {
				pendingEmptyStopNudge = false
				if update == nil {
					update = &piagent.AgentLoopTurnUpdate{}
				}
				update.Messages = append(update.Messages, piagent.UserMessage{
					Content:   piagent.UserText(agent.WrapSystemReminder("Your previous response stopped with no visible output or tool calls. Continue and provide a concise answer or execute the next required step.")),
					Ephemeral: true,
				})
			}

			if !compactionEnabled {
				return update, nil
			}

			// The turn's model, not the prompt's: a hand-off at the previous turn
			// boundary moved both the endpoint and the window this measures against.
			ref, provider, window, err := resolver.target()
			if err != nil {
				return nil, err
			}
			if ref.API == "acp" {
				return update, nil
			}

			if autoCompactCooldownAt >= 0 && len(turnCtx.Context.Messages) < autoCompactCooldownAt+4 {
				return update, nil
			}
			compacted, err := autoCompactWithExtras(
				ctx, db, sessionID, provider, ref.Provider, ref.ID,
				window,
				agent.DefaultReserveTokens,
				agent.DefaultThresholdPercent,
				keepRecentTokens,
				turnCtx,
				d.Jobs,
				specCompactor,
			)
			if err != nil {
				return nil, err
			}
			if compacted == nil && agent.ShouldCompact(agent.ContextTokens(turnCtx.Context.Messages), window, agent.DefaultReserveTokens, agent.DefaultThresholdPercent) {
				autoCompactCooldownAt = len(turnCtx.Context.Messages)
			} else if compacted != nil {
				autoCompactCooldownAt = -1
			}
			return mergeTurnUpdates(update, compacted), nil
		},
		// A provider that refused the request as too large gets one fold and one
		// retry. The tail is kept when it fits, so the exchange being answered
		// survives the recovery.
		RecoverOverflow: func(ctx context.Context, turn piagent.AgentTurnContext) (*piagent.AgentLoopTurnUpdate, error) {
			ref, provider, window, err := resolver.target()
			if err != nil {
				return nil, err
			}
			if ref.API == "acp" {
				return nil, errors.New("acp agents manage their own context and cannot run external overflow compaction")
			}

			fold, err := runCompaction(ctx, db, sessionID, provider, compactionSettings{
				keepRecentTokens: keepRecentTokens,
				contextWindow:    window,
				force:            true,
				model:            ref.ID,
				providerID:       ref.Provider,
				jobs:             d.Jobs,
			})
			if err != nil {
				return nil, err
			}
			if fold.EntryID == "" {
				return nil, errors.New("overflow compaction produced no fold")
			}

			messages, err := replayMessages(db, sessionID)
			if err != nil {
				return nil, err
			}
			messages = preserveLeadingSystemPrompt(turn.Context.Messages, messages)

			return &piagent.AgentLoopTurnUpdate{
				Context: &piagent.AgentContext{Messages: messages, Tools: turn.Context.Tools},
			}, nil
		},
		// Every call passes the reader once. Allowed actions run, denied ones come
		// back to the model as a refusal, and the rest wait for an answer.
		BeforeToolCall: func(ctx context.Context, call piagent.BeforeToolCallContext) (piagent.BeforeToolCallResult, error) {
			return gateToolCall(ctx, call.ToolCall.ID, call.ToolCall.Name, call.Args, call.Context.Tools), nil
		},
		// After a call an operator may add a note beside its result: a hook that
		// reformatted the file, the branch being worked on, what an audit found. It
		// rides on the result rather than arriving as its own message, so a hook can
		// never change the shape of the transcript a provider has to accept.
		AfterToolCall: func(ctx context.Context, call piagent.AfterToolCallContext) (piagent.AfterToolCallResult, error) {
			resultContent := call.Result.Content
			resultDetails := call.Result.Details
			modified := false

			// Scrub known runtime secrets and secret-shaped tokens from tool
			// outputs before they enter the transcript, SSE stream, or LLM context.
			if redactedContent, changed := redactContentList(resultContent); changed {
				resultContent = redactedContent
				modified = true
			}
			if len(resultDetails) > 0 {
				var decoded any
				if json.Unmarshal(resultDetails, &decoded) == nil {
					if redacted := redact.Default().RedactValue(decoded); redacted != nil {
						if enc, err := json.Marshal(redacted); err == nil && !bytes.Equal(enc, resultDetails) {
							resultDetails = enc
							modified = true
						}
					}
				}
			}

			// Feed completed tool result into the loop guard so repeated identical
			// tool calls get an inline course-correction note at 3x and trip at 5x.
			if encodedRes, encErr := json.Marshal(call.Result.Content); encErr == nil {
				markToolObserved(call.ToolCall.ID)
				if reps, warn, _ := loopGuard.ObserveCall(call.ToolCall.Name, call.Args, string(encodedRes)); warn {
					resultContent = append(append(piagent.ContentList(nil), resultContent...), piagent.TextContent{
						Text: loopGuard.WarningNote(reps),
					})
					modified = true
				}
			}

			if instrTracker != nil {
				instrTracker.ObserveToolArgs(call.ToolCall.Name, call.Args)
			}
			if !turnHookSet.Empty() {
				in := hookInput(ctx, sessionID, row.Directory, call.ToolCall.Name, call.Args)
				if encoded, err := json.Marshal(call.Result); err == nil {
					in.ToolResponse = encoded
				}
				decision := turnHookSet.Dispatch(ctx, hookspkg.EventPostToolUse, in)
				if strings.TrimSpace(decision.AdditionalContext) != "" {
					return addHookContext(piagent.AfterToolCallResult{Content: resultContent, Details: resultDetails}, decision.AdditionalContext), nil
				}
			}

			if modified {
				return piagent.AfterToolCallResult{Content: resultContent, Details: resultDetails}, nil
			}
			return piagent.AfterToolCallResult{}, nil
		},
		// Stop runs when the turn is about to end. A hook that refuses forces one
		// more turn, which is how a deployment says "the tree is dirty, keep going"
		// without editing the agent. It is allowed to do that once per turn: a hook
		// whose condition never clears would otherwise keep the session running
		// until the reader closed the tab.
		FinishTurn: func(ctx context.Context, turn piagent.AgentTurnContext) (*piagent.AgentTurnDecision, error) {
			// The hand-off is recorded here rather than when it is applied: the loop
			// may end on this very turn, and a session whose row still named the
			// planning model would snap back on the next prompt. Observing before
			// the Stop hook keeps a hook that forces another turn from costing the
			// hand-off its trigger.
			if len(appendErrors) == 0 && ctx.Err() == nil {
				var approvedContent string
				if planActive && proposal.slug != "" {
					verifiedContent, err := proposal.verify(toolEnv.LocalDir)
					if err != nil {
						return nil, err
					}
					approvedContent = verifiedContent
				}
				if handoff != nil && activeRun != nil {
					if err := activeRun.finishPrewalk(turn.ToolResults, func(arm prewalk.Arm) error {
						if planActive && yolo && proposal.slug != "" {
							return recordPrewalkHandoffArm(db, sessionID, arm, planApprovalEntry(proposal.slug))
						}
						return recordPrewalkHandoffArm(db, sessionID, arm)
					}, func(arm prewalk.Arm) {
						d.recordFiredPrewalk(sessionID, arm, prewalkModelSpec{Model: currentModel, Thinking: currentThinking})
						resolver.setCurrentTarget(arm.Target, arm.Thinking)
						pendingHandoff = &arm
					}); err != nil {
						return nil, fmt.Errorf("persist prewalk handoff: %w", err)
					}
				}
				if planActive && proposal.slug != "" {
					if !yolo || pendingHandoff == nil {
						if err := session.Append(db, sessionID, planApprovalEntry(proposal.slug)); err != nil {
							return nil, fmt.Errorf("persist plan approval: %w", err)
						}
					}
					if savedPath, saveErr := planmode.AutosaveApprovedPlan(planModeConfig.Autosave, planModeConfig.AutosaveDir, row.Directory, proposal.slug, approvedContent); saveErr != nil {
						log.Printf("plan autosave failed: %v", saveErr)
					} else if savedPath != "" {
						log.Printf("plan autosaved to %s", savedPath)
					}
					if yolo && pendingHandoff != nil {
						planYoloHandoffSlug = proposal.slug
					}
					planActive = false
					toolEnv.PlanMode = false
					toolEnv.ProposePlan = nil
					restored := savedPlanTools.restore()
					pendingRestoredTools = restored
					if activeRun != nil && activeRun.agent != nil {
						activeRun.agent.SetTools(restored)
					}
					return &piagent.AgentTurnDecision{End: false}, nil
				}
			}

			// Unexpected empty-stop recovery: if the model ended cleanly with zero
			// visible text and zero tool calls (transient empty completion), issue
			// at most one gentle continuation nudge before accepting stop.
			if !emptyStopRecovered && ctx.Err() == nil && len(turn.ToolResults) == 0 {
				if asst, ok := turn.Message.(piagent.AssistantMessage); ok && asst.StopReason == piagent.StopStop {
					hasVisibleText := false
					for _, blk := range asst.Content {
						if tc, ok := blk.(piagent.TextContent); ok && strings.TrimSpace(tc.Text) != "" {
							hasVisibleText = true
							break
						}
					}
					if !hasVisibleText && len(asst.ToolCalls()) == 0 {
						emptyStopRecovered = true
						pendingEmptyStopNudge = true
						return &piagent.AgentTurnDecision{End: false}, nil
					}
				}
			}

			if turnHookSet.Empty() || stopHookContinued ||
				turnHookSet.Count(hookspkg.EventStop) == 0 {
				return nil, nil
			}

			decision := turnHookSet.Dispatch(ctx, hookspkg.EventStop, hookspkg.Input{
				SessionID:  sessionID,
				ProjectDir: row.Directory,
				Reason:     "turn_end",
			})
			if decision.Allowed() {
				return nil, nil
			}

			stopHookContinued = true
			contract.PublishTypedEvent("session.hook.stop", map[string]any{
				"sessionID": sessionID,
				"reason":    decision.Reason,
			})

			return &piagent.AgentTurnDecision{End: false}, nil
		},
		// The adapter resolves the provider from the reference it is handed, so a
		// model change at a turn boundary moves the endpoint with it instead of
		// only renaming the model on the wire. Wrap with llm.Conversation so ACP
		// providers bind this PineCode session, resume persisted ACP sessions,
		// and forward permissions, elicitations, titles, usage, and HTTP MCPs.
		StreamFn: wrapACPStreamFn(piagentcoddy.NewStreamFn(resolver.Resolve), func() llm.Conversation {
			mode := "agent"
			if planActive {
				mode = "plan"
			}
			resumeID, resumeDigest, resumeExternal := loadACPSessionBinding(db, sessionID, providerRow.ID, row.Directory)
			forkID, forkDigest := loadACPForkSource(db, sessionID, providerRow.ID, row.Directory)
			fallbackTitle := fallbackTitleFromText(firstUserPromptText)
			return llm.Conversation{
				SessionID:             sessionID,
				CWD:                   row.Directory,
				Mode:                  mode,
				ACPMode:               loadSessionACPMode(db, sessionID),
				ACPConfig:             loadSessionACPConfig(db, sessionID),
				PermissionMode:        readPermissionMode(),
				ResumeSessionID:       resumeID,
				ResumeAfterDigest:     resumeDigest,
				ResumeExternal:        resumeExternal,
				ForkFromSessionID:     forkID,
				ForkAfterDigest:       forkDigest,
				MCPServers:            acpMCPServersWithBuiltins(d.mcpPool(), row.Directory, d.MemoryMCP, d.SSHMCP, d.RedisMCP, d.MQTTMCP, row.ProjectID),
				MCPBridge:             acpMCPBridge(d.mcpPool(), row.Directory),
				AdditionalDirectories: acpAdditionalDirectories(db, row, d.Directory),
				SystemPromptAppend:    acpSystemPromptAppend(ctx, db, sessionID, d.Memory, d.SSH, d.Redis, d.MQTT, row.ProjectID),
				SteerWake:             run.steerCh,
				ClaimSteer: func() ([]llm.Message, error) {
					claimed, cerr := d.claimPrompts(db, sessionID, "steer")
					if cerr != nil || len(claimed) == 0 {
						return nil, cerr
					}
					piMsgs := make([]piagent.Message, 0, len(claimed))
					for _, m := range claimed {
						if pm, ok := m.(piagent.Message); ok {
							piMsgs = append(piMsgs, pm)
						}
					}
					return piagentcoddy.ToLLMMessagesForACP(piMsgs)
				},
				AskPermission: func(pctx context.Context, req llm.PermissionRequest) (llm.PermissionAnswer, error) {
					return askACPPermission(pctx, sessionID, turn.messageID, func() permission.Policy {
						return acpEffectivePolicy(db, row.ProjectID, row.Permissions)
					}, unattendedTurn(), req)
				},
				AskElicitation: func(ectx context.Context, req llm.ElicitationRequest) (llm.ElicitationAnswer, error) {
					return askACPElicitation(ectx, sessionID, unattendedTurn(), req)
				},
				OnSessionBound: func(acpSessionID, lastDigest string) {
					saveACPSessionBinding(db, sessionID, providerRow.ID, row.Directory, acpSessionID, lastDigest)
				},
				OnModeChanged: func(modeID string) {
					saveSessionACPMode(db, sessionID, modeID)
				},
				OnTitle: func(title string) {
					applyACPSessionTitle(db, sessionID, title, fallbackTitle)
				},
				OnContextUsage: func(used, size int) {
					recordACPContextUsage(db, sessionID, providerRow.ID, modelID, used, size)
				},
				OnNotice: func(notice llm.ACPNotice) {
					publishACPNotice(sessionID, notice)
				},
				OnSubagent: func(ev llm.ACPSubagentUpdate) {
					publishACPSubagent(sessionID, ev)
				},
				OnStateChange: func(ev llm.ACPStateUpdate) {
					publishACPState(sessionID, ev)
				},
				OnDetachedEvent: func(ev llm.ACPDetachedEvent) {
					d.handleACPDetachedEvent(db, sessionID, row.Directory, providerRow.ID, modelID, turnAgent, turn.currentModel(), fallbackTitle, ev)
				},
			}
		}),
		InitialState: &piagent.AgentInitialState{
			SystemPrompt: turnPrompt,
			Model:        currentModel,
			Tools:        toolsForModel(currentModel, loadout),
			Messages:     replayed,
		},
	})

	agent.Subscribe(func(_ context.Context, event piagent.AgentEvent) error {
		switch event.Type {
		case piagent.EventTurnStart:
			loopGuard.StartTurn()
			return nil
		case piagent.EventTurnEnd:
			loopGuard.EndTurn()
			turn.end(event.Message)
			return nil
		case piagent.EventMessageStart:
			if _, ok := assistantOf(event.Message); !ok {
				return nil
			}
			turn.start()
			return nil

		case piagent.EventMessageUpdate:
			if event.AssistantMessageEvent != nil {
				turn.stream(*event.AssistantMessageEvent)
			}
			return nil

		case piagent.EventToolExecutionUpdate:
			details := toolResultDetails(event.PartialResult)
			turn.recordToolProgress(event.ToolCallID, details)
			contract.PublishTypedEvent("session.tool.progress", map[string]any{
				"sessionID":          sessionID,
				"assistantMessageID": turn.messageID(),
				"id":                 event.ToolCallID,
				"metadata":           details,
			})
			return nil

		case piagent.EventToolExecutionEnd:
			// Also observe calls that skipped AfterToolCall (unknown tool,
			// schema validation error, BeforeToolCall block, StopLength, Execute err)
			// so repeating a failing/blocked call cannot bypass LoopGuard.
			if !markToolObserved(event.ToolCallID) {
				loopGuard.ObserveCall(event.ToolName, event.Args, string(event.Result))
			}
			if !event.IsError {
				w.tools++
			}
			details := toolResultDetails(event.Result)
			msgID := turn.messageID()
			// The tool's own content is the answer the reader wants, so a failed
			// execution still publishes what it produced alongside the error.
			if event.IsError {
				errMsg := toolErrorMessage(event.Result)
				errType := "tool.execution"
				if (activeRun != nil && activeRun.wasAborted()) || isAbortedToolError(errMsg, jsonValues(details)) {
					errType = "aborted"
				}
				turn.recordToolResult(event.ToolCallID, true, errType, errMsg, details, nil)
				contract.PublishTypedEvent("session.tool.failed", map[string]any{
					"sessionID":          sessionID,
					"assistantMessageID": msgID,
					"id":                 event.ToolCallID,
					"error":              map[string]any{"type": errType, "message": errMsg},
					"metadata":           details,
					"executed":           true,
				})
				return nil
			}
			toolContent := toolContentOf(event.Result)
			turn.recordToolResult(event.ToolCallID, false, "", "", details, toolContent)
			contract.PublishTypedEvent("session.tool.success", map[string]any{
				"sessionID":          sessionID,
				"assistantMessageID": msgID,
				"id":                 event.ToolCallID,
				"metadata":           details,
				"content":            toolContent,
				"executed":           true,
			})
			publishToolFilesystemChange(row.Directory, event.ToolName, event.Args)
			return nil

		case piagent.EventMessageEnd:
			// The prompt row was written above, under the id the composer knows.
			if event.Message == nil || event.Message.Role() == "user" {
				return nil
			}

			// A stream the reader stopped leaves behind the placeholder pi opened
			// for it. It carries no content; the abort record the agent writes in
			// its place is the row this turn should keep.
			if emptyPending(event.Message) {
				return nil
			}

			encoded, err := piagent.EncodeAgentMessage(event.Message)
			if err != nil {
				appendErrors = append(appendErrors, err)
				return err
			}

			stopped := false
			if active := d.Runs.active(sessionID); active != nil {
				stopped = active.wasAborted()
			}

			entryID := ""
			payload := encoded
			a, assistant := assistantOf(event.Message)
			if assistant {
				turn.closeOpenAgentTools(stopped)
				turn.finishStream()
				entryID = turn.messageID()
				payload = turn.stamped(finishedPayload(encoded, stopped), stepCostUSD(a.Model, a.Usage))
			}
			if w.state != nil {
				var tagged map[string]json.RawMessage
				if err := json.Unmarshal(payload, &tagged); err != nil {
					return err
				}
				tagged["goal"], err = json.Marshal(w.state.ID)
				if err != nil {
					return err
				}
				payload, err = json.Marshal(tagged)
				if err != nil {
					return err
				}
			}
			entry := session.Entry{
				// The entry carries the id the stream used, so a transcript read
				// after the turn returns the row the client already built.
				ID:      entryID,
				Type:    "message",
				Data:    payload,
				Created: time.Now().UnixMilli(),
			}
			var usage int64
			if assistant && w.state != nil {
				usage = int64(a.Usage.Input) + int64(a.Usage.Output)
			}
			if usage > 0 {
				err = d.appendGoalWork(db, sessionID, entry, w.state.ID, usage)
			} else {
				err = session.Append(db, sessionID, entry)
			}
			if err != nil {
				appendErrors = append(appendErrors, err)
				return err
			}
			if assistant {
				turn.markAppended()
				costBudget.Add(stepCostUSD(a.Model, a.Usage))
				recordSessionUsage(db, sessionID, a.Model, a.Usage)
			}

			contract.PublishTypedEvent("message.updated", map[string]any{
				"sessionID": sessionID,
				"role":      event.Message.Role(),
			})
			return nil
		default:
			// Events the turn does not track.
		}
		return nil
	})

	// Attach the constructed agent and prewalk coordinator to the already
	// registered run before dispatching the prompt.
	d.Runs.attach(sessionID, run, agent, handoff, modelEpoch)

	runErr := agent.Prompt(runCtx, initial...)

	// pi reports the outcome through the agent's state, not the return value:
	// PromptText swallows the run error and records it on the last message. A
	// Stop and a provider failure therefore look alike there, and only the
	// registry can tell them apart — it is the only place that knows a reader
	// pressed Stop.
	aborted := run.wasAborted()

	if len(appendErrors) > 0 {
		return fmt.Errorf("persist turn: %w", appendErrors[0])
	}
	if !aborted && runErr != nil {
		return runErr
	}
	// The turn closes with a stored idle marker. It is what tells a reader where
	// one turn ends and the next begins, so a turn's duration and token rate are
	// measured from its own prompt instead of drifting back to the first one in
	// the conversation. Idle entries are not replayed into the agent.
	idleOutcome := "succeeded"
	idleFailure := ""
	// A Stop that landed before the provider finished a message leaves the row
	// the client built from session.step.started with nothing behind it. Storing
	// the abort under that same id is what keeps the reader's row — and the
	// knowledge that they stopped it — after a reload.
	if aborted && !turn.isAppended() && turn.messageID() != "" {
		turn.closeOpenAgentTools(true)
		turnModel := turn.currentModel()
		if encoded, encodeErr := piagent.EncodeAgentMessage(piagent.AssistantMessage{
			Content:      piagent.ContentList{},
			Model:        turnModel.ID,
			Provider:     string(turnModel.ProviderID),
			StopReason:   piagent.StopAborted,
			ErrorMessage: "Step interrupted",
			Timestamp:    time.Now().UnixMilli(),
		}); encodeErr == nil {
			if err := session.Append(db, sessionID, session.Entry{
				ID:      turn.messageID(),
				Type:    "message",
				Data:    turn.stamped(finishedPayload(encoded, true), 0),
				Created: time.Now().UnixMilli(),
			}); err != nil {
				appendErrors = append(appendErrors, err)
			} else {
				turn.markAppended()
			}
		}
	}

	switch {
	case aborted:
		// Without its own outcome the client measures the interrupted turn as a
		// successful one, and its duration runs on to the next prompt.
		idleOutcome = "interrupted"
	case agent.State().ErrorMessage != "":
		idleOutcome = "failed"
		idleFailure = agent.State().ErrorMessage
	}
	if len(appendErrors) > 0 {
		return appendErrors[0]
	}
	id := newMessageID()
	created := time.Now().UnixMilli()
	var afterSnapshot []byte
	var changedFiles []string
	if beforeSnapshot != nil {
		afterSnapshot, _ = d.captureTurn(context.WithoutCancel(ctx), row.Directory, beforeManifest)
		changedFiles = changedFilesFromCaptures(beforeSnapshot, afterSnapshot)
	}
	idleData := idleMarkerData(idleOutcome, idleFailure)
	if len(changedFiles) > 0 {
		idleData["files"] = changedFiles
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := session.Append(tx, sessionID, session.Entry{ID: id, Type: "idle", Data: idleData, Created: created}); err != nil {
			return err
		}
		if afterSnapshot != nil {
			if err := tx.Create(&model.TurnSnapshot{
				IdleID:        id,
				SessionID:     sessionID,
				UserMessageID: turnUserMsgID,
				Directory:     row.Directory,
				Before:        beforeSnapshot,
				After:         afterSnapshot,
			}).Error; err != nil {
				return fmt.Errorf("persist turn snapshot: %w", err)
			}
		}
		return tx.Model(&model.SessionModel{}).Where("id = ?", sessionID).Updates(map[string]any{
			"time_idle": created,
			"outcome":   idleOutcome,
		}).Error
	}); err != nil {
		return fmt.Errorf("persist idle marker: %w", err)
	}
	data := map[string]any{"sessionID": sessionID}
	if aborted {
		data["reason"] = "user"
	}
	if idleFailure != "" {
		data = failureEvent(sessionID, idleFailure)
	}
	contract.PublishEvent(map[string]any{"type": "session.execution." + idleOutcome, "id": "evt_" + strings.TrimPrefix(id, "msg_"), "created": created, "data": data})
	w.outcome, w.failure = idleOutcome, idleFailure
	return nil
}

// admittedPrompt is the answer to a prompt a running turn took over.
//
// The reader's message is accepted, not answered: the turn it joined produces
// the answer and streams it like any other. Returning the admitted item is what
// lets the composer reconcile its optimistic row with the server's.
func admittedPrompt(userID, sessionID string, delivery contract.SessionInboxDelivery, text string, created int64) *contract.SessionPromptResponse {
	out := &contract.SessionPromptResponse{}
	out.Body.Data = contract.SessionInboxUser{
		ID:        contract.SessionMessageID(userID),
		Type:      "user",
		SessionID: contract.SessionID(sessionID),
		Delivery:  delivery,
		Payload:   contract.SessionInboxUserPayload{Text: text},
		Time:      contract.SessionInboxUserTime{Created: float64(created)},
	}
	return out
}

// pickProviderModel chooses the provider row and model a turn runs on.
//
// The order is the session's own choice, then the row's default model, then the
// first model the user kept. It fails loudly rather than guessing a model the
// provider may not serve.
func pickProviderModel(rows []model.ProviderModel, sessionModel string) (model.ProviderModel, string, error) {
	// The contract stores the model as {id, providerID}; the composer talks about
	// a modelID. Both spellings are accepted so a row written by either works.
	var selected struct {
		ProviderID string `json:"providerID"`
		ModelID    string `json:"modelID"`
		ID         string `json:"id"`
	}
	if strings.TrimSpace(sessionModel) != "" {
		_ = json.Unmarshal([]byte(sessionModel), &selected)
	}

	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		if selected.ProviderID != "" && row.ID != selected.ProviderID {
			continue
		}

		modelID := selected.ModelID
		if modelID == "" {
			modelID = selected.ID
		}
		// The picker and the stored row may spell the model as
		// "providerID/modelID"; the provider wants the bare name.
		modelID = strings.TrimPrefix(modelID, row.ID+"/")
		if modelID == "" {
			modelID = row.DefaultModel
		}
		if modelID == "" {
			if kept := provider.KeptModels(row); len(kept) > 0 {
				modelID = kept[0].ID
			}
		}
		if modelID == "" {
			continue
		}
		return row, modelID, nil
	}

	return model.ProviderModel{}, "", errors.New("no model available: add a provider and pick a model in settings")
}

// newMessageID mints a time-ascending message id matching the client's
// `SessionMessage.ID.create()` format so server- and client-minted IDs sort in
// chronological order for revert boundaries and timeline projection.
func newMessageID() string {
	return contract.NewAscendingID("msg_")
}

// catalogModelID ensures a model id carries its "<providerID>/" prefix so the
// UI model catalog lookup succeeds across both live SSE and reloaded history.
func catalogModelID(providerID, modelID string) string {
	if providerID != "" && modelID != "" && !strings.HasPrefix(modelID, providerID+"/") {
		return providerID + "/" + modelID
	}
	return modelID
}

// stepCostUSD estimates the USD cost of one assistant step from the embedded
// model price table without double-counting cached input or reasoning tokens.
// toolsForModel drops the tool list when the model's profile explicitly marks
// it as not supporting tool calls (preventing upstream HTTP 400).
func toolsForModel(ref piagent.ModelRef, loadout []piagent.AgentTool) []piagent.AgentTool {
	if ref.API == "acp" || len(loadout) == 0 {
		return loadout
	}
	if !models.ProfileFor(ref.ID).ToolsSupported {
		return nil
	}
	return loadout
}

func stepCostUSD(modelID string, usage piagent.Usage) float64 {
	price, ok := models.LookupPrice(modelID)
	if !ok {
		return 0
	}
	const perMillion = 1_000_000.0
	cachedPrice := price.Input
	if price.Cached != nil {
		cachedPrice = *price.Cached
	}
	cacheWritePrice := price.Input
	if price.CacheWrite != nil {
		cacheWritePrice = *price.CacheWrite
	}
	reasoningPrice := price.Output
	if price.Reasoning != nil {
		reasoningPrice = *price.Reasoning
	}
	input, output, reasoning, cacheRead, cacheWrite := disjointUsage(usage)
	cost := (float64(input)/perMillion)*price.Input +
		(float64(output)/perMillion)*price.Output +
		(float64(reasoning)/perMillion)*reasoningPrice +
		(float64(cacheRead)/perMillion)*cachedPrice +
		(float64(cacheWrite)/perMillion)*cacheWritePrice
	if cost < 0 {
		return 0
	}
	return cost
}

// recordSessionUsage adds one assistant step's disjoint tokens and estimated
// cost to the session row and publishes `session.usage.updated`.
func recordSessionUsage(db *gorm.DB, sessionID, modelID string, usage piagent.Usage) {
	if db == nil || sessionID == "" {
		return
	}
	input, output, reasoning, cacheRead, cacheWrite := disjointUsage(usage)
	if input == 0 && output == 0 && reasoning == 0 && cacheRead == 0 && cacheWrite == 0 {
		return
	}
	cost := stepCostUSD(modelID, usage)
	if err := db.Model(&model.SessionModel{}).Where("id = ?", sessionID).Updates(map[string]any{
		"cost":               gorm.Expr("cost + ?", cost),
		"tokens_input":       gorm.Expr("tokens_input + ?", input),
		"tokens_output":      gorm.Expr("tokens_output + ?", output),
		"tokens_reasoning":   gorm.Expr("tokens_reasoning + ?", reasoning),
		"tokens_cache_read":  gorm.Expr("tokens_cache_read + ?", cacheRead),
		"tokens_cache_write": gorm.Expr("tokens_cache_write + ?", cacheWrite),
	}).Error; err != nil {
		return
	}
	var updated model.SessionModel
	if err := db.Select("cost", "tokens_input", "tokens_output", "tokens_reasoning", "tokens_cache_read", "tokens_cache_write").
		Where("id = ?", sessionID).First(&updated).Error; err != nil {
		return
	}
	contract.PublishTypedEvent("session.usage.updated", map[string]any{
		"sessionID": sessionID,
		"cost":      updated.Cost,
		"tokens": contract.TokenUsageInfo{
			Input:     float64(updated.TokensInput),
			Output:    float64(updated.TokensOutput),
			Reasoning: float64(updated.TokensReason),
			Cache: contract.TokenUsageInfoCache{
				Read:  float64(updated.TokensCacheR),
				Write: float64(updated.TokensCacheW),
			},
		},
	})
}

// structuredFailure is how a failed turn travels in the contract's error slot.
//
// The event and the stored idle marker both declare a Session.StructuredError,
// and the transcript reads the failure text off `error.message`. A bare string in
// that slot decodes to no message at all, which is why the turn's Error row came
// out empty and a provider failure looked like a turn that did nothing.
func structuredFailure(message string) contract.SessionStructuredError {
	return contract.SessionStructuredError{
		Type:    "session.execution",
		Message: message,
	}
}

// failureEvent is the payload of session.execution.failed for one turn.
func failureEvent(sessionID, message string) map[string]any {
	return map[string]any{
		"sessionID": sessionID,
		"error":     structuredFailure(message),
	}
}

// idleMarkerData is the stored shape of the marker that closes a turn.
//
// The outcome decides whether the turn is measured as finished, interrupted or
// failed, and a failure carries its reason as the contract's structured error so
// the transcript can draw it after a reload.
func idleMarkerData(outcome, failure string) map[string]any {
	data := map[string]any{"outcome": outcome}
	if failure != "" {
		data["error"] = structuredFailure(failure)
	}
	return data
}

// permissionForTool names the action a call takes, the resources it touches, and
// what an "always" answer would cover.
//
// The split follows the reference UI: the file-changing tools share one action,
// so one approval covers a write, an edit and a patch alike; a shell call is
// judged per command it would run; and a path that leaves the working directory
// is judged as reaching outside it.
func permissionForTool(name string, args json.RawMessage, cwd string) (string, []string, []string) {
	var fields map[string]any
	if len(args) > 0 {
		_ = json.Unmarshal(args, &fields)
	}

	switch name {
	case "read", "glob", "grep", "list", "lsp_goto_definition", "lsp_find_references", "lsp_diagnostics":
		if p := textField(fields, "path"); p != "" {
			if outside := outsidePaths([]string{p}, cwd); len(outside) > 0 {
				return "external_directory", outside, []string{"*"}
			}
			return "read", []string{p}, []string{"*"}
		}
		return "read", []string{"*"}, []string{"*"}

	case "skill", "webfetch", "websearch", "canvas_inspect", "codemode_search", "memory_search", "memory_read", "ssh_list_hosts", "ssh_sftp_list", "ssh_sftp_read", "redis_list_connections", "redis_info", "redis_scan_keys", "redis_get", "mqtt_list_connections", "mqtt_status", "mqtt_search_messages":
		return "read", []string{"*"}, []string{"*"}

	case "redis_exec":
		conn := textField(fields, "connection")
		cmd := strings.ToUpper(strings.TrimSpace(textField(fields, "command")))
		res := "*"
		if conn != "" || cmd != "" {
			res = conn + ":" + cmd
		}
		return "redis_exec", []string{res}, []string{"*"}

	case "mqtt_subscribe", "mqtt_publish":
		conn := textField(fields, "connection")
		topic := textField(fields, "topic")
		res := "*"
		if conn != "" || topic != "" {
			res = conn + ":" + topic
		}
		return name, []string{res}, []string{"*"}

	case "ssh_sftp_write":
		host := textField(fields, "host")
		p := textField(fields, "path")
		res := "*"
		if host != "" || p != "" {
			res = host + ":" + p
		}
		return "ssh_write", []string{res}, []string{"*"}

	case "ssh_exec":
		host := textField(fields, "host")
		cmd := textField(fields, "command")
		analysis := shellpolicy.Analyze(cmd)
		if len(analysis.Resources) == 0 {
			return "ssh_exec", []string{host + ":*"}, []string{"*"}
		}
		resources := make([]string, 0, len(analysis.Resources))
		for _, r := range analysis.Resources {
			if host != "" {
				resources = append(resources, host+":"+r)
			} else {
				resources = append(resources, r)
			}
		}
		return "ssh_exec", resources, analysis.SavePrefixes

	case "memory_note", "memory_edit":
		return "memory", []string{"*"}, []string{"*"}

	case "execute":
		return "execute", []string{"*"}, []string{"*"}

	case "propose":
		return "question", []string{"*"}, []string{"*"}

	case "write", "edit", "apply_patch", "mkdir", "touch", "rm", "rmdir", "mv", "canvas_show", "lsp_rename":
		paths := changedPaths(name, fields)
		if outside := outsidePaths(paths, cwd); len(outside) > 0 {
			return "external_directory", outside, []string{"*"}
		}
		return "edit", paths, []string{"*"}

	case "shell":
		analysis := shellpolicy.Analyze(textField(fields, "command"))
		if len(analysis.Resources) == 0 {
			return "shell", []string{"*"}, []string{"*"}
		}
		return "shell", analysis.Resources, analysis.SavePrefixes
	}

	return name, []string{"*"}, []string{"*"}
}

// changedPaths reads the paths a file tool would touch.
func changedPaths(name string, fields map[string]any) []string {
	// Hashline edit calls ignore `path` whenever `input` is supplied, so the
	// permission check must inspect every target and move destination in `input`.
	if name == "edit" {
		if input := textField(fields, "input"); input != "" {
			return hashlineChangedPaths(input)
		}
	}
	paths := make([]string, 0, 2)
	for _, key := range []string{"path", "src", "dst"} {
		if value := textField(fields, key); value != "" {
			paths = append(paths, value)
		}
	}
	if len(paths) == 0 {
		return []string{"*"}
	}

	return paths
}

func hashlineChangedPaths(input string) []string {
	patch, err := hashline.Parse(input)
	if err != nil {
		return []string{"*"}
	}
	paths := make([]string, 0, len(patch.Sections))
	seen := make(map[string]bool, len(patch.Sections))
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		paths = append(paths, p)
	}
	for _, section := range patch.Sections {
		add(section.Path)
		for _, op := range section.Ops {
			if op.Kind == hashline.OpMove {
				add(op.Dest)
			}
		}
	}
	if len(paths) == 0 {
		return []string{"*"}
	}
	return paths
}

// outsidePaths returns the paths that leave the working directory.
func outsidePaths(paths []string, cwd string) []string {
	if strings.TrimSpace(cwd) == "" {
		return nil
	}

	outside := make([]string, 0, len(paths))
	for _, path := range paths {
		if path == "*" || fs.IsLocal(path) {
			continue
		}
		if escapesDirectory(path, cwd) {
			outside = append(outside, path)
		}
	}

	return outside
}

// escapesDirectory reports whether a path, read from cwd, leaves it,
// resolving symlinks along the existing ancestor chain so workspace symlinks
// pointing outside cwd cannot bypass external_directory checks.
func escapesDirectory(path, cwd string) bool {
	resolved := path
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(cwd, resolved)
	}
	realCWD := resolveSymlinkChain(cwd)
	realPath := resolveSymlinkChain(resolved)

	rel, err := filepath.Rel(realCWD, realPath)
	if err != nil {
		return true
	}

	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolveSymlinkChain(target string) string {
	abs, err := filepath.Abs(filepath.Clean(target))
	if err != nil {
		return filepath.Clean(target)
	}
	current := abs
	var missing []string
	for {
		if resolved, evalErr := filepath.EvalSymlinks(current); evalErr == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(resolved)
		} else if !os.IsNotExist(evalErr) {
			return abs
		}
		if _, lstatErr := os.Lstat(current); lstatErr == nil {
			// Dangling symlink: resolve its link target to catch links escaping cwd.
			if linkTarget, linkErr := os.Readlink(current); linkErr == nil {
				if !filepath.IsAbs(linkTarget) {
					linkTarget = filepath.Join(filepath.Dir(current), linkTarget)
				}
				resolved := filepath.Clean(linkTarget)
				for i := len(missing) - 1; i >= 0; i-- {
					resolved = filepath.Join(resolved, missing[i])
				}
				return resolved
			}
			return abs
		}
		parent := filepath.Dir(current)
		if parent == current {
			return abs
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

// textField reads one string argument.
func textField(fields map[string]any, key string) string {
	value, ok := fields[key].(string)
	if !ok {
		return ""
	}

	return strings.TrimSpace(value)
}

// toolErrorMessage extracts human-readable error text from a marshaled
// piagent.AgentToolResult, falling back to the raw string when plain text.
func toolErrorMessage(raw json.RawMessage) string {
	var b strings.Builder
	for _, item := range toolContentOf(raw) {
		if text, ok := item["text"].(string); ok && strings.TrimSpace(text) != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(text)
		}
	}
	if b.Len() > 0 {
		return b.String()
	}
	return string(raw)
}

func redactContentList(list piagent.ContentList) (piagent.ContentList, bool) {
	if len(list) == 0 {
		return list, false
	}
	var out piagent.ContentList
	changed := false
	for i, block := range list {
		tc, ok := block.(piagent.TextContent)
		if !ok {
			if out != nil {
				out[i] = block
			}
			continue
		}
		redacted := redact.Default().RedactString(tc.Text)
		if redacted != tc.Text {
			if out == nil {
				out = make(piagent.ContentList, len(list))
				copy(out, list)
			}
			tc.Text = redacted
			out[i] = tc
			changed = true
		}
	}
	if !changed {
		return list, false
	}
	return out, true
}

// shellSubcommandArity lists CLI tools whose arguments begin with a subcommand
// (arity 2) or two-level subcommand (arity 3), matching OpenCode's prefix
// convention so approving `git status` never approves `git push`, while tools
// like `echo`, `ls`, `grep`, `cat` or `journalctl` approve by command name alone.
var shellSubcommandArity = map[string]int{
	"git":            2,
	"git remote":     3,
	"git worktree":   3,
	"git submodule":  3,
	"git stash":      3,
	"go":             2,
	"go mod":         3,
	"go tool":        3,
	"docker":         2,
	"docker compose": 3,
	"podman":         2,
	"podman compose": 3,
	"kubectl":        2,
	"helm":           2,
	"npm":            2,
	"npm run":        3,
	"pnpm":           2,
	"pnpm run":       3,
	"yarn":           2,
	"yarn run":       3,
	"bun":            2,
	"bun run":        3,
	"cargo":          2,
	"rustup":         2,
	"uv":             2,
	"pip":            2,
	"pip3":           2,
	"poetry":         2,
	"conda":          2,
	"systemctl":      2,
	"resolvectl":     2,
	"service":        2,
	"apt":            2,
	"apt-get":        2,
	"brew":           2,
	"dnf":            2,
	"yum":            2,
	"pacman":         2,
	"gh":             2,
	"glab":           2,
	"aws":            3,
	"gcloud":         3,
	"az":             3,
	"terraform":      2,
	"make":           2,
	"just":           2,
	"nix":            2,
	"jj":             2,
	"tmux":           2,
	"ip":             2,
	"nmcli":          2,
	"ufw":            2,
	"tailscale":      2,
	"dotnet":         2,
	"composer":       2,
	"bundle":         2,
	"rails":          2,
	"mix":            2,
	"zig":            2,
	"mise":           2,
	"prisma":         2,
	"fly":            2,
	"vercel":         2,
	"wrangler":       2,
	"supabase":       2,
}

// commandPrefix returns the wildcard pattern an "always" approval records for a
// shell command, e.g. `go test *`, `git status *`, or `ls *`.
//
// The returned pattern always ends with " *" so permission.Policy matches both
// the bare command and any invocation with arguments while rejecting unrelated
// command names that merely share a string prefix (e.g. `ls *` never matches
// `lsof`).
func commandPrefix(command string) string {
	spans := fieldSpans(command)
	if len(spans) == 0 {
		return "*"
	}

	idx := 0
	// Skip leading environment variable assignments (e.g. CGO_ENABLED=0 go test ./...)
	// while keeping them inside the recorded prefix so the pattern still matches.
	for idx < len(spans)-1 && isEnvAssignment(command[spans[idx][0]:spans[idx][1]]) {
		idx++
	}

	// Step through privilege wrappers (sudo/doas) so `sudo ls /root` approves
	// `sudo ls *` rather than blanket `sudo *`.
	if base := filepath.Base(command[spans[idx][0]:spans[idx][1]]); (base == "sudo" || base == "doas") && idx+1 < len(spans) {
		idx++
		for idx < len(spans)-1 && strings.HasPrefix(command[spans[idx][0]:spans[idx][1]], "-") {
			idx++
		}
	}

	end := idx + 1
	base := filepath.Base(command[spans[idx][0]:spans[idx][1]])
	if arity := shellSubcommandArity[base]; arity >= 2 && idx+1 < len(spans) {
		second := command[spans[idx+1][0]:spans[idx+1][1]]
		if isSubcommandWord(second) {
			end = idx + 2
			subArity := arity
			if specific, ok := shellSubcommandArity[base+" "+second]; ok {
				subArity = specific
			}
			if subArity >= 3 && idx+2 < len(spans) && isSubcommandWord(command[spans[idx+2][0]:spans[idx+2][1]]) {
				end = idx + 3
			}
		}
	}

	return command[spans[0][0]:spans[end-1][1]] + " *"
}

func fieldSpans(s string) [][2]int {
	var spans [][2]int
	inField := false
	start := 0
	for i := range len(s) {
		ws := s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n'
		if !ws && !inField {
			start = i
			inField = true
		} else if ws && inField {
			spans = append(spans, [2]int{start, i})
			inField = false
		}
	}
	if inField {
		spans = append(spans, [2]int{start, len(s)})
	}
	return spans
}

func isEnvAssignment(token string) bool {
	eq := strings.IndexByte(token, '=')
	if eq <= 0 {
		return false
	}
	for i := range eq {
		c := token[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := i > 0 && c >= '0' && c <= '9'
		if !isLetter && c != '_' && !isDigit {
			return false
		}
	}
	return true
}

func isSubcommandWord(token string) bool {
	if token == "" || strings.HasPrefix(token, "-") {
		return false
	}
	for i := range len(token) {
		c := token[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '_' && c != '-' && c != ':' {
			return false
		}
	}
	return true
}
