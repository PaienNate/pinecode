package project

import (
	"context"
	"errors"
	"os/exec"
	"strings"
)

type branchResult struct {
	current       string
	defaultBranch string
}

func Branch(ctx context.Context, dir string) (current, defaultBranch string, err error) {
	key := dir + "|branch"
	val, err := defaultGitCoordinator.Do(ctx, key, func(runCtx context.Context) (any, error) {
		out, err := gitRead(runCtx, dir, "symbolic-ref", "--quiet", "--short", "HEAD")
		var exit *exec.ExitError
		if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
			return nil, err
		}
		cur := strings.TrimSpace(string(out))
		out, err = gitRead(runCtx, dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD")
		if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
			return nil, err
		}
		return branchResult{
			current:       cur,
			defaultBranch: strings.TrimPrefix(strings.TrimSpace(string(out)), "origin/"),
		}, nil
	})
	if err != nil {
		return "", "", err
	}
	res := val.(branchResult)
	return res.current, res.defaultBranch, nil
}

func Branches(ctx context.Context, dir, search string, limit int) ([]string, error) {
	out, err := gitRead(ctx, dir, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return nil, err
	}
	rows := []string{}
	search = strings.ToLower(search)
	for line := range strings.SplitSeq(string(out), "\n") {
		name := strings.TrimSpace(line)
		if name == "" || !strings.Contains(strings.ToLower(name), search) {
			continue
		}
		rows = append(rows, name)
		if len(rows) == limit {
			break
		}
	}
	return rows, nil
}
