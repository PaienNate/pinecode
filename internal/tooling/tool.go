package tooling

import (
	"context"


)

// Tool is a callable tool that the agent can invoke.
type Tool struct {
	// Definition is the schema exposed to the LLM.
	Definition Definition

	// RequiresPermission indicates the tool needs user approval.
	RequiresPermission bool

	// Execute runs the tool with the given JSON arguments.
	Execute func(ctx context.Context, argsJSON string, env *Env) (string, error)
}
