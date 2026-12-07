package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"gorm.io/gorm"

	"auth/internal/agent"
	"auth/internal/agentconfig"
	"auth/internal/llm"
	"auth/internal/permission"
	"auth/internal/piagent"
	"auth/internal/piagentcoddy"
	"auth/internal/prompts"
	"auth/internal/skills"
	"auth/internal/tooling"
	"auth/internal/tools"
	"auth/internal/tools/subagent"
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
		providerRow, apiModel, err := resolveTeamModel(providers, member.Model)
		if err != nil {
			return subagent.Result{Status: "blocked", Blocked: err.Error()}, nil
		}

		encodedModel, err := json.Marshal(map[string]string{"providerID": providerRow.ID, "modelID": apiModel})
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

		canvasSession := ""
		if directory == row.Directory {
			if root, rootErr := d.fileRoot(directory); rootErr == nil {
				root.Close()
				canvasSession = parentID
			}
		}
		memberCtx, cancel := memberContext(ctx, time.Duration(member.TimeoutSeconds)*time.Second)
		defer cancel()
		result := runMember(memberCtx, memberRun{
			canvasSession: canvasSession,
			db:            db,
			child:         child,
			providerRow:   providerRow,
			apiModel:      apiModel,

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
	canvasSession string
	db            *gorm.DB
	child         *model.SessionModel
	providerRow   model.ProviderModel
	apiModel      string
	directory     string
	projectID     string
	req           subagent.Request
	team          agentconfig.Team
}

// runMember runs one member turn and folds the outcome into a report.
func runMember(ctx context.Context, in memberRun) subagent.Result {
	settings, _ := utils.Current().Agent.ModelSettingsFor(modelReference(in.providerRow, in.apiModel))
	streamProvider, err := llm.NewProvider(providerInputFromRow(in.providerRow, in.apiModel, settings))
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
	resolver.seed(currentModel, streamProvider)

	picks, err := tooling.ParsePicks(in.team.Staff.Scope.MCP)
	if err != nil {
		return subagent.Result{Status: "blocked", Blocked: err.Error(), TranscriptID: in.child.ID}
	}
	toolEnv := &tooling.Env{SessionID: in.child.ID, CWD: in.directory, CanvasSession: in.canvasSession, Shell: agentConfig().Shell.Command}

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
	systemPrompt, err := agent.SystemPrompt(agent.SystemPromptRequest{
		Role:      agent.RoleStaff,
		Templates: templates,
		Data: prompts.TemplateData{
			CWD:      in.directory,
			OS:       prompts.OSName(runtime.GOOS),
			Shell:    prompts.ShellName(agentConfig().Shell.Command),
			Language: prompts.LanguageLabel(preferredLanguage(ctx)),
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

	loadout := tools.Loadout(toolEnv, face)
	systemPrompt = promptWithCatalog(systemPrompt, loadout, skills.Catalog(available))
	policy := permissionSet(in.db, in.projectID)
	child := piagent.NewAgent(piagent.AgentOptions{
		SessionID: in.child.ID,
		Validate:  tools.Validator{},
		BeforeToolCall: func(ctx context.Context, call piagent.BeforeToolCallContext) (piagent.BeforeToolCallResult, error) {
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
		StreamFn: piagentcoddy.NewStreamFn(resolver.Resolve),
		InitialState: &piagent.AgentInitialState{
			SystemPrompt: systemPrompt,
			Model:        currentModel,
		},
	})
	child.SetTools(loadout)

	var finalText strings.Builder
	var runErr error

	child.Subscribe(func(_ context.Context, event piagent.AgentEvent) error {
		if event.Type != piagent.EventMessageEnd || event.Message == nil {
			return nil
		}
		if msg, ok := event.Message.(piagent.AssistantMessage); ok {
			finalText.Reset()
			finalText.WriteString(messageText(msg))
			if msg.StopReason == piagent.StopError || msg.StopReason == piagent.StopAborted {
				runErr = fmt.Errorf("member %s: %s", msg.StopReason, msg.ErrorMessage)
			}
		}
		encoded, err := piagent.EncodeAgentMessage(event.Message)
		if err != nil {
			return err
		}
		return session.Append(in.db, in.child.ID, session.Entry{ID: newMessageID(), Type: "message", Data: encoded})
	})

	if err := child.Prompt(ctx, piagent.UserMessage{Content: piagent.UserText(in.req.Prompt)}); err != nil {
		runErr = err
	}

	result := parseReport(finalText.String())
	result.TranscriptID = in.child.ID
	if runErr != nil {
		result.Status = "failed"
		result.Blocked = runErr.Error()
	}

	return result
}

// agentconfigScopeSkills is a group's skill clearance applied to what the
// workspace offers.
func agentconfigScopeSkills(directory string, clearance []string) []skills.Skill {
	all := skills.Merge(skills.Bundled(), skills.LoadScoped(skillRoots(directory)))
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
