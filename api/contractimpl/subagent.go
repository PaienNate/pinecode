package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"
	"github.com/PaienNate/pineagent/skills"

	"auth/api/contract"
	"auth/internal/core/agent"
	"auth/internal/core/permission"
	"auth/internal/core/piagentcoddy"
	"auth/internal/core/prompts"
	"auth/internal/host/agentconfig"
	"auth/internal/llm"
	"auth/internal/llm/models"
	"auth/internal/llm/statistics"
	"auth/internal/workspace/hashline"
	"auth/internal/workspace/jobs"
	"auth/internal/workspace/mcp"
	bundledskills "auth/internal/workspace/skills"
	"auth/internal/workspace/tooling"
	"auth/internal/workspace/tools"
	"auth/internal/workspace/tools/memorytool"
	"auth/internal/workspace/tools/mqtttool"
	"auth/internal/workspace/tools/redistool"
	"auth/internal/workspace/tools/sshtool"
	"auth/internal/workspace/tools/subagent"
	"auth/model"
	"auth/service/provider"
	"auth/service/session"
	"auth/utils"
)

// staffReport is the report a member is asked to write, in the shape the role
// block mandates. Parsing it back is a convenience, not a requirement: a member
// that answered in prose still produces a usable envelope.
func parseReport(text string) subagent.Result {
	if strings.TrimSpace(text) == "" {
		return subagent.Result{Status: "failed", Blocked: "member returned no report"}
	}
	result := subagent.Result{}
	var prose []string

	for _, line := range strings.Split(text, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				prose = append(prose, trimmed)
			}
			continue
		}

		switch strings.ToLower(strings.TrimSpace(key)) {
		case "status":
			result.Status = normalizeStatus(value)
		case "did":
			result.Did = strings.TrimSpace(value)
		case "files":
			result.Files = splitList(value)
		case "checks":
			result.Checks = parseChecks(value)
		case "blocked":
			result.Blocked = strings.TrimSpace(value)
		default:
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				prose = append(prose, trimmed)
			}
		}
	}

	// A member that ignored the format still did something; its first sentence is
	// the closest thing to a "did" the lead can read.
	if strings.TrimSpace(result.Did) == "" && len(prose) > 0 {
		result.Did = prose[0]
	}
	if result.Status == "" {
		if result.Blocked != "" {
			result.Status = "failed"
		} else {
			result.Status = "ok"
		}
	}

	return result
}

func normalizeStatus(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "ok", "succeeded", "success", "done":
		return "ok"
	case "failed", "failure", "error":
		return "failed"
	case "blocked", "halted":
		return "blocked"
	default:
		return strings.TrimSpace(value)
	}
}

func splitList(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// parseChecks reads "cmd (exit 0)" pairs, which is the shape the envelope uses
// and the worker is told to write.
func parseChecks(value string) []subagent.Check {
	parts := strings.Split(value, ";")
	out := make([]subagent.Check, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		check := subagent.Check{Cmd: trimmed}
		if open := strings.LastIndex(trimmed, "(exit "); open >= 0 && strings.HasSuffix(trimmed, ")") {
			code := strings.TrimSuffix(strings.TrimPrefix(trimmed[open:], "(exit "), ")")
			check.Cmd = strings.TrimSpace(trimmed[:open])
			if _, err := fmt.Sscanf(strings.TrimSpace(code), "%d", &check.Exit); err != nil {
				check.Exit = 0
			}
		}
		out = append(out, check)
	}
	return out
}

// subagentTool builds the delegation tool for one lead turn.
//
// The runner creates the member's session, runs it once with the staff tool face
// and the worker role block, and folds the outcome into the five-field report.
// Its transcript stays behind in the child session: the lead gets the pointer,
// not the details.
func (d Deps) subagentTool(db *gorm.DB, row *model.SessionModel, team agentconfig.Team) subagent.Runner {
	parentID := row.ID
	directory := row.Directory
	projectID := row.ProjectID

	return func(ctx context.Context, req subagent.Request) (subagent.Result, error) {
		member, err := teamMember(team, req.Agent)
		if err != nil {
			return subagent.Result{Status: "blocked", Blocked: err.Error()}, nil
		}

		providers, err := provider.List(db)
		if err != nil {
			return subagent.Result{}, err
		}
		_, _, memberVariant := splitModelRefWithVariant(member.Model)
		providerRow, apiModel, err := resolveTeamModel(providers, member.Model)
		if err != nil {
			return subagent.Result{Status: "blocked", Blocked: err.Error()}, nil
		}
		if !providerRow.Enabled {
			return subagent.Result{Status: "blocked", Blocked: "member provider is disabled: " + providerRow.Name}, nil
		}

		encodedModel, err := json.Marshal(map[string]string{"providerID": providerRow.ID, "modelID": apiModel, "variant": memberVariant})
		if err != nil {
			return subagent.Result{}, fmt.Errorf("encode member model: %w", err)
		}

		child, err := session.Create(db, session.CreateInput{
			ParentID:  parentID,
			Directory: directory,
			Title:     req.Description,
			Model:     encodedModel,
		})
		if err != nil {
			return subagent.Result{}, err
		}
		contract.PublishTypedEvent("session.created", map[string]any{"sessionID": child.ID})
		emitSubagentProgress(ctx, child.ID, "running")

		canvasSession := ""
		if directory == row.Directory {
			if root, rootErr := d.fileRoot(directory); rootErr == nil {
				root.Close()
				canvasSession = parentID
			}
		}
		limit := time.Duration(member.TimeoutSeconds) * time.Second
		if limit <= 0 {
			limit = defaultMemberTimeout
		}
		memberCtx, cancel := memberContext(ctx, limit)
		defer cancel()
		var parentCost float64
		if row != nil {
			parentCost = row.Cost
		}
		result := runMember(memberCtx, memberRun{
			canvasSession:         canvasSession,
			db:                    db,
			statistics:            d.Statistics,
			mcpPool:               d.mcpPool(),
			memoryMCP:             d.MemoryMCP,
			sshMCP:                d.SSHMCP,
			redisMCP:              d.RedisMCP,
			mqttMCP:               d.MQTTMCP,
			runs:                  d.Runs,
			jobs:                  d.Jobs,
			parentID:              parentID,
			parentCost:            parentCost,
			child:                 child,
			providerRow:           providerRow,
			apiModel:              apiModel,
			variant:               memberVariant,
			contextWindowOverride: member.ContextWindowOverride,
			webFetchValidateIP:    d.webFetchValidateIP(),

			directory: directory,
			projectID: projectID,
			req:       req,
			team:      team,
		})
		if cause := context.Cause(memberCtx); cause != nil {
			result.Status = "failed"
			result.Blocked = cause.Error()
		}
		return result, nil
	}
}

const defaultMemberTimeout = 10 * time.Minute

func memberContext(parent context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	if limit <= 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeoutCause(parent, limit, fmt.Errorf("成员派工超时（时限 %s）", limit))
}

// teamMember picks the member a delegation names, or the team's first.
func teamMember(team agentconfig.Team, requested string) (agentconfig.Member, error) {
	requested = strings.TrimSpace(requested)
	if requested != "" {
		for _, member := range team.Staff.Members {
			if strings.TrimSpace(member.Model) == requested {
				return member, nil
			}
		}
		return agentconfig.Member{}, fmt.Errorf("no member runs %q", requested)
	}

	if len(team.Staff.Members) == 0 {
		return agentconfig.Member{}, errors.New("this team has no members")
	}
	return team.Staff.Members[0], nil
}

// memberRun is everything one member run needs.
type memberRun struct {
	canvasSession         string
	db                    *gorm.DB
	statistics            *statistics.Store
	mcpPool               *mcp.Pool
	memoryMCP             *memorytool.MCPServer
	sshMCP                *sshtool.MCPServer
	redisMCP              *redistool.MCPServer
	mqttMCP               *mqtttool.MCPServer
	runs                  *runRegistry
	jobs                  *jobs.Manager
	parentID              string
	parentCost            float64
	child                 *model.SessionModel
	providerRow           model.ProviderModel
	apiModel              string
	variant               string
	contextWindowOverride int
	webFetchValidateIP    bool
	directory             string
	projectID             string
	req                   subagent.Request
	team                  agentconfig.Team
}

// runMember runs one member turn and folds the outcome into a report.
func runMember(ctx context.Context, in memberRun) subagent.Result {
	defer hashline.Forget(in.child.ID)

	ctx, stats := statistics.Begin(ctx, in.statistics, statistics.Event{
		Session:  in.child.ID,
		Project:  in.projectID,
		Provider: in.providerRow.Name,
		Model:    in.apiModel,
		Source:   "subagent",
		Requests: 1,
	}, nil)
	defer stats.Finish()

	settings, _ := utils.Current().Agent.ModelSettingsFor(modelReference(in.providerRow, in.apiModel))
	settings = applyThinkingOverride(settings, in.variant)
	streamProvider, err := llm.NewProvider(withSessionIdentity(providerInputFromRow(in.providerRow, in.apiModel, settings), in.child))
	if err != nil {
		return subagent.Result{Status: "blocked", Blocked: err.Error(), TranscriptID: in.child.ID}
	}

	// A member runs on one model for its whole life, but the seam is the same one
	// the lead's turn uses: resolving per reference keeps the two from drifting.
	currentModel := piagent.ModelRef{
		ID:       in.apiModel,
		Provider: in.providerRow.ID,
		API:      in.providerRow.Type,
		BaseURL:  in.providerRow.BaseURL,
	}
	resolver := newModelResolver([]model.ProviderModel{in.providerRow}, "")
	resolver.setSession(in.child)
	resolver.setCurrentTarget(currentModel, in.variant)
	resolver.seed(currentModel, streamProvider)
	if in.contextWindowOverride > 0 {
		resolver.setWindowOverride(currentModel, in.contextWindowOverride)
	}

	picks, err := tooling.ParsePicks(in.team.Staff.Scope.MCP)
	if err != nil {
		return subagent.Result{Status: "blocked", Blocked: err.Error(), TranscriptID: in.child.ID}
	}
	toolEnv := &tooling.Env{
		SessionID:          in.child.ID,
		CWD:                in.directory,
		SessionDir:         localRoot(in.child.ID),
		LocalDir:           localRoot(in.parentID),
		CanvasSession:      in.canvasSession,
		Shell:              agentConfig().Shell.Command,
		OutputLineLimits:   tooling.DefaultOutputLineLimits(),
		AttachImage:        func(_, _ string, _ []byte) error { return nil },
		ImageRefusal:       resolver.imageRefusal,
		Jobs:               in.jobs,
		WebFetchValidateIP: in.webFetchValidateIP,
	}

	// The member's clearance: its own tool face, its own skills, its own MCP
	// tools. A skill the group did not name is not offered at all.
	available := agentconfigScopeSkills(in.directory, in.team.Staff.Scope.Skills)
	toolEnv.LoadSkillBody = func(name string) (string, []string, bool) {
		skill, ok := skills.Find(available, name)
		if !ok {
			return "", skills.Names(available), false
		}
		return skill.Content, skills.Names(available), true
	}

	templates, err := readTemplates(in.db)
	if err != nil {
		return subagent.Result{Status: "blocked", Blocked: err.Error(), TranscriptID: in.child.ID}
	}
	shellName, shellGuidance := resolvedShellPrompt(agentConfig().Shell.Command)
	systemPrompt, err := agent.SystemPrompt(agent.SystemPromptRequest{
		Role:      agent.RoleStaff,
		Templates: templates,
		Data: prompts.TemplateData{
			CWD:           in.directory,
			OS:            prompts.OSName(runtime.GOOS),
			Shell:         prompts.ShellName(shellName),
			ShellGuidance: shellGuidance,
			Language:      prompts.LanguageLabel(preferredLanguage(ctx)),
		},
	})
	if err != nil {
		return subagent.Result{Status: "blocked", Blocked: err.Error(), TranscriptID: in.child.ID}
	}

	// The member face is hand-written in another package, so a renamed tool would
	// otherwise shrink it silently. A blocked report is the honest outcome: a
	// member running with fewer tools than the team was written for would report
	// a task done that it never had the means to do.
	face := tools.Face{Tools: agent.StaffTools(), MCP: picks}
	if err := tools.ValidateFace(face); err != nil {
		return subagent.Result{Status: "blocked", Blocked: err.Error(), TranscriptID: in.child.ID}
	}

	if len(picks) > 0 {
		pool := in.mcpPool
		if pool == nil {
			pool = mcp.Shared()
		}
		pool.Flush(ctx, in.directory)
	}
	loadout := toolsForModel(currentModel, tools.Loadout(toolEnv, face))
	childWindow, _ := effectiveWindow(settings, in.providerRow, in.apiModel)
	if in.contextWindowOverride > 0 {
		childWindow = in.contextWindowOverride
	}
	_, hasCustomStaffPrompt := templates.Overrides[prompts.RoleStaff]
	childProfile := models.ProfileFor(in.apiModel).WithContextWindow(childWindow)
	systemPrompt = promptWithCatalog(systemPrompt, loadout, skills.Catalog(available), childProfile, settings.Toolset, hasCustomStaffPrompt)
	if len(picks) > 0 {
		pool := in.mcpPool
		if pool == nil {
			pool = mcp.Shared()
		}
		allInstructions := pool.Instructions(in.directory)
		allowedServers := make(map[string]bool, len(picks))
		for _, pick := range picks {
			if pick.Server != "" {
				allowedServers[pick.Server] = true
			}
		}
		filteredInstructions := make(map[string]string, len(allowedServers))
		for srv, body := range allInstructions {
			if allowedServers[srv] {
				filteredInstructions[srv] = body
			}
		}
		systemPrompt = appendMCPInstructions(systemPrompt, filteredInstructions)
	}
	policy := permissionSet(in.db, in.projectID)
	compactionCfg := agentConfig().Compaction
	compactionEnabled := compactionCfg.Auto == nil || *compactionCfg.Auto
	keepRecentTokens := agent.DefaultKeepRecentTokens
	loopGuard := agent.NewLoopGuard()
	costBudget := agent.NewCostBudget(agentConfig().Experimental.MaxCostUSD, in.parentCost)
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
	autoCompactCooldownAt := -1
	const maxMemberSteps = 80
	var turn *streamTurn
	child := piagent.NewAgent(piagent.AgentOptions{
		SessionID: in.child.ID,
		MaxSteps:  maxMemberSteps,
		Validate:  tools.Validator{},
		TransformContext: func(messages []piagent.AgentMessage) ([]piagent.AgentMessage, error) {
			messages = agent.EvictStaleImages(messages, 2)
			_, _, win, _ := resolver.target()
			if win > 0 && agent.ContextTokens(messages) >= win*55/100 {
				messages = agent.EvictResults(messages, evictionOptions())
			}
			return messages, nil
		},
		PrepareNextTurn: func(ctx context.Context, turnCtx piagent.AgentTurnContext) (*piagent.AgentLoopTurnUpdate, error) {
			if !compactionEnabled {
				return nil, nil
			}
			ref, prov, window, err := resolver.target()
			if err != nil {
				return nil, err
			}
			if ref.API == "acp" {
				return nil, nil
			}
			if autoCompactCooldownAt >= 0 && len(turnCtx.Context.Messages) < autoCompactCooldownAt+4 {
				return nil, nil
			}
			compacted, err := autoCompact(
				ctx, in.db, in.child.ID, prov, ref.Provider, ref.ID,
				window,
				agent.DefaultReserveTokens,
				agent.DefaultThresholdPercent,
				keepRecentTokens,
				turnCtx,
			)
			if err != nil {
				return nil, err
			}
			if compacted == nil && agent.ShouldCompact(agent.ContextTokens(turnCtx.Context.Messages), window, agent.DefaultReserveTokens, agent.DefaultThresholdPercent) {
				autoCompactCooldownAt = len(turnCtx.Context.Messages)
			} else if compacted != nil {
				autoCompactCooldownAt = -1
			}
			return compacted, nil
		},
		RecoverOverflow: func(ctx context.Context, turnCtx piagent.AgentTurnContext) (*piagent.AgentLoopTurnUpdate, error) {
			ref, prov, window, err := resolver.target()
			if err != nil {
				return nil, err
			}
			if ref.API == "acp" {
				return nil, errors.New("acp agents manage their own context and cannot run external overflow compaction")
			}
			fold, err := runCompaction(ctx, in.db, in.child.ID, prov, compactionSettings{
				keepRecentTokens: keepRecentTokens,
				contextWindow:    window,
				force:            true,
				model:            ref.ID,
				providerID:       ref.Provider,
			})
			if err != nil {
				return nil, err
			}
			if fold.EntryID == "" {
				return nil, errors.New("overflow compaction produced no fold")
			}
			messages, err := replayMessages(in.db, in.child.ID)
			if err != nil {
				return nil, err
			}
			messages = preserveLeadingSystemPrompt(turnCtx.Context.Messages, messages)
			return &piagent.AgentLoopTurnUpdate{
				Context: &piagent.AgentContext{Messages: messages, Tools: turnCtx.Context.Tools},
			}, nil
		},
		BeforeToolCall: func(ctx context.Context, call piagent.BeforeToolCallContext) (piagent.BeforeToolCallResult, error) {
			if exceeded, _, _ := costBudget.Exceeded(); exceeded {
				return piagent.BeforeToolCallResult{Block: true, Terminate: true, Reason: costBudget.BlockReason()}, nil
			}
			if stopped, reason := loopGuard.Stopped(); stopped {
				return piagent.BeforeToolCallResult{Block: true, Terminate: true, Reason: reason}, nil
			}
			action, resources, _ := permissionForTool(call.ToolCall.Name, call.Args, in.directory)
			decision := permissions.Ask(ctx, permission.Request{
				SessionID: in.child.ID,
				Action:    action,
				Resources: resources,
				// A member never writes down what it was allowed: the saved-rule
				// table is per project and has no revoke, so a one-shot seat that
				// could add to it would be changing the reader's long-term answer
				// on the way out the door.
				Save: nil,
			}, policy, true)
			if decision == permission.Reject {
				return piagent.BeforeToolCallResult{
					Block:  true,
					Reason: "This call was declined. Stop and report what blocked you.",
				}, nil
			}
			return piagent.BeforeToolCallResult{}, nil
		},
		AfterToolCall: func(ctx context.Context, call piagent.AfterToolCallContext) (piagent.AfterToolCallResult, error) {
			if encodedRes, encErr := json.Marshal(call.Result.Content); encErr == nil {
				markToolObserved(call.ToolCall.ID)
				if reps, warn, _ := loopGuard.ObserveCall(call.ToolCall.Name, call.Args, string(encodedRes)); warn {
					content := append(append(piagent.ContentList(nil), call.Result.Content...), piagent.TextContent{
						Text: loopGuard.WarningNote(reps),
					})
					return piagent.AfterToolCallResult{Content: content}, nil
				}
			}
			return piagent.AfterToolCallResult{}, nil
		},
		StreamFn: wrapACPStreamFn(piagentcoddy.NewStreamFn(resolver.Resolve), func() llm.Conversation {
			return llm.Conversation{
				SessionID:      in.child.ID,
				CWD:            in.directory,
				Mode:           "agent",
				PermissionMode: readPermissionMode(),
				MCPServers:     acpMCPServersWithBuiltins(in.mcpPool, in.directory, in.memoryMCP, in.sshMCP, in.redisMCP, in.mqttMCP, in.projectID, ""),
				MCPBridge:      acpMCPBridge(in.mcpPool, in.directory),
				OnNotice: func(notice llm.ACPNotice) {
					publishACPNotice(in.child.ID, notice)
				},
				OnSubagent: func(ev llm.ACPSubagentUpdate) {
					publishACPSubagent(in.child.ID, ev)
				},
				AskPermission: func(pctx context.Context, req llm.PermissionRequest) (llm.PermissionAnswer, error) {
					return askACPPermission(pctx, in.child.ID, func() string {
						if turn == nil {
							return ""
						}
						return turn.id
					}, nil, true, req)
				},
			}
		}),
		InitialState: &piagent.AgentInitialState{
			SystemPrompt: systemPrompt,
			Model:        currentModel,
			Tools:        loadout,
		},
	})

	var finalText strings.Builder
	var runErr error

	turn = &streamTurn{
		sessionID: in.child.ID,
		agent:     defaultAgent().ID,
		model: contract.ModelRef{
			ID:         catalogModelID(in.providerRow.ID, in.apiModel),
			ProviderID: contract.ProviderID(in.providerRow.ID),
			Variant:    variantPtr(in.variant),
		},
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	var childRun *sessionRun
	if in.runs != nil {
		releaseGate, err := in.runs.acquireGate(runCtx, in.child.ID)
		if err != nil {
			return subagent.Result{TranscriptID: in.child.ID, Status: "failed", Blocked: err.Error()}
		}
		defer releaseGate()
		childRun = in.runs.begin(in.child.ID, child, cancelRun, nil, 0)
		defer in.runs.endRun(in.child.ID, childRun)
	}
	busyAt := time.Now().UnixMilli()
	_ = in.db.Model(&model.SessionModel{}).Where("id = ?", in.child.ID).Update("time_busy", busyAt).Error
	contract.PublishTypedEvent("session.execution.started", map[string]any{"sessionID": in.child.ID})

	child.Subscribe(func(_ context.Context, event piagent.AgentEvent) error {
		switch event.Type {
		case piagent.EventTurnStart:
			loopGuard.StartTurn()
			return nil
		case piagent.EventTurnEnd:
			loopGuard.EndTurn()
			turn.end(event.Message)
			return nil
		case piagent.EventMessageStart:
			if event.Message == nil || event.Message.Role() != "assistant" {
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
			contract.PublishTypedEvent("session.tool.progress", map[string]any{
				"sessionID":          in.child.ID,
				"assistantMessageID": turn.id,
				"id":                 event.ToolCallID,
				"metadata":           toolResultDetails(event.PartialResult),
			})
			return nil
		case piagent.EventToolExecutionEnd:
			if !markToolObserved(event.ToolCallID) {
				loopGuard.ObserveCall(event.ToolName, event.Args, string(event.Result))
			}
			details := toolResultDetails(event.Result)
			if event.IsError {
				errMsg := toolErrorMessage(event.Result)
				errType := "tool.execution"
				if (childRun != nil && childRun.wasAborted()) || isAbortedToolError(errMsg, jsonValues(details)) {
					errType = "aborted"
				}
				contract.PublishTypedEvent("session.tool.failed", map[string]any{
					"sessionID":          in.child.ID,
					"assistantMessageID": turn.id,
					"id":                 event.ToolCallID,
					"error":              map[string]any{"type": errType, "message": errMsg},
					"metadata":           details,
					"executed":           true,
				})
				return nil
			}
			contract.PublishTypedEvent("session.tool.success", map[string]any{
				"sessionID":          in.child.ID,
				"assistantMessageID": turn.id,
				"id":                 event.ToolCallID,
				"metadata":           details,
				"content":            toolContentOf(event.Result),
				"executed":           true,
			})
			return nil
		case piagent.EventMessageEnd:
			if event.Message == nil {
				return nil
			}
			if emptyPending(event.Message) {
				return nil
			}
			stopped := childRun != nil && childRun.wasAborted()
			encoded, err := piagent.EncodeAgentMessage(event.Message)
			if err != nil {
				return err
			}
			entryID := newMessageID()
			payload := encoded
			if msg, ok := assistantOf(event.Message); ok {
				turn.closeOpenAgentTools(stopped)
				turn.finishStream()
				if turn.id != "" {
					entryID = turn.id
				}
				finalText.Reset()
				finalText.WriteString(messageText(msg))
				if msg.StopReason == piagent.StopError || msg.StopReason == piagent.StopAborted {
					runErr = fmt.Errorf("member %s: %s", msg.StopReason, msg.ErrorMessage)
				}
				cost := stepCostUSD(msg.Model, msg.Usage)
				payload = turn.stamped(finishedPayload(encoded, stopped), cost)
				if err := session.Append(in.db, in.child.ID, session.Entry{
					ID:      entryID,
					Type:    "message",
					Data:    payload,
					Created: time.Now().UnixMilli(),
				}); err != nil {
					return err
				}
				turn.appended = true
				costBudget.Add(cost)
				recordSessionUsage(in.db, in.child.ID, msg.Model, msg.Usage)
				contract.PublishTypedEvent("message.updated", map[string]any{
					"sessionID": in.child.ID,
					"role":      "assistant",
				})
				return nil
			}
			if err := session.Append(in.db, in.child.ID, session.Entry{
				ID:      entryID,
				Type:    "message",
				Data:    payload,
				Created: time.Now().UnixMilli(),
			}); err != nil {
				return err
			}
			contract.PublishTypedEvent("message.updated", map[string]any{
				"sessionID": in.child.ID,
				"role":      event.Message.Role(),
			})
			return nil
		default:
			// Events the member stream does not track.
		}
		return nil
	})

	if err := child.Prompt(runCtx, piagent.UserMessage{Content: piagent.UserText(in.req.Prompt)}); err != nil {
		runErr = err
	}

	// Propagate parent Stop cancellation so parent-interrupted members settle as "interrupted".
	if childRun != nil && !childRun.wasAborted() && ctx.Err() != nil && in.runs != nil && in.child.ParentID != "" {
		if parentRun := in.runs.active(in.child.ParentID); parentRun != nil && parentRun.wasAborted() {
			childRun.aborted.Store(true)
		}
	}
	aborted := childRun != nil && childRun.wasAborted()
	if aborted && !turn.appended && turn.id != "" {
		if encoded, encodeErr := piagent.EncodeAgentMessage(piagent.AssistantMessage{
			Content:      piagent.ContentList{},
			Model:        turn.model.ID,
			Provider:     string(turn.model.ProviderID),
			StopReason:   piagent.StopAborted,
			ErrorMessage: "Step interrupted",
			Timestamp:    time.Now().UnixMilli(),
		}); encodeErr == nil {
			_ = session.Append(in.db, in.child.ID, session.Entry{
				ID:      turn.id,
				Type:    "message",
				Data:    turn.stamped(finishedPayload(encoded, true), 0),
				Created: time.Now().UnixMilli(),
			})
		}
	}
	result := parseReport(finalText.String())
	result.TranscriptID = in.child.ID
	if runErr != nil {
		result.Status = "failed"
		result.Blocked = runErr.Error()
	}

	idleOutcome := "succeeded"
	idleFailure := ""
	switch {
	case aborted:
		idleOutcome = "interrupted"
	case runErr != nil:
		idleOutcome = "failed"
		idleFailure = runErr.Error()
	}
	idleID := newMessageID()
	finishedAt := time.Now().UnixMilli()
	_ = session.Append(in.db, in.child.ID, session.Entry{
		ID:      idleID,
		Type:    "idle",
		Data:    idleMarkerData(idleOutcome, idleFailure),
		Created: finishedAt,
	})
	_ = in.db.Model(&model.SessionModel{}).Where("id = ?", in.child.ID).Updates(map[string]any{
		"time_idle": finishedAt,
		"outcome":   idleOutcome,
	}).Error
	execData := map[string]any{"sessionID": in.child.ID}
	if aborted {
		execData["reason"] = "user"
	}
	if idleFailure != "" {
		execData = failureEvent(in.child.ID, idleFailure)
	}
	contract.PublishEvent(map[string]any{
		"type":    "session.execution." + idleOutcome,
		"id":      "evt_" + strings.TrimPrefix(idleID, "msg_"),
		"created": finishedAt,
		"data":    execData,
	})

	return result
}

// agentconfigScopeSkills is a group's skill clearance applied to what the
// workspace offers.
func agentconfigScopeSkills(directory string, clearance []string) []skills.Skill {
	all := skills.Merge(bundledskills.Bundled(), skills.LoadScoped(skillRoots(directory)))
	disabled := skills.ReadDisabled(utils.Current().Agent.DisabledSkillsFile())
	return skills.Only(skills.Filter(all, disabled), clearance)
}

// messageText is the prose of one assistant message.
func messageText(message piagent.AgentMessage) string {
	assistant, ok := message.(piagent.AssistantMessage)
	if !ok {
		return ""
	}

	var b strings.Builder
	for _, block := range assistant.Content {
		if text, ok := block.(piagent.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}
