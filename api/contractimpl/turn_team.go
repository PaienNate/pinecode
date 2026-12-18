package contractimpl

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"

	agentpkg "auth/internal/core/agent"
	"auth/internal/host/agentconfig"
	"auth/internal/workspace/tooling"
	"auth/internal/workspace/tools"
	"auth/internal/workspace/tools/subagent"
	"auth/model"
	"auth/service/provider"
)

// teamTurn is what a cadre team changes about one lead turn: the tool face its
// seat gets, the skills its group may load, the roster it reads, and the
// delegation tool that reaches its members.
type teamTurn struct {
	Team   agentconfig.Team
	Face   tools.Face
	Roster []agentpkg.StaffEntry
	Tool   subagent.Runner
}

// resolveTeamTurn resolves the team a session runs on.
//
// Only an explicitly single-model session gets the unrestricted tool face.
func (d Deps) resolveTeamTurn(db *gorm.DB, row *model.SessionModel) (*teamTurn, error) {
	name := strings.TrimSpace(row.Team)
	if name == "" {
		return nil, nil
	}

	team, ok := agentConfig().Team(name)
	if !ok {
		return nil, humaNotFound("team not found: " + name)
	}

	picks, err := tooling.ParsePicks(team.Leadership.Scope.MCP)
	if err != nil {
		return nil, fmt.Errorf("team %s: %w", name, err)
	}

	providers, err := provider.List(db)
	if err != nil {
		return nil, err
	}

	roster := make([]agentpkg.StaffEntry, 0, len(team.Staff.Members))
	for _, member := range team.Staff.Members {
		info := memberInfo(providers, member, agentpkg.StaffTools())
		roster = append(roster, agentpkg.StaffEntry{
			Model:     member.Model,
			NetTokens: int(info.NetTokens), Estimated: info.WindowEstimated,
			Price: formatPrice(info.PriceInput),
		})
	}

	// The leadership face is a hand-written list in another package. Validating it
	// here is what turns a renamed tool from "the lead quietly lost a capability"
	// into a refused turn that names the offender.
	face := tools.Face{Tools: agentpkg.LeaderTools(), MCP: picks}
	if err := tools.ValidateFace(face); err != nil {
		return nil, fmt.Errorf("team %s: %w", name, err)
	}

	return &teamTurn{
		Team:   team,
		Face:   face,
		Roster: roster,
		Tool:   d.subagentTool(db, row, team),
	}, nil
}

// An unpriced model may still be a paid remote endpoint.
func formatPrice(price *float64) string {
	if price == nil {
		return "价格未知"
	}
	return fmt.Sprintf("$%g/M", *price)
}

// delegationTool adapts the member tool to the agent's tool interface.
type memberTool struct {
	*tools.Tool
	run subagent.Runner
}

func delegationTool(run subagent.Runner, env *tooling.Env) *memberTool {
	return &memberTool{Tool: &tools.Tool{Tool: subagent.Tool(run), Env: env}, run: run}
}

type subagentProgressKey struct{}

func withSubagentProgress(ctx context.Context, fn func(sessionID, status string)) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, subagentProgressKey{}, fn)
}

func emitSubagentProgress(ctx context.Context, sessionID, status string) {
	if fn, ok := ctx.Value(subagentProgressKey{}).(func(string, string)); ok && fn != nil {
		fn(sessionID, status)
	}
}

func (t *memberTool) Execute(ctx context.Context, _ piagent.ToolCall, args json.RawMessage, onUpdate piagent.ToolUpdateFunc) (piagent.AgentToolResult, error) {
	if onUpdate != nil {
		ctx = withSubagentProgress(ctx, func(sessionID, status string) {
			if encoded, err := json.Marshal(map[string]string{
				"sessionID": sessionID,
				"status":    status,
			}); err == nil {
				onUpdate(piagent.AgentToolResult{Details: encoded})
			}
		})
	}
	report, err := t.run.Run(ctx, args)
	if err != nil {
		return piagent.AgentToolResult{}, err
	}
	result := piagent.AgentToolResult{Content: piagent.ContentList{piagent.TextContent{Text: subagent.Envelope(report)}}}
	if report.TranscriptID != "" {
		status := "completed"
		if report.Status == "failed" {
			status = "failed"
		}
		result.Details, err = json.Marshal(map[string]string{
			"sessionID": report.TranscriptID,
			"status":    status,
		})
	}
	return result, err
}
