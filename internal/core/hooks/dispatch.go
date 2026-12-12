package hooks

import (
	"context"
	"strings"
)

// Set is the compiled hooks of one deployment, indexed by event.
//
// It is immutable once built, which is what lets a turn hold one and dispatch
// without synchronizing: a config reload builds a new Set rather than editing a
// live one, so a turn that is already running keeps the hooks it started with.
type Set struct {
	byEvent map[Event][]Matched
	runner  *Runner
}

// NewSet compiles a configured hook list.
//
// Every entry is validated here rather than when it first fires. A hook with a
// misspelled event, a broken matcher or no command is a configuration error, and
// the moment to say so is while the operator is looking at the config — not
// three days later, when the audit it was supposed to perform turns out to have
// never run.
func NewSet(configs []Config, runner *Runner) (*Set, error) {
	if runner == nil {
		runner = &Runner{}
	}

	set := &Set{byEvent: make(map[Event][]Matched, len(Events())), runner: runner}
	for _, cfg := range configs {
		matched, err := cfg.Compile()
		if err != nil {
			return nil, err
		}
		event := Event(cfg.Event)
		set.byEvent[event] = append(set.byEvent[event], matched)
	}

	return set, nil
}

// Empty reports whether no hook is configured, so a caller can skip the dispatch
// path entirely instead of walking an empty map on every tool call.
func (s *Set) Empty() bool {
	return s == nil || len(s.byEvent) == 0
}

// Count is how many hooks are configured for an event.
func (s *Set) Count(event Event) int {
	if s == nil {
		return 0
	}

	return len(s.byEvent[event])
}

// Dispatch runs every hook configured for an event, in configuration order, and
// merges their answers.
//
// Every matching hook runs even after one blocks. The alternative — stop at the
// first refusal — would make the result depend on config order, and an operator
// reordering two audit scripts would silently change which one is consulted. The
// merged answer is order-independent for the decision (any block blocks) and
// order-dependent only for the text, where configuration order is the reader's
// own.
func (s *Set) Dispatch(ctx context.Context, event Event, input Input) Decision {
	if s == nil {
		return Decision{}
	}

	hooks := s.byEvent[event]
	if len(hooks) == 0 {
		return Decision{}
	}

	input.Event = string(event)

	var decision Decision
	reasons := make([]string, 0, 1)
	contexts := make([]string, 0, 1)

	for _, hook := range hooks {
		if !hook.Matcher.Matches(input.ToolName) {
			continue
		}

		result := s.runner.Run(ctx, hook.Config, input)
		if result.Err != nil {
			// A hook that could not run has expressed no decision. Reporting it and
			// continuing is the only choice that keeps a broken audit script from
			// stopping the work it was watching.
			s.warnf("%v", result.Err)
			continue
		}

		if result.Blocked {
			decision.Block = true
			if reason := strings.TrimSpace(result.Reason); reason != "" {
				reasons = append(reasons, reason)
			}
			continue
		}

		if !result.Parsed {
			continue
		}

		if result.Output.Blocked() {
			decision.Block = true
			if reason := strings.TrimSpace(result.Output.Reason); reason != "" {
				reasons = append(reasons, reason)
			}
			continue
		}

		if extra := strings.TrimSpace(result.Output.AdditionalContext); extra != "" {
			contexts = append(contexts, extra)
		}
	}

	decision.Reason = strings.Join(reasons, "\n")
	decision.AdditionalContext = strings.Join(contexts, "\n\n")

	return decision
}

// warn reports a hook that could not run.
func (s *Set) warnf(format string, args ...any) {
	if s == nil || s.runner == nil || s.runner.Warn == nil {
		return
	}

	s.runner.Warn(format, args...)
}

// ValidateConfigs checks a configured hook list without building a set.
//
// A config reload calls this so a broken hook list is refused at save time, when
// the error is still attached to the editor that produced it.
func ValidateConfigs(configs []Config) error {
	for _, cfg := range configs {
		if _, err := cfg.Compile(); err != nil {
			return err
		}
	}

	return nil
}
