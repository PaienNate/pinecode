package tools

import (
	"fmt"
	"sort"
	"strings"
	"time"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/workspace/codemode"
	"auth/internal/workspace/tooling"
	"auth/internal/workspace/tools/canvastool"
	"auth/internal/workspace/tools/fs"
	"auth/internal/workspace/tools/history"
	lsptool "auth/internal/workspace/tools/lsp"
	"auth/internal/workspace/tools/memorytool"
	"auth/internal/workspace/tools/mqtttool"
	"auth/internal/workspace/tools/plan"
	"auth/internal/workspace/tools/question"
	"auth/internal/workspace/tools/redistool"
	"auth/internal/workspace/tools/shell"
	loadskills "auth/internal/workspace/tools/skills"
	"auth/internal/workspace/tools/sshtool"
	"auth/internal/workspace/tools/subagent"
	"auth/internal/workspace/tools/todo"
	"auth/internal/workspace/tools/web"

	// The MCP pool contributes tool sources to this loadout. It is imported for
	// that reason only: nothing else in this package knows MCP exists.
	mcpserver "auth/internal/workspace/mcp"
)

// builtinBuilders is every tool this build always has, in the order it is
// offered.
var builtinBuilders = []func() *tooling.Tool{
	// Reading.
	fs.ReadTool,
	fs.GlobTool,
	fs.GrepTool,
	fs.ListTool,
	// Writing. `write`, `edit` and `apply_patch` all change a file, so they
	// share one permission action.
	fs.WriteTool,
	fs.EditTool,
	fs.ApplyPatchTool,
	fs.MkdirTool,
	fs.MoveTool,
	fs.RemoveTool,
	fs.RmdirTool,
	fs.TouchTool,
	// Running.
	shell.ShellTool,
	// Pulling a catalogued skill into the turn.
	loadskills.SkillTool,
	// The session's own working plan; the reader sees it beside the composer.
	todo.WriteTool,
	// Reading a public page the workspace does not carry.
	web.WebFetchTool,
	// Putting a decision to the reader mid-turn.
	question.AskTool,
	// Semantic code intelligence via pooled host language servers (LSP).
	lsptool.GotoDefinitionTool,
	lsptool.FindReferencesTool,
	lsptool.DiagnosticsTool,
	lsptool.RenameTool,
}

// planToolNames are offered only while plan mode is active, so ordinary
// sessions do not carry a `propose` tool they cannot use.
var planToolNames = []string{"propose"}

// searchToolNames are offered when web search is configured on the face.
var searchToolNames = []string{"websearch"}

// jobToolNames are offered when a session has a background job manager.
var jobToolNames = []string{"job"}

// historyToolNames are offered when session history search/read is available.
var historyToolNames = []string{"session_search", "session_read"}

// memoryToolNames are offered when long-term memory is enabled.
var memoryToolNames = []string{"memory_search", "memory_read", "memory_note", "memory_edit"}

// sshToolNames are offered when the managed SSH workspace is available.
var sshToolNames = sshtool.ToolNames()

// redisToolNames are offered when the Redis toolbox feature is enabled.
var redisToolNames = redistool.ToolNames()

// mqttToolNames are offered when the MQTT toolbox feature is enabled.
var mqttToolNames = mqtttool.ToolNames()

// canvasToolNames are offered only to a session with a canvas, but they exist in
// every build. A face may name them for a role that is never given a canvas
// session: refusing the face would be rejecting a typo that is not one.
var canvasToolNames = []string{"canvas_show", "canvas_inspect"}

// delegatedToolNames are attached by the caller rather than built here: the
// delegation tool needs a team and a session store, neither of which this package
// has. They are real names all the same, so a face may name them.
var delegatedToolNames = []string{subagent.ToolName}

// codemodeToolNames are offered when Codemode is active (`mcp` or `full`).
var codemodeToolNames = []string{codemode.SearchToolName, codemode.ExecuteToolName}

// KnownToolNames is every built-in tool name this build can offer.
//
// It is the superset across sessions, not what a particular turn gets: this
// answers "is that a real tool", which is the question a face validation asks,
// and a session without a canvas still has the two canvas tools in the source.
func KnownToolNames() []string {
	names := make([]string, 0, len(builtinBuilders)+len(planToolNames)+len(searchToolNames)+len(jobToolNames)+len(historyToolNames)+len(memoryToolNames)+len(sshToolNames)+len(redisToolNames)+len(mqttToolNames)+len(canvasToolNames)+len(delegatedToolNames)+len(codemodeToolNames))
	for _, build := range builtinBuilders {
		names = append(names, build().Definition.Name)
	}
	names = append(names, planToolNames...)
	names = append(names, searchToolNames...)
	names = append(names, jobToolNames...)
	names = append(names, historyToolNames...)
	names = append(names, memoryToolNames...)
	names = append(names, sshToolNames...)
	names = append(names, redisToolNames...)
	names = append(names, mqttToolNames...)
	names = append(names, canvasToolNames...)
	names = append(names, delegatedToolNames...)
	names = append(names, codemodeToolNames...)
	sort.Strings(names)

	return names
}

// ValidateFace reports the names in a restricted face that this build cannot
// produce.
//
// A restricted face is written by hand — in code today, in a config file
// tomorrow — so a name in it can be a typo or a tool that was renamed. Silently
// dropping such a name is the worst of all outcomes: the face is narrower than
// whoever wrote it believes, and nothing anywhere says so. A role that was
// promised a tool simply never gets it, and the first symptom is a model
// improvising with a tool it was not meant to have.
//
// An unrestricted face (nil Tools) has nothing to validate.
func ValidateFace(face Face) error {
	if face.Tools == nil {
		return nil
	}

	known := make(map[string]struct{}, len(builtinBuilders)+len(canvasToolNames)+len(delegatedToolNames))
	for _, name := range KnownToolNames() {
		known[name] = struct{}{}
	}

	var unknown []string
	for _, name := range face.Tools {
		if _, ok := known[name]; ok {
			continue
		}
		unknown = append(unknown, name)
	}
	if len(unknown) == 0 {
		return nil
	}

	return fmt.Errorf("tool face names unknown tool %s; this build offers: %s",
		quoteAll(unknown), strings.Join(KnownToolNames(), ", "))
}

// quoteAll renders names the way an error message reads best.
func quoteAll(names []string) string {
	if len(names) == 1 {
		return fmt.Sprintf("%q", names[0])
	}

	quoted := make([]string, 0, len(names))
	for _, name := range names {
		quoted = append(quoted, fmt.Sprintf("%q", name))
	}

	return strings.Join(quoted, ", ")
}

// Loadout is every tool this server exposes, in a stable order.
//
// The set is deliberately small: a tool nobody can approve, or one that needs a
// runtime this server does not have, would only give the model something to fail
// with.
//
// face is what the caller offers: an unrestricted face (Tools nil) is every
// built-in tool plus every MCP tool the workspace declares, which is what an
// ordinary session gets; a restricted face is exactly the tools it names plus
// the MCP picks it names. The restricted shape exists because a role's tool face
// is meant to be a property of the code (see agent.LeaderTools), not something a
// prompt asks the model to respect.
func Loadout(env *tooling.Env, face Face) []piagent.AgentTool {
	registry := tooling.NewRegistry()
	for _, build := range builtinBuilders {
		registry.Register(build())
	}

	if face.WebSearch != nil {
		registry.Register(face.WebSearch)
	}

	if env != nil && env.PlanMode {
		registry.Register(plan.ProposeTool())
	}

	if env != nil && env.Jobs != nil {
		registry.Register(shell.JobTool())
	}

	if env != nil && env.SearchSessions != nil {
		registry.Register(history.SessionSearchTool())
	}
	if env != nil && env.ReadSession != nil {
		registry.Register(history.SessionReadTool())
	}

	if env != nil && env.Memory != nil {
		registry.Register(memorytool.SearchTool())
		registry.Register(memorytool.ReadTool())
		registry.Register(memorytool.NoteTool())
		registry.Register(memorytool.EditTool())
	}

	if env != nil && env.SSH != nil {
		for _, t := range sshtool.AllTools() {
			registry.Register(t)
		}
	}

	if env != nil && env.Redis != nil {
		for _, t := range redistool.AllTools() {
			registry.Register(t)
		}
	}

	if env != nil && env.MQTT != nil {
		for _, t := range mqtttool.AllTools() {
			registry.Register(t)
		}
	}

	if env != nil && env.CanvasSession != "" {
		registry.Register(canvastool.ShowTool())
		registry.Register(canvastool.InspectTool())
	}

	var allowed map[string]bool
	if face.Tools != nil {
		allowed = make(map[string]bool, len(face.Tools))
		for _, name := range face.Tools {
			allowed[name] = true
		}
	}

	tools := make([]piagent.AgentTool, 0, 16)
	for _, definition := range registry.AllToolDefinitions() {
		if allowed != nil && !allowed[definition.Name] {
			continue
		}
		tool, ok := registry.Get(definition.Name)
		if !ok {
			continue
		}
		tools = append(tools, &Tool{Tool: tool, Env: env})
	}

	// The MCP servers of this workspace contribute their tools to the same list.
	// They are not registered in the registry above and have no second execution
	// path: each one is an AgentTool like any other, which is what keeps the loop
	// from knowing where a tool came from.
	//
	// A restricted face never gains them implicitly: an MCP server declares its
	// own tools, and one of them may write files, so a role that named no tool
	// must not receive a stranger's tool either. The picks name the exception,
	// tool by tool.
	var mcpTools []piagent.AgentTool
	if env != nil {
		switch {
		case allowed == nil:
			mcpTools = mcpserver.Tools(mcpserver.Shared(), env.CWD, env)
		case len(face.MCP) > 0:
			mcpTools = mcpserver.ToolsWithin(mcpserver.Shared(), env.CWD, env, face.MCP)
		}
	}

	if env != nil && codemode.NormalizeMode(env.CodeMode) != codemode.ModeOff {
		var cmOpts codemode.Options
		if env.CodeModeTimeoutSeconds > 0 {
			cmOpts.Timeout = time.Duration(env.CodeModeTimeoutSeconds) * time.Second
		}
		if env.CodeModeMemoryLimitMB > 0 {
			cmOpts.MemoryLimitBytes = int64(env.CodeModeMemoryLimitMB) << 20
		}
		if wrapped, ok := codemode.WrapLoadout(env.CodeMode, tools, mcpTools, env, cmOpts); ok {
			return wrapped
		}
	}

	if len(mcpTools) > 0 {
		const maxTotalLoadoutTools = 128
		seen := make(map[string]struct{}, len(tools)+len(mcpTools))
		for _, existing := range tools {
			seen[existing.Name()] = struct{}{}
		}
		for _, mt := range mcpTools {
			if len(tools) >= maxTotalLoadoutTools {
				break
			}
			name := mt.Name()
			if _, dup := seen[name]; dup {
				continue
			}
			seen[name] = struct{}{}
			tools = append(tools, mt)
		}
	}

	return tools
}
