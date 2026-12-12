// Package shellpolicy parses shell commands with a pure-Go tree-sitter Bash
// grammar into two distinct security modes modeled after OpenAI Codex:
//
//   - Strict allow-mode decomposes only word-only commands joined by &&, ||, ;
//     or | and rejects redirects, subshells, command substitutions, variable
//     expansions, and control flow so chained hazards cannot bypass allow rules.
//   - Permissive danger-mode recursively inspects all nested commands (including
//     inside subshells, loops, and wrapper shells like `bash -c` or `sudo`) to
//     flag destructive POSIX and Windows commands before execution.
package shellpolicy

import (
	"strings"
	"sync"

	gotreesitter "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars/bash"
)

const (
	maxWrapperDepth = 8
	maxCommandBytes = 64 * 1024
)

// Command is one parsed shell invocation and its extracted literal argv tokens.
type Command struct {
	Raw  string
	Args []string
}

// Analysis summarizes the security classification of a shell command string.
type Analysis struct {
	Raw string
	// Strict is true when the command decomposed cleanly into word-only commands
	// joined only by &&, ||, ;, or | with no redirects, substitutions, or control flow.
	Strict bool
	// StrictCommands contains the top-level commands when Strict is true.
	StrictCommands []Command
	// AllCommands contains every literal command extracted in permissive danger-mode
	// (including commands inside subshells, loops, and wrapper shells).
	AllCommands []Command
	// Dangerous is true when any extracted command (or pipe pattern) matches the
	// destructive-command classifier.
	Dangerous    bool
	DangerReason string
	// Resources are the permission resources to evaluate against permission.Policy.
	Resources []string
	// SavePrefixes are safe, non-banned wildcard prefixes suitable for "Always allow".
	SavePrefixes []string
}

var (
	bashLangOnce sync.Once
	bashLang     *gotreesitter.Language
)

func bashLanguage() *gotreesitter.Language {
	bashLangOnce.Do(func() {
		bashLang = bash.Language()
	})
	return bashLang
}

// Analyze inspects command in both strict allow-mode and permissive danger-mode.
func Analyze(command string) Analysis {
	trimmed := strings.TrimSpace(command)
	res := Analysis{Raw: trimmed}
	if trimmed == "" {
		return res
	}
	if len(trimmed) > maxCommandBytes {
		res.Resources = []string{trimmed}
		res.Dangerous = true
		res.DangerReason = "command exceeds safe AST inspection limit"
		return res
	}

	strictCmds, ok := ParseStrictSequence(trimmed)
	if ok && len(strictCmds) > 0 {
		res.Strict = true
		res.StrictCommands = strictCmds
	}

	res.AllCommands = ExtractLiteralCommands(trimmed, maxWrapperDepth)
	if danger, reason := classifyDanger(trimmed, res.AllCommands); danger {
		res.Dangerous = true
		res.DangerReason = reason
	}

	if res.Strict {
		res.Resources = make([]string, 0, len(res.StrictCommands))
		for _, c := range res.StrictCommands {
			res.Resources = append(res.Resources, c.Raw)
		}
		if !res.Dangerous {
			seen := make(map[string]bool, len(res.StrictCommands))
			for _, c := range res.StrictCommands {
				prefix, safe := SuggestSavePrefix(c.Args)
				if !safe || seen[prefix] {
					continue
				}
				seen[prefix] = true
				res.SavePrefixes = append(res.SavePrefixes, prefix)
			}
		}
	} else {
		// Non-strict commands (redirects, substitutions, loops, subshells) must
		// evaluate as one opaque resource and never generate broad prefix rules.
		res.Resources = []string{trimmed}
	}

	return res
}

// ParseStrictSequence parses command in strict allow-mode. It returns false if
// the AST contains syntax errors, redirects, variable/command substitutions,
// subshells, control flow, or non-literal tokens.
func ParseStrictSequence(command string) ([]Command, bool) {
	lang := bashLanguage()
	src := []byte(command)
	parser := gotreesitter.NewParser(lang)
	tree, err := parser.Parse(src)
	if err != nil || tree == nil {
		return nil, false
	}
	root := tree.RootNode()
	if root == nil || root.HasError() {
		return nil, false
	}

	var out []Command
	if !walkStrict(root, lang, src, &out) {
		return nil, false
	}
	return out, len(out) > 0
}

func walkStrict(node *gotreesitter.Node, lang *gotreesitter.Language, src []byte, out *[]Command) bool {
	if node == nil || node.HasError() {
		return false
	}
	kind := node.Type(lang)
	switch kind {
	case "program":
		for i := range node.ChildCount() {
			ch := node.Child(i)
			if ch == nil {
				continue
			}
			chKind := ch.Type(lang)
			if chKind == "comment" || chKind == "\n" || chKind == ";" {
				continue
			}
			if !walkStrict(ch, lang, src, out) {
				return false
			}
		}
		return true

	case "list", "pipeline":
		for i := range node.ChildCount() {
			ch := node.Child(i)
			if ch == nil {
				continue
			}
			switch ch.Type(lang) {
			case "&&", "||", ";", "|", "|&", "\n":
				continue
			case "&":
				// Backgrounding operator breaks strict single-command decomposition.
				return false
			}
			if !walkStrict(ch, lang, src, out) {
				return false
			}
		}
		return true

	case "command":
		args, ok := extractStrictCommandArgs(node, lang, src)
		if !ok || len(args) == 0 {
			return false
		}
		*out = append(*out, Command{
			Raw:  strings.TrimSpace(node.Text(src)),
			Args: args,
		})
		return true

	default:
		// Reject redirected_statement, subshell, compound_statement,
		// if/for/while/case, variable_assignment-only, command_substitution, etc.
		return false
	}
}

func extractStrictCommandArgs(node *gotreesitter.Node, lang *gotreesitter.Language, src []byte) ([]string, bool) {
	args := make([]string, 0, node.ChildCount())
	for i := range node.ChildCount() {
		ch := node.Child(i)
		if ch == nil {
			continue
		}
		kind := ch.Type(lang)
		switch kind {
		case "command_name":
			if ch.ChildCount() == 0 {
				return nil, false
			}
			tok, ok := extractStrictWord(ch.Child(0), lang, src)
			if !ok {
				return nil, false
			}
			args = append(args, tok)
		case "word", "number", "raw_string", "string", "concatenation":
			tok, ok := extractStrictWord(ch, lang, src)
			if !ok {
				return nil, false
			}
			args = append(args, tok)
		default:
			// Reject file_redirect, herestring_redirect, variable_assignment,
			// command_substitution, process_substitution, expansion, etc.
			return nil, false
		}
	}
	return args, len(args) > 0
}

func extractStrictWord(node *gotreesitter.Node, lang *gotreesitter.Language, src []byte) (string, bool) {
	if node == nil || node.HasError() {
		return "", false
	}
	switch node.Type(lang) {
	case "word", "number":
		text := node.Text(src)
		// Reject backticks or unparsed substitution/expansion characters.
		if strings.ContainsAny(text, "`$") {
			return "", false
		}
		return text, true
	case "raw_string":
		text := node.Text(src)
		if len(text) >= 2 && text[0] == '\'' && text[len(text)-1] == '\'' {
			return text[1 : len(text)-1], true
		}
		return text, true
	case "string":
		// Double-quoted strings are strict only if every child is plain string_content
		// (no expansion, simple_expansion, or command_substitution).
		var b strings.Builder
		for i := range node.ChildCount() {
			ch := node.Child(i)
			if ch == nil {
				continue
			}
			switch ch.Type(lang) {
			case "\"":
				continue
			case "string_content":
				b.WriteString(ch.Text(src))
			default:
				return "", false
			}
		}
		return b.String(), true
	case "concatenation":
		var b strings.Builder
		for i := range node.ChildCount() {
			part, ok := extractStrictWord(node.Child(i), lang, src)
			if !ok {
				return "", false
			}
			b.WriteString(part)
		}
		return b.String(), true
	default:
		return "", false
	}
}

// ExtractLiteralCommands recursively extracts every command invocation found in
// the AST (including inside subshells, loops, command substitutions, and
// wrapper shells like `bash -c` or `sudo`) up to maxDepth wrapper levels.
func ExtractLiteralCommands(command string, maxDepth int) []Command {
	var out []Command
	extractCommandsRecursive(command, maxDepth, &out)
	return out
}

func extractCommandsRecursive(command string, depth int, out *[]Command) {
	if depth < 0 || strings.TrimSpace(command) == "" {
		return
	}
	lang := bashLanguage()
	src := []byte(command)
	parser := gotreesitter.NewParser(lang)
	tree, err := parser.Parse(src)
	if err != nil || tree == nil || tree.RootNode() == nil {
		return
	}
	walkPermissive(tree.RootNode(), lang, src, depth, out)
}

func walkPermissive(node *gotreesitter.Node, lang *gotreesitter.Language, src []byte, depth int, out *[]Command) {
	if node == nil {
		return
	}
	if node.Type(lang) == "command" {
		args := extractPermissiveArgs(node, lang, src)
		if len(args) > 0 {
			*out = append(*out, Command{
				Raw:  strings.TrimSpace(node.Text(src)),
				Args: args,
			})
			if depth > 0 {
				if nested, ok := unwrapNestedShellCommand(args); ok {
					extractCommandsRecursive(nested, depth-1, out)
				} else if unwrapped := unwrapCommandPrefix(args); len(unwrapped) > 0 {
					*out = append(*out, Command{
						Raw:  strings.Join(unwrapped, " "),
						Args: unwrapped,
					})
					if nested, ok := unwrapNestedShellCommand(unwrapped); ok {
						extractCommandsRecursive(nested, depth-1, out)
					}
				}
			}
		}
	}
	for i := range node.ChildCount() {
		walkPermissive(node.Child(i), lang, src, depth, out)
	}
}

func extractPermissiveArgs(node *gotreesitter.Node, lang *gotreesitter.Language, src []byte) []string {
	args := make([]string, 0, node.ChildCount())
	for i := range node.ChildCount() {
		ch := node.Child(i)
		if ch == nil {
			continue
		}
		switch ch.Type(lang) {
		case "command_name":
			if ch.ChildCount() > 0 {
				args = append(args, unquoteSimple(ch.Child(0).Text(src)))
			}
		case "word", "number", "raw_string", "string", "concatenation":
			args = append(args, unquoteSimple(ch.Text(src)))
		case "file_redirect", "herestring_redirect", "variable_assignment":
			continue
		}
	}
	return args
}

func unquoteSimple(s string) string {
	if len(s) >= 2 {
		if (s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"') {
			return s[1 : len(s)-1]
		}
	}
	return s
}
