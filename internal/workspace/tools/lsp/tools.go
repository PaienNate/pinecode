// Package lsptool exposes PineCode's pooled LSP client as built-in agent tools:
// lsp_goto_definition, lsp_find_references, lsp_diagnostics, and lsp_rename.
package lsptool

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"auth/internal/workspace/lsp"
	"auth/internal/workspace/tooling"
)

func resolveFilePath(env *tooling.Env, raw string) (workspaceRoot, absPath string, err error) {
	if env == nil || strings.TrimSpace(env.CWD) == "" {
		return "", "", errors.New("workspace directory is not set")
	}
	workspaceRoot, err = filepath.Abs(env.CWD)
	if err != nil {
		return "", "", err
	}
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", "", errors.New("path is required")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(workspaceRoot, p)
	}
	absPath, err = filepath.Abs(p)
	if err != nil {
		return "", "", err
	}
	return workspaceRoot, absPath, nil
}

func relDisplay(workspaceRoot, absPath string) string {
	if rel, err := filepath.Rel(workspaceRoot, absPath); err == nil && rel != "" && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(absPath)
}

func formatLocations(workspaceRoot string, locs []lsp.Location) string {
	if len(locs) == 0 {
		return "No locations found."
	}
	const maxLocations = 100
	var b strings.Builder
	limit := min(len(locs), maxLocations)
	for i := range limit {
		loc := locs[i]
		p := loc.Path
		if p == "" {
			p = loc.URI
		} else {
			p = relDisplay(workspaceRoot, p)
		}
		fmt.Fprintf(&b, "%s:%d:%d\n", p, loc.Range.Start.Line+1, loc.Range.Start.Character+1)
	}
	if len(locs) > maxLocations {
		fmt.Fprintf(&b, "... (%d more locations omitted)\n", len(locs)-maxLocations)
	}
	return strings.TrimRight(b.String(), "\n")
}

// GotoDefinitionTool locates where a symbol is defined via the workspace LSP server.
func GotoDefinitionTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "lsp_goto_definition",
			Description: "Jump to the definition(s) of a symbol at a 1-based line and column using the language server (gopls, typescript-language-server, pyright, rust-analyzer, clangd).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "File path (relative to workspace or absolute).",
					},
					"line": map[string]interface{}{
						"type":        "integer",
						"description": "1-based line number of the symbol.",
					},
					"column": map[string]interface{}{
						"type":        "integer",
						"description": "1-based column number on that line.",
					},
				},
				"required": []string{"path", "line", "column"},
			},
		},
		Execute: executeGotoDefinition,
	}
}

type posArgs struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

func executeGotoDefinition(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	args, err := tooling.ParseArgs[posArgs](argsJSON)
	if err != nil {
		return "", err
	}
	if args.Line < 1 || args.Column < 1 {
		return "", errors.New("line and column must be >= 1 (1-based)")
	}
	root, absPath, err := resolveFilePath(env, args.Path)
	if err != nil {
		return "", err
	}
	client, langID, err := lsp.Shared().ClientFor(ctx, root, absPath)
	if err != nil {
		return "", err
	}
	locs, err := client.GotoDefinition(ctx, absPath, langID, args.Line-1, args.Column-1)
	if err != nil {
		return "", err
	}
	return formatLocations(root, locs), nil
}

// FindReferencesTool finds all workspace references to a symbol via LSP.
func FindReferencesTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "lsp_find_references",
			Description: "Find all semantic references across the workspace to the symbol at a 1-based line and column using the language server.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "File path (relative to workspace or absolute).",
					},
					"line": map[string]interface{}{
						"type":        "integer",
						"description": "1-based line number of the symbol.",
					},
					"column": map[string]interface{}{
						"type":        "integer",
						"description": "1-based column number on that line.",
					},
					"include_declaration": map[string]interface{}{
						"type":        "boolean",
						"description": "Whether to include the symbol's own declaration (default true).",
					},
				},
				"required": []string{"path", "line", "column"},
			},
		},
		Execute: executeFindReferences,
	}
}

type refsArgs struct {
	Path               string `json:"path"`
	Line               int    `json:"line"`
	Column             int    `json:"column"`
	IncludeDeclaration *bool  `json:"include_declaration,omitempty"`
}

func executeFindReferences(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	args, err := tooling.ParseArgs[refsArgs](argsJSON)
	if err != nil {
		return "", err
	}
	if args.Line < 1 || args.Column < 1 {
		return "", errors.New("line and column must be >= 1 (1-based)")
	}
	includeDecl := true
	if args.IncludeDeclaration != nil {
		includeDecl = *args.IncludeDeclaration
	}
	root, absPath, err := resolveFilePath(env, args.Path)
	if err != nil {
		return "", err
	}
	client, langID, err := lsp.Shared().ClientFor(ctx, root, absPath)
	if err != nil {
		return "", err
	}
	locs, err := client.FindReferences(ctx, absPath, langID, args.Line-1, args.Column-1, includeDecl)
	if err != nil {
		return "", err
	}
	return formatLocations(root, locs), nil
}

// DiagnosticsTool fetches compiler/typechecker diagnostics for a file via LSP.
func DiagnosticsTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "lsp_diagnostics",
			Description: "Get language-server diagnostics (compiler errors, type errors, warnings) for a file.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "File path (relative to workspace or absolute).",
					},
				},
				"required": []string{"path"},
			},
		},
		Execute: executeDiagnostics,
	}
}

type diagArgs struct {
	Path string `json:"path"`
}

func executeDiagnostics(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	args, err := tooling.ParseArgs[diagArgs](argsJSON)
	if err != nil {
		return "", err
	}
	root, absPath, err := resolveFilePath(env, args.Path)
	if err != nil {
		return "", err
	}
	client, langID, err := lsp.Shared().ClientFor(ctx, root, absPath)
	if err != nil {
		return "", err
	}
	diags, err := client.Diagnostics(ctx, absPath, langID)
	if err != nil {
		return "", err
	}
	if len(diags) == 0 {
		return fmt.Sprintf("%s: no diagnostics", relDisplay(root, absPath)), nil
	}
	var b strings.Builder
	rel := relDisplay(root, absPath)
	for _, d := range diags {
		src := ""
		if d.Source != "" {
			src = " [" + d.Source + "]"
		}
		fmt.Fprintf(&b, "%s:%d:%d: %s%s: %s\n",
			rel, d.Range.Start.Line+1, d.Range.Start.Character+1, d.SeverityLabel(), src, d.Message)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// RenameTool performs a semantic workspace-wide symbol rename via LSP.
func RenameTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "lsp_rename",
			Description: "Semantically rename a symbol across the workspace at a 1-based line and column using the language server, safely applying edits only inside the workspace.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "File path (relative to workspace or absolute).",
					},
					"line": map[string]interface{}{
						"type":        "integer",
						"description": "1-based line number of the symbol.",
					},
					"column": map[string]interface{}{
						"type":        "integer",
						"description": "1-based column number on that line.",
					},
					"new_name": map[string]interface{}{
						"type":        "string",
						"description": "New identifier name for the symbol.",
					},
				},
				"required": []string{"path", "line", "column", "new_name"},
			},
		},
		Execute: executeRename,
	}
}

type renameArgs struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	NewName string `json:"new_name"`
}

func executeRename(ctx context.Context, argsJSON string, env *tooling.Env) (string, error) {
	args, err := tooling.ParseArgs[renameArgs](argsJSON)
	if err != nil {
		return "", err
	}
	if args.Line < 1 || args.Column < 1 {
		return "", errors.New("line and column must be >= 1 (1-based)")
	}
	if strings.TrimSpace(args.NewName) == "" {
		return "", errors.New("new_name is required")
	}
	if env != nil && env.PlanMode {
		return "", errors.New("lsp_rename is unavailable in plan mode")
	}
	root, absPath, err := resolveFilePath(env, args.Path)
	if err != nil {
		return "", err
	}
	client, langID, err := lsp.Shared().ClientFor(ctx, root, absPath)
	if err != nil {
		return "", err
	}
	res, err := client.Rename(ctx, absPath, langID, args.Line-1, args.Column-1, strings.TrimSpace(args.NewName))
	if err != nil {
		return "", err
	}
	if res.TotalEdits == 0 {
		return "No edits returned by language server.", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Renamed across %d file(s) (%d edit(s)):\n", len(res.Files), res.TotalEdits)
	for _, f := range res.Files {
		fmt.Fprintf(&b, "- %s (%d)\n", relDisplay(root, f.Path), f.Edits)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}
