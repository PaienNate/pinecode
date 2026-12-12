package shell

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"auth/internal/security/shellpolicy"
	"auth/internal/workspace/tooling"
)

// interceptShellCommand checks whether a pure single-command shell invocation
// should be redirected to PineCode's structured file tools (`read`, `grep`,
// `glob`, `edit`). Compound pipelines, redirections, subshells, and scripts are
// intentionally left untouched so legitimate shell workflows are never impeded.
func interceptShellCommand(command string, env *tooling.Env) error {
	if env == nil || !env.BashInterceptor {
		return nil
	}
	cmds, ok := shellpolicy.ParseStrictSequence(command)
	if !ok || len(cmds) != 1 {
		return nil
	}
	args := cmds[0].Args
	if len(args) == 0 {
		return nil
	}
	bin := strings.ToLower(filepath.Base(args[0]))
	switch bin {
	case "cat", "head", "tail":
		// Only intercept when reading file argument(s), not bare stdin.
		if hasNonFlagArg(args[1:]) {
			return fmt.Errorf("use the structured `read` tool instead of `%s` to inspect files (provides line numbers, hashline anchors, and safe truncation)", bin)
		}
	case "grep", "egrep", "fgrep", "rg", "ripgrep":
		return fmt.Errorf("use the structured `grep` tool instead of `%s` to search workspace files (respects ignore rules and returns anchored matches)", bin)
	case "find":
		// Allow `find ... -exec ...` or `-delete` which do more than listing files.
		for _, a := range args[1:] {
			if a == "-exec" || a == "-execdir" || a == "-delete" || a == "-ok" {
				return nil
			}
		}
		return errors.New("use the structured `glob` or `list` tool instead of `find` to locate files in the workspace")
	case "sed":
		for _, a := range args[1:] {
			if a == "-i" || strings.HasPrefix(a, "-i") || a == "--in-place" || strings.HasPrefix(a, "--in-place=") {
				return errors.New("use the structured `edit` or `apply_patch` tool instead of `sed -i` to modify files safely with diffs and formatting")
			}
		}
	}
	return nil
}

func hasNonFlagArg(args []string) bool {
	for _, a := range args {
		if a == "" || strings.HasPrefix(a, "-") {
			continue
		}
		return true
	}
	return false
}
