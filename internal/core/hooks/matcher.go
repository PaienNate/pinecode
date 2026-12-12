package hooks

import (
	"fmt"
	"regexp"
	"strings"
)

// matcherAll matches every tool.
const matcherAll = "*"

// Matcher decides whether a hook applies to one event.
//
// It is a small expression language rather than a single literal because the
// useful hooks are broad: one audit script that watches `write|edit|apply_patch`
// is the common case, and spelling it as three config entries invites them to
// drift apart.
//
//	""        every event of this hook's type (the hook was configured without one)
//	"*"       the same
//	"shell"   exactly this tool
//	"a|b|c"   any of these tools
//	"/^mcp_/" regular expression, because a deployment names its MCP servers
//
// The empty string is the widest value, not the narrowest: a hook configured
// against `PreCompact` has no tool to name, and refusing it for that would make
// the event unusable.
type Matcher struct {
	source string
	// exact holds the literal names when the matcher is not a regex.
	exact map[string]struct{}
	// pattern is set when the matcher is a regular expression.
	pattern *regexp.Regexp
}

// ParseMatcher reads a matcher expression.
func ParseMatcher(expression string) (Matcher, error) {
	trimmed := strings.TrimSpace(expression)
	if trimmed == "" || trimmed == matcherAll {
		return Matcher{source: matcherAll}, nil
	}

	// A leading slash means a regular expression, so a tool whose name happens to
	// contain a pipe can still be matched literally.
	if strings.HasPrefix(trimmed, "/") {
		if !strings.HasSuffix(trimmed, "/") || len(trimmed) < 2 {
			return Matcher{}, fmt.Errorf("matcher %q: a regular expression must be written /.../", expression)
		}
		pattern, err := regexp.Compile(trimmed[1 : len(trimmed)-1])
		if err != nil {
			return Matcher{}, fmt.Errorf("matcher %q: %w", expression, err)
		}
		return Matcher{source: trimmed, pattern: pattern}, nil
	}

	exact := make(map[string]struct{})
	for _, part := range strings.Split(trimmed, "|") {
		name := strings.TrimSpace(part)
		if name == "" {
			return Matcher{}, fmt.Errorf("matcher %q has an empty alternative", expression)
		}
		exact[name] = struct{}{}
	}

	return Matcher{source: trimmed, exact: exact}, nil
}

// Matches reports whether the matcher covers a tool name.
//
// An event that is not a tool event passes an empty tool name. Such an event is
// matched by the wildcard matcher and by nothing else: a hook configured for
// `shell` must not fire on a compaction.
func (m Matcher) Matches(toolName string) bool {
	if m.pattern != nil {
		if toolName == "" {
			return false
		}
		return m.pattern.MatchString(toolName)
	}

	if len(m.exact) == 0 {
		// The wildcard. A tool event and a non-tool event both reach it.
		return true
	}

	if toolName == "" {
		return false
	}
	_, ok := m.exact[toolName]

	return ok
}

// String is the expression as configured, for logs and error messages.
func (m Matcher) String() string {
	if m.source == "" {
		return matcherAll
	}

	return m.source
}
