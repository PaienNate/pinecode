package prompts

import (
	_ "embed"
	"slices"
	"strings"

	"auth/internal/llm/models"
)

//go:embed families/openai.md
var familyOpenAIPrompt string

//go:embed families/anthropic.md
var familyAnthropicPrompt string

//go:embed families/gemini.md
var familyGeminiPrompt string

//go:embed families/open_weights.md
var familyOpenWeightsPrompt string

// FamilyPrompt returns the embedded, battle-tested prompt supplement for a
// model family (empty for PromptFamilyDefault).
func FamilyPrompt(family models.PromptFamily) string {
	switch family {
	case models.PromptFamilyOpenAI:
		return strings.TrimSpace(familyOpenAIPrompt)
	case models.PromptFamilyAnthropic:
		return strings.TrimSpace(familyAnthropicPrompt)
	case models.PromptFamilyGemini:
		return strings.TrimSpace(familyGeminiPrompt)
	case models.PromptFamilyOpenWeights:
		return strings.TrimSpace(familyOpenWeightsPrompt)
	case models.PromptFamilyDefault:
		return ""
	default:
		return ""
	}
}

// ProfileGuidance renders a deterministic, session-stable prompt supplement
// tailored to the active model's family, context tier, and currently available
// tool surface.
//
// When hasCustomBase is true (the operator supplied a custom override for the
// base template), the model-family prose block is skipped so the operator's
// persona is never contradicted, while tool-surface and compact-budget guidance
// still apply when relevant.
//
// It never mentions tools absent from availableTools (such as write/edit tools
// on a read-only leader or plan surface).
func ProfileGuidance(profile models.ModelProfile, editStyle models.EditStyle, availableTools []string, hasCustomBase bool) string {
	var sections []string

	if !hasCustomBase {
		if familyBody := FamilyPrompt(profile.PromptFamily); familyBody != "" {
			sections = append(sections, familyBody)
		}
	}

	if toolSection := renderToolGuidance(editStyle, profile.PromptTier, availableTools); toolSection != "" {
		sections = append(sections, toolSection)
	}

	if profile.PromptTier == models.PromptTierCompact {
		sections = append(sections, compactBudgetSection)
	}

	return strings.Join(sections, "\n\n")
}

func renderToolGuidance(style models.EditStyle, tier models.PromptTier, availableTools []string) string {
	if len(availableTools) == 0 {
		return ""
	}

	hasShell := slices.Contains(availableTools, "shell")
	hasRead := slices.Contains(availableTools, "read")
	hasWrite := slices.Contains(availableTools, "write")
	hasEdit := slices.Contains(availableTools, "edit")
	hasApplyPatch := slices.Contains(availableTools, "apply_patch")
	hasTodo := slices.Contains(availableTools, "todo_write")
	hasExecute := slices.Contains(availableTools, "execute")
	hasCodeModeSearch := slices.Contains(availableTools, "codemode_search")

	var lines []string

	if hasShell {
		var alternatives []string
		if hasRead {
			alternatives = append(alternatives, "`read` instead of `cat`/`head`/`tail`")
		}
		if hasEdit {
			alternatives = append(alternatives, "`edit` instead of `sed`/`awk`")
		}
		if hasWrite {
			alternatives = append(alternatives, "`write` instead of heredoc redirection")
		}
		if len(alternatives) > 0 {
			lines = append(lines,
				"- Prefer dedicated tools over `shell` commands ("+strings.Join(alternatives, ", ")+"); reserve `shell` for builds, tests, git, and terminal operations.",
			)
		}
		lines = append(lines,
			"- Do not chain shell commands with noisy banner separators like `echo \"====\";` or `printf '---'`.",
		)
	}

	if hasWrite && (hasEdit || hasApplyPatch) {
		lines = append(lines,
			"- Use `write` to create new files or replace an entire file; prefer targeted edit tools for modifying existing files.",
		)
	}

	if editLine := renderEditToolLine(style, hasEdit, hasApplyPatch); editLine != "" {
		lines = append(lines, editLine)
	}

	if hasTodo && tier != models.PromptTierCompact {
		lines = append(lines,
			"- For complex multi-step tasks, use `todo_write` to track progress and keep items updated.",
		)
	}

	if hasExecute {
		if hasCodeModeSearch {
			lines = append(lines,
				"- Code Mode is active: call `codemode_search` to discover sandboxed tools and inspect their TypeScript parameter signatures before calling unfamiliar tools.",
			)
		}
		lines = append(lines,
			"- Use `execute` to run short async ES2023 JavaScript scripts (`await`, `Promise.all`) that batch multiple tool calls, filter or aggregate large JSON/text payloads inside the sandbox, and `return` only the concise result needed for reasoning.",
		)
	}

	if len(lines) == 0 {
		return ""
	}

	return "<tool_guidance>\n" + strings.Join(lines, "\n") + "\n</tool_guidance>"
}

func renderEditToolLine(style models.EditStyle, hasEdit, hasApplyPatch bool) string {
	switch style {
	case models.EditStyleApplyPatch:
		if hasApplyPatch {
			if hasEdit {
				return "- Prefer `apply_patch` (V4A `*** Begin Patch` or unified diff) for code edits, especially multi-hunk changes; fall back to `edit` only for trivial single-line replacements or if a patch hunk does not match cleanly."
			}
			return "- Use `apply_patch` (V4A `*** Begin Patch` or unified diff) for code edits."
		}
		if hasEdit {
			return exactEditToolLine
		}
		return ""

	case models.EditStyleEdit:
		if !hasEdit {
			return ""
		}
		return exactEditToolLine

	case models.EditStyleHashline:
		if !hasEdit {
			return ""
		}
		return "- After `read` or `grep`, prefer `edit` with line-anchored hashline patches (`input` using the `[path#TAG]` header and `PUT`/`CUT` operations) instead of repeating large `oldString` blocks; this prevents whitespace and indentation mismatch errors."

	case models.EditStyleDefault:
		if !hasEdit {
			return ""
		}
		return "- Use `edit` for targeted changes to existing text files: derive `oldString` from the current file content, keep the replacement minimal, and include enough context for a unique match (or use hashline `input` after `read`/`grep`)."
	default:
		return ""
	}
}

const exactEditToolLine = "- Use `edit` with minimal, exact `oldString`/`newString` replacements (or hashline `input` after reading `[path#TAG]` anchors); before multi-line edits, verify no unintended lines are omitted."

const compactBudgetSection = "<context_budget>\n" +
	"This model has a compact context window. Read targeted line ranges rather than whole files, avoid dumping large command outputs, and keep replies concise.\n" +
	"</context_budget>"
