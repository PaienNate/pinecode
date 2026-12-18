package contractimpl

import (
	"context"
	"encoding/json"
	"log"
	"strings"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/core/hooks"
	"auth/internal/workspace/tooling"
)

// turnHooks compiles the operator's hook list for one turn.
//
// The set is built per turn rather than cached because a turn must run under the
// configuration it started with: a reload mid-turn builds a new set for the next
// turn instead of changing the rules under a call that is already running.
//
// A set that does not compile yields nil and a logged error. That is not the
// same as "allow everything silently" — the configuration is validated when it
// loads (see agentconfig), so reaching this branch means the in-memory config was
// built by something other than the loader, and refusing every tool call would
// take the whole session down over a hook.
func turnHooks(dir string) *hooks.Set {
	base := agentConfig().Hooks
	pluginHooks := getActivePluginsManager().Hooks(dir)
	if len(base) == 0 && len(pluginHooks) == 0 {
		return nil
	}

	configs := make([]hooks.Config, 0, len(base)+len(pluginHooks))
	configs = append(configs, base...)
	configs = append(configs, pluginHooks...)

	set, err := hooks.NewSet(configs, &hooks.Runner{Warn: func(format string, args ...any) {
		log.Printf("hook: "+format, args...)
	}})
	if err != nil {
		log.Printf("hook configuration is invalid, running this turn without hooks: %v", err)

		return nil
	}

	return set
}

// hookInput is the observable state one event hands a hook.
func hookInput(ctx context.Context, sessionID, directory, toolName string, args json.RawMessage) hooks.Input {
	input := hooks.Input{
		SessionID:  sessionID,
		ProjectDir: directory,
		ToolName:   toolName,
		ToolInput:  args,
	}

	return input
}

// refusedByHook reports whether an operator hook refused this event, and why.
//
// The reason is written for the model, because the model is what has to do
// something different next: "the reader declined" teaches it nothing a hook has
// not already said better.
func refusedByHook(ctx context.Context, set *hooks.Set, event hooks.Event, input hooks.Input) (bool, string) {
	if set.Empty() {
		return false, ""
	}

	decision := set.Dispatch(ctx, event, input)
	if decision.Allowed() {
		return false, ""
	}

	reason := strings.TrimSpace(decision.Reason)
	if reason == "" {
		reason = "An operator hook refused this call. Do not repeat it; ask what to do instead."
	}

	return true, reason
}

// addHookContext appends what an operator hook wanted to say beside a tool
// result.
//
// It goes on the end of the result rather than into its own message, so a hook
// cannot change the shape of the transcript: the tool call and its answer stay one
// exchange, which is what the provider's tool-use protocol requires. A hook's note
// is therefore readable by the model without ever becoming part of the record.
const maxHookContextBytes = 16 * 1024

func addHookContext(result piagent.AfterToolCallResult, extra string) piagent.AfterToolCallResult {
	extra = strings.TrimSpace(extra)
	if extra == "" {
		return result
	}
	if len(extra) > maxHookContextBytes {
		cut := tooling.SafeUTF8Prefix(extra, maxHookContextBytes)
		extra = strings.TrimRight(extra[:cut], "\r\n") + "\n...[hook context truncated]"
	}

	block := piagent.TextContent{Text: "\n\n<hook-context>\n" + extra + "\n</hook-context>"}
	if len(result.Content) == 0 {
		result.Content = piagent.ContentList{block}
		return result
	}

	content := make(piagent.ContentList, 0, len(result.Content)+1)
	content = append(content, result.Content...)
	content = append(content, block)
	result.Content = content

	return result
}
