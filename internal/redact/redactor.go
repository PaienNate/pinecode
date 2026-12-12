// Package redact scrubs live credentials and secret-shaped tokens from tool
// outputs, LLM wire messages, and exported logs so sensitive values never leak
// to external model providers or persisted session transcripts.
package redact

import (
	"encoding/base64"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const (
	minKnownSecretLen   = 8
	minVariantSecretLen = 12
)

// SecretEntry names one known runtime secret to scrub whenever it appears.
type SecretEntry struct {
	Name  string
	Value string
}

type needle struct {
	literal     string
	replacement string
}

type regexRule struct {
	re          *regexp.Regexp
	replacement string
	// groupReplace preserves prefix capture group 1 when non-empty.
	preservePrefix bool
}

var staticRules = []regexRule{
	{
		re:          regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
		replacement: "[REDACTED:PRIVATE_KEY]",
	},
	{
		re:          regexp.MustCompile(`\bsk-(?:proj-|ant-api\d*-|ant-|live-|test-)?[A-Za-z0-9_-]{20,}\b`),
		replacement: "[REDACTED:API_KEY]",
	},
	{
		re:          regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
		replacement: "[REDACTED:AWS_ACCESS_KEY]",
	},
	{
		re:          regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9_]{20,}\b`),
		replacement: "[REDACTED:GITHUB_TOKEN]",
	},
	{
		re:          regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`),
		replacement: "[REDACTED:GITHUB_PAT]",
	},
	{
		re:          regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{16,}\b`),
		replacement: "[REDACTED:SLACK_TOKEN]",
	},
	{
		re:          regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
		replacement: "[REDACTED:GOOGLE_API_KEY]",
	},
	{
		re:             regexp.MustCompile(`(?i)\b(Bearer\s+)([A-Za-z0-9._~+/=-]{20,})`),
		replacement:    "[REDACTED:BEARER_TOKEN]",
		preservePrefix: true,
	},
	{
		re:             regexp.MustCompile(`(?i)((?:api[_-]?key|access[_-]?token|secret[_-]?key|client[_-]?secret|auth[_-]?token)\s*[:=]\s*["']?)([A-Za-z0-9._~+/=-]{16,})(["']?)`),
		replacement:    "[REDACTED:SECRET]",
		preservePrefix: true,
	},
}

// Redactor holds a thread-safe registry of active secrets (and their encoded
// variants) plus static token patterns.
type Redactor struct {
	mu      sync.RWMutex
	sources map[string][]SecretEntry
	needles []needle
}

var (
	defaultOnce     sync.Once
	defaultRedactor *Redactor
)

// Default returns the process-wide shared Redactor.
func Default() *Redactor {
	defaultOnce.Do(func() {
		defaultRedactor = New()
	})
	return defaultRedactor
}

// New creates an empty Redactor.
func New() *Redactor {
	return &Redactor{
		sources: make(map[string][]SecretEntry),
	}
}

// SetSource replaces the known secrets registered under source (for example
// "providers", "gateway", or "egress") and rebuilds the longest-first needle
// table. Retired secrets from previous updates to the same source can be
// cleared by passing nil/empty entries.
func (r *Redactor) SetSource(source string, entries []SecretEntry) {
	if r == nil {
		return
	}
	cleaned := make([]SecretEntry, 0, len(entries))
	for _, e := range entries {
		val := strings.TrimSpace(e.Value)
		if len(val) < minKnownSecretLen {
			continue
		}
		name := sanitizeSecretName(e.Name)
		cleaned = append(cleaned, SecretEntry{Name: name, Value: val})
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(cleaned) == 0 {
		delete(r.sources, source)
	} else {
		r.sources[source] = cleaned
	}
	r.rebuildLocked()
}

func (r *Redactor) rebuildLocked() {
	seen := make(map[string]string)
	add := func(lit, repl string) {
		if len(lit) < minKnownSecretLen {
			return
		}
		if _, exists := seen[lit]; !exists {
			seen[lit] = repl
		}
	}

	for _, list := range r.sources {
		for _, e := range list {
			repl := "[REDACTED:" + e.Name + "]"
			add(e.Value, repl)
			if len(e.Value) >= minVariantSecretLen {
				if q := url.QueryEscape(e.Value); q != e.Value {
					add(q, repl)
				}
				if p := url.PathEscape(e.Value); p != e.Value {
					add(p, repl)
				}
				b64Std := base64.StdEncoding.EncodeToString([]byte(e.Value))
				add(b64Std, repl)
				b64Raw := base64.RawStdEncoding.EncodeToString([]byte(e.Value))
				add(b64Raw, repl)
			}
		}
	}

	needles := make([]needle, 0, len(seen))
	for lit, repl := range seen {
		needles = append(needles, needle{literal: lit, replacement: repl})
	}
	// Longest needle first ensures compound tokens or encoded forms are replaced
	// before shorter substrings can partially match.
	sort.Slice(needles, func(i, j int) bool {
		if len(needles[i].literal) == len(needles[j].literal) {
			return needles[i].literal < needles[j].literal
		}
		return len(needles[i].literal) > len(needles[j].literal)
	})
	r.needles = needles
}

// RedactString scrubs all registered secrets and static secret patterns from s.
func (r *Redactor) RedactString(s string) string {
	if s == "" {
		return s
	}
	out := s
	if r != nil {
		r.mu.RLock()
		needles := r.needles
		r.mu.RUnlock()
		for _, n := range needles {
			if strings.Contains(out, n.literal) {
				out = strings.ReplaceAll(out, n.literal, n.replacement)
			}
		}
	}
	for _, rule := range staticRules {
		if !rule.preservePrefix {
			out = rule.re.ReplaceAllString(out, rule.replacement)
			continue
		}
		out = rule.re.ReplaceAllStringFunc(out, func(match string) string {
			sub := rule.re.FindStringSubmatch(match)
			if len(sub) < 3 {
				return rule.replacement
			}
			// Do not double-redact placeholders we already inserted.
			if strings.HasPrefix(sub[2], "[REDACTED:") || strings.HasPrefix(sub[2], "PINE_BROKER_") {
				return match
			}
			suffix := ""
			if len(sub) >= 4 {
				suffix = sub[3]
			}
			return sub[1] + rule.replacement + suffix
		})
	}
	return out
}

// RedactValue recursively scrubs strings inside nested JSON-like maps/slices.
func (r *Redactor) RedactValue(v any) any {
	switch val := v.(type) {
	case string:
		return r.RedactString(val)
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = r.RedactValue(item)
		}
		return out
	case []string:
		out := make([]string, len(val))
		for i, item := range val {
			out[i] = r.RedactString(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[k] = r.RedactValue(item)
		}
		return out
	default:
		return v
	}
}

func sanitizeSecretName(name string) string {
	name = strings.TrimSpace(strings.ToUpper(name))
	if name == "" {
		return "SECRET"
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	res := strings.Trim(b.String(), "_")
	if res == "" {
		return "SECRET"
	}
	if len(res) > 32 {
		res = res[:32]
	}
	return res
}
