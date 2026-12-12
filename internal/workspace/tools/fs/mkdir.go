package fs

import (
	"context"
	"fmt"
	"os"

	"auth/internal/workspace/tooling"
)

// MkdirTool creates a directory (like mkdir -p when parents is true).
func MkdirTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "mkdir",
			Description: "Create a directory at the given path. When parents is true, missing parent directories are created (similar to mkdir -p).",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Directory path to create",
					},
					"parents": map[string]interface{}{
						"type":        "boolean",
						"description": "Create parent directories as needed (default: true)",
					},
				},
				"required": []string{"path"},
			},
		},
		Execute: executeMkdir,
	}
}

type mkdirArgs struct {
	Path    string `json:"path"`
	Parents *bool  `json:"parents,omitempty"`
}

func executeMkdir(_ context.Context, argsJSON string, env *tooling.Env) (string, error) {
	args, err := tooling.ParseArgs[mkdirArgs](argsJSON)
	if err != nil {
		return "", err
	}

	path, err := ResolveToolPath(args.Path, env)
	if err != nil {
		return "", fmt.Errorf("mkdir: %w", err)
	}
	if err := CheckWritable(args.Path, env); err != nil {
		return "", err
	}

	parents := true
	if args.Parents != nil {
		parents = *args.Parents
	}

	var mkErr error
	if parents {
		mkErr = os.MkdirAll(path, 0o755)
	} else {
		mkErr = os.Mkdir(path, 0o755)
	}
	if mkErr != nil {
		return "", fmt.Errorf("mkdir: %w", mkErr)
	}

	return fmt.Sprintf("created directory %s", path), nil
}
