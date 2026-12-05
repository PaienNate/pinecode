package contractimpl

import (
	"strings"
	"testing"

	"auth/internal/tooling"
	"auth/internal/tools"
)

// The model can only call what the prompt names. This guards the whole chain
// from the tool registry to the text the provider receives: a tool that is in
// the loadout but missing from the prompt is invisible to the model, and one
// named under a different name than the UI renders falls back to a generic row.
func TestSystemPromptListsTheRedesignedTools(t *testing.T) {
	env := &tooling.Env{CWD: t.TempDir()}
	prompt := systemPromptFor(tools.Loadout(env, tools.Face{}), "")

	for _, want := range []string{"`todowrite`", "`webfetch`", "`question`", "`list`", "`skill`"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the system prompt does not name %s:\n%s", want, prompt)
		}
	}

	// The names the session UI has no renderer for must be gone: a stale entry
	// teaches the model to call a tool that is not in the loadout.
	for _, gone := range []string{"`print_tree`", "`load_skill`"} {
		if strings.Contains(prompt, gone) {
			t.Errorf("the system prompt still names %s:\n%s", gone, prompt)
		}
	}
}
