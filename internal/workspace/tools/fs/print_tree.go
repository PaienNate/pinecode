package fs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"auth/internal/workspace/tooling"
)

const (
	printTreeDefaultDepth = 3
	printTreeMaxDepth     = 8
	printTreeMaxEntries   = 300
)

// printTreeSkipDirs are noise directories omitted from the tree output.
var printTreeSkipDirs = map[string]struct{}{
	".git":         {},
	"node_modules": {},
}

// ListTool prints a directory tree (like the `tree` command), listing files
// and subdirectories under a path up to a bounded depth.
//
// The name is "list" because the session UI keeps a dedicated renderer for it;
// a tool called "print_tree" fell through to the generic one.
func ListTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name: "list",
			Description: "Print a directory tree (like the `tree` command): files and subdirectories under `path`, " +
				"indented, up to `depth` levels deep. Skips .git and node_modules. Prefer this over `ls -R` or " +
				"`shell` to explore a repository's layout.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Directory to print (default: working directory).",
					},
					"depth": map[string]interface{}{
						"type":        "integer",
						"description": "Maximum depth to descend (default 3, max 8).",
					},
				},
			},
		},
		Execute: executePrintTree,
	}
}

type printTreeArgs struct {
	Path  string `json:"path"`
	Depth int    `json:"depth"`
}

func executePrintTree(_ context.Context, argsJSON string, env *tooling.Env) (string, error) {
	args, err := tooling.ParseArgs[printTreeArgs](argsJSON)
	if err != nil {
		return "", err
	}
	root := env.CWD
	if strings.TrimSpace(args.Path) != "" {
		root = ResolvePath(args.Path, env.CWD)
	}
	if err := checkReadBoundary("list", root, env, false); err != nil {
		return "", err
	}
	st, err := os.Stat(root)
	if err != nil {
		return "", fmt.Errorf("list: %w", err)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("list: path must be a directory: %s", root)
	}

	depth := args.Depth
	if depth <= 0 {
		depth = printTreeDefaultDepth
	}
	if depth > printTreeMaxDepth {
		depth = printTreeMaxDepth
	}

	store := sessionStoreRoot(env.SessionDir)
	var b strings.Builder
	b.WriteString(root)
	b.WriteByte('\n')
	count := 0
	truncated := walkTree(&b, root, "", depth, store, &count)
	out := strings.TrimRight(b.String(), "\n")
	if truncated {
		out += fmt.Sprintf("\n\n(truncated at %d entries)", printTreeMaxEntries)
	}
	return out, nil
}

// walkTree renders the children of dir with the given line prefix, descending up
// to depthLeft more levels. It returns true when the entry cap was reached.
func walkTree(b *strings.Builder, dir, prefix string, depthLeft int, store string, count *int) bool {
	if depthLeft <= 0 {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}

	// Hide the Coddy session store and skip noise directories.
	type treeEntry struct {
		entry os.DirEntry
		isDir bool
	}
	var kept []treeEntry
	for _, e := range entries {
		full := filepath.Join(dir, e.Name())
		if store != "" && isWithinDir(full, store) {
			continue
		}
		isDir := dirEntryIsDir(dir, e)
		if isDir {
			if _, skip := printTreeSkipDirs[e.Name()]; skip {
				continue
			}
		}
		kept = append(kept, treeEntry{entry: e, isDir: isDir})
	}
	// Directories first, then files; each group alphabetical.
	sort.Slice(kept, func(i, j int) bool {
		if kept[i].isDir != kept[j].isDir {
			return kept[i].isDir
		}
		return kept[i].entry.Name() < kept[j].entry.Name()
	})

	for i, e := range kept {
		if *count >= printTreeMaxEntries {
			return true
		}
		*count++
		last := i == len(kept)-1
		branch, childPrefix := "├── ", prefix+"│   "
		if last {
			branch, childPrefix = "└── ", prefix+"    "
		}
		name := e.entry.Name()
		if e.isDir {
			name += "/"
		}
		b.WriteString(prefix)
		b.WriteString(branch)
		b.WriteString(name)
		b.WriteByte('\n')
		if e.isDir {
			if walkTree(b, filepath.Join(dir, e.entry.Name()), childPrefix, depthLeft-1, store, count) {
				return true
			}
		}
	}
	return false
}

// dirEntryIsDir treats symlinks and junctions that point at a directory as
// directories. os.ReadDir reports them as symlinks rather than directories
// (notably on Windows, where directory junctions are reparse points), so
// e.IsDir alone would omit their entire subtree from the tree.
func dirEntryIsDir(dir string, e os.DirEntry) bool {
	if e.IsDir() {
		return true
	}
	if e.Type()&os.ModeSymlink == 0 {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, e.Name()))
	return err == nil && info.IsDir()
}
