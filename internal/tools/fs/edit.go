package fs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"auth/internal/hashline"
	"auth/internal/platform"
	"auth/internal/tooling"
)

// EditTool performs exact string replacement in an existing file.
func EditTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: "edit",
			Description: "Edit files using either a line-anchored hashline patch (`input`, preferred after `read`/`grep`) or exact string replacement (`path`, `oldString`, `newString`). " +
				"Hashline format uses the `[path#TAG]` header from `read`/`grep` followed by operations: " +
				"`PUT N.=M:` (replace inclusive lines N..M), `PUT N*:` (replace syntax block opening at line N), " +
				"`PUT <N:` / `PUT >N:` / `PUT >$:` (insert before/after line N or at EOF), `CUT N.=M [@reg]` / `CUT N* [@reg]` (delete and capture), " +
				"`PUT >N [@reg]` (paste register), `REM` (delete file), `MV dest` (move file). " +
				"Literal body rows must be prefixed with `+` (`+code line`). " +
				"Legacy string-replace mode treats LF, CRLF, and CR as equivalent while preserving the file's line endings; empty `oldString` replaces the entire file.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Path to the file to edit",
					},
					"oldString": map[string]interface{}{
						"type":        "string",
						"description": "Text to search for (exact content and whitespace; line endings are normalized). Use empty with newString to replace full file when file is empty or creating.",
					},
					"newString": map[string]interface{}{
						"type":        "string",
						"description": "Replacement text",
					},
					"replaceAll": map[string]interface{}{
						"type":        "boolean",
						"description": "Replace every occurrence of oldString (default: false)",
					},
					"input": map[string]interface{}{
						"type": "string",
						"description": "Hashline patch payload (takes precedence over oldString/newString). Example:\n" +
							"[src/a.go#1A2B]\nPUT 4.=5:\n+new line 4\n+new line 5\nCUT 9.=9",
					},
				},
				"anyOf": []map[string]interface{}{
					{"required": []string{"path", "newString"}},
					{"required": []string{"input"}},
				},
			},
		},
		RequiresPermission: false,
		Execute:            executeEdit,
	}
}

type editArgs struct {
	Path       string `json:"path"`
	OldString  string `json:"oldString"`
	NewString  string `json:"newString"`
	ReplaceAll *bool  `json:"replaceAll"`

	// Input is a hashline payload. When it is set it wins over old/new: one call
	// speaks one language, and the model picks which by what it sends.
	Input string `json:"input"`
}

func executeEdit(_ context.Context, argsJSON string, env *tooling.Env) (string, error) {
	args, err := tooling.ParseArgs[editArgs](argsJSON)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(args.Input) != "" {
		return executeHashline(args, env)
	}

	path, err := ResolveToolPath(args.Path, env)
	if err != nil {
		return "", err
	}
	if err := CheckWritable(args.Path, env); err != nil {
		return "", err
	}

	if args.OldString == args.NewString && args.OldString != "" {
		return "", errors.New("edit: oldString and newString must differ")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("edit: read: %w", err)
	}

	content := string(data)
	old := args.OldString
	replacement := args.NewString
	if old != "" {
		ending := detectLineEnding(content)
		old = convertToLineEnding(old, ending)
		replacement = convertToLineEnding(replacement, ending)
		if old == replacement {
			return "", errors.New("edit: oldString and newString must differ")
		}
	}
	replaceAll := args.ReplaceAll != nil && *args.ReplaceAll

	var out string
	if old == "" {
		out = replacement
	} else if replaceAll {
		if !strings.Contains(content, old) {
			return "", errors.New("edit: oldString not found in file")
		}
		out = strings.ReplaceAll(content, old, replacement)
	} else {
		idx := strings.Index(content, old)
		if idx < 0 {
			return "", errors.New("edit: oldString not found in file")
		}
		out = content[:idx] + replacement + content[idx+len(old):]
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("edit mkdir: %w", err)
	}
	report, err := platform.WriteFileReplacing(path, []byte(out), 0o644)
	if err != nil {
		return "", fmt.Errorf("edit: write: %w", err)
	}
	header := ""
	if key, keyErr := canonicalPath(path); keyErr == nil {
		tag := hashline.ForSession(sessionID(env)).Record(key, out, nil)
		header = " " + hashline.Header(args.Path, tag)
	}
	env.SetDetail("files", []fileDiffEntry{
		buildFileDiff(displayDiffPath(path, args.Path, env), content, out, "modified"),
	})

	return withNote(fmt.Sprintf("edited %s (%d bytes written)%s", path, len(out), header), report), nil
}
