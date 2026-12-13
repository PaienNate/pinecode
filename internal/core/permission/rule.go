// Package permission decides whether a tool call may run without asking.
//
// The model is the one the web UI renders: an action and the resources it
// touches, matched against an ordered ruleset where the last match wins. A call
// the ruleset does not settle is asked, which is what keeps a tool from acting
// on its own the first time it does something new.
package permission

import (
	"path"
	"strings"
)

// Effect is what a rule decides about a call.
type Effect string

const (
	// Allow runs the call without asking.
	Allow Effect = "allow"
	// Deny refuses the call; the model is told why.
	Deny Effect = "deny"
	// Ask stops and waits for the reader.
	Ask Effect = "ask"
)

// Rule settles one action on the resources it matches.
//
// Both fields are wildcard patterns, so a rule covers a class of calls rather
// than one path: `shell` with `go test*` approves test runs of any package.
type Rule struct {
	Action   string
	Resource string
	Effect   Effect
}

// Ruleset is evaluated last match first.
type Ruleset []Rule

// Default is the policy every turn starts from.
//
// In-workspace reads, edits and shell commands run without prompting (matching
// OpenCode's default agent experience). Paths reaching outside the working
// directory (`external_directory`) and unlisted actions (such as MCP tools)
// still ask, and operator-configured rules or an explicit permissionMode can
// tighten any action back to ask or deny.
//
// There is deliberately no catch-all rule: Evaluate already answers Ask when
// nothing matches, and a catch-all written last would win over every rule
// before it.
func Default() Ruleset {
	return Ruleset{
		{Action: "read", Resource: "*", Effect: Allow},
		{Action: "edit", Resource: "*", Effect: Allow},
		{Action: "shell", Resource: "*", Effect: Allow},
		{Action: "external_directory", Resource: "*", Effect: Ask},
		// The session's own bookkeeping: a todo list and a question reach no
		// file, no command and no network, so a reader approving them would be
		// clicking through their own conversation.
		{Action: "todowrite", Resource: "*", Effect: Allow},
		{Action: "question", Resource: "*", Effect: Allow},
		// The Codemode JS runtime itself has zero I/O or network capability;
		// every inner tool call (`edit`, `shell`, MCP, etc.) is checked
		// individually against the active permission policy.
		{Action: "execute", Resource: "*", Effect: Allow},
		// Long-term memory notes/edits are local, reversible (shadow layer),
		// and redact secrets before persistence.
		{Action: "memory", Resource: "*", Effect: Allow},
	}
}

// Policy is the rules a turn is judged by: the operator's rules, with the
// project's saved approvals settling what those leave open.
//
// The two layers are separate on purpose. A saved approval is a click, so it may
// turn an ask into an allow; it must never overrule a verdict the operator
// configured, which is what appending it to one flat list would do.
type Policy struct {
	Base  Ruleset
	Saved Ruleset
}

// NewPolicy pairs the configured rules with the project's saved approvals.
func NewPolicy(base Ruleset, saved Ruleset) Policy {
	return Policy{Base: base, Saved: saved}
}

// Evaluate returns the effect for one call.
func (p Policy) Evaluate(action, resource string) Effect {
	normalized := normalizeResource(action, resource)
	if effect := p.Base.Evaluate(action, normalized); effect != Ask {
		return effect
	}

	for index := len(p.Saved) - 1; index >= 0; index-- {
		rule := p.Saved[index]
		if wildcard(rule.Action, action) && wildcard(normalizePattern(action, rule.Resource), normalized) {
			return rule.Effect
		}
	}

	return Ask
}

// EvaluateAll folds every resource of one call, strictest verdict first.
func (p Policy) EvaluateAll(action string, resources []string) Effect {
	if len(resources) == 0 {
		return p.Evaluate(action, "")
	}

	effect := Allow
	for _, resource := range resources {
		switch p.Evaluate(action, resource) {
		case Deny:
			return Deny
		case Ask:
			effect = Ask
		default:
			// Unlisted effects fall through to the caller's default.
		}
	}

	return effect
}

// Evaluate returns the effect for one call.
func (set Ruleset) Evaluate(action, resource string) Effect {
	normalized := normalizeResource(action, resource)
	for index := len(set) - 1; index >= 0; index-- {
		rule := set[index]
		if wildcard(rule.Action, action) && wildcard(normalizePattern(action, rule.Resource), normalized) {
			return rule.Effect
		}
	}

	return Ask
}

func isPathAction(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "read", "edit", "write", "glob", "grep", "list", "external_directory":
		return true
	default:
		return false
	}
}

func normalizeResource(action, resource string) string {
	if !isPathAction(action) || resource == "" || resource == "*" {
		return resource
	}
	if strings.HasPrefix(resource, "local://") {
		return resource
	}
	cleaned := path.Clean(strings.ReplaceAll(resource, "\\", "/"))
	cleaned = strings.TrimPrefix(cleaned, "./")
	return cleaned
}

func normalizePattern(action, pattern string) string {
	if !isPathAction(action) || pattern == "" || pattern == "*" {
		return pattern
	}
	if strings.HasPrefix(pattern, "local://") {
		return pattern
	}
	normalized := strings.ReplaceAll(pattern, "\\", "/")
	normalized = strings.TrimPrefix(normalized, "./")
	return normalized
}

// EvaluateAll folds every resource of one call.
//
// The strictest verdict wins: one denied resource denies the call, and one
// unanswered resource keeps it asking even when the rest are allowed.
func (set Ruleset) EvaluateAll(action string, resources []string) Effect {
	if len(resources) == 0 {
		return set.Evaluate(action, "")
	}

	effect := Allow
	for _, resource := range resources {
		switch set.Evaluate(action, resource) {
		case Deny:
			return Deny
		case Ask:
			effect = Ask
		default:
			// Unlisted effects fall through to the caller's default.
		}
	}

	return effect
}

// wildcard reports whether value matches pattern, where `*` stands for any run
// of characters and `?` for exactly one.
//
// A trailing " *" matches both arguments after whitespace and the bare prefix
// itself, so "git status *" matches both "git status -s" and "git status"
// without matching "git status2".
func wildcard(pattern, value string) bool {
	// Collapse the common case: an exact or wholesale pattern.
	if pattern == "*" {
		return true
	}
	if strings.HasSuffix(pattern, " *") {
		prefix := strings.TrimSuffix(pattern, " *")
		if prefix != "" {
			if !strings.ContainsAny(prefix, "*?") {
				return value == prefix || strings.HasPrefix(value, prefix+" ") || strings.HasPrefix(value, prefix+"\t")
			}
			if matchWildcard(prefix, value) {
				return true
			}
		}
	}
	if !strings.ContainsAny(pattern, "*?") {
		return pattern == value
	}

	return matchWildcard(pattern, value)
}

// matchWildcard walks the pattern and the value together, backtracking to the
// last `*` when a literal stops matching.
func matchWildcard(pattern, value string) bool {
	patternIndex, valueIndex := 0, 0
	starIndex, starValue := -1, 0

	for valueIndex < len(value) {
		switch {
		case patternIndex < len(pattern) && (pattern[patternIndex] == value[valueIndex] || pattern[patternIndex] == '?'):
			patternIndex++
			valueIndex++
		case patternIndex < len(pattern) && pattern[patternIndex] == '*':
			starIndex = patternIndex
			starValue = valueIndex
			patternIndex++
		case starIndex >= 0:
			// The last `*` takes one more character and matching resumes after it.
			patternIndex = starIndex + 1
			starValue++
			valueIndex = starValue
		default:
			return false
		}
	}

	for patternIndex < len(pattern) && pattern[patternIndex] == '*' {
		patternIndex++
	}

	return patternIndex == len(pattern)
}
