package mcp

import "auth/internal/workspace/tooling"

// Pick is a tooling.Pick.
//
// The alias exists so a pick parsed out of the config is the very value that
// filters a catalog here: no conversion in between, no second spelling of
// "server/tool" that could drift from the one an operator writes.
type Pick = tooling.Pick

// pickTools keeps the declarations the picks name, in the order the pool
// reported them.
//
// It runs before any tool name is composed, which is what keeps the whitelist on
// the pair the server actually declared.
func pickTools(infos []ToolInfo, picks []Pick) []ToolInfo {
	if len(picks) == 0 {
		return nil
	}

	out := make([]ToolInfo, 0, len(infos))
	for _, info := range infos {
		for _, pick := range picks {
			if pick.Matches(info.Server, info.Name) {
				out = append(out, info)
				break
			}
		}
	}
	return out
}
