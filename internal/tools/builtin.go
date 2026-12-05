package tools

import (
	"auth/internal/piagent"
	"auth/internal/tooling"
	"auth/internal/tools/fs"
	"auth/internal/tools/question"
	"auth/internal/tools/shell"
	loadskills "auth/internal/tools/skills"
	"auth/internal/tools/todo"
	"auth/internal/tools/web"

	// The MCP pool contributes tool sources to this loadout. It is imported for
	// that reason only: nothing else in this package knows MCP exists.
	mcpserver "auth/internal/mcp"
)

// Loadout is every tool this server exposes, in a stable order.
//
// The set is deliberately small: a tool nobody can approve, or one that needs a
// runtime this server does not have, would only give the model something to fail
// with.
func Loadout(env *tooling.Env) []piagent.AgentTool {
	registry := tooling.NewRegistry()
	for _, build := range []func() *tooling.Tool{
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
	} {
		registry.Register(build())
	}

	tools := make([]piagent.AgentTool, 0, 16)
	for _, definition := range registry.AllToolDefinitions() {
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
	if env != nil {
		tools = append(tools, mcpserver.Tools(mcpserver.Shared(), env.CWD, env)...)
	}

	return tools
}
