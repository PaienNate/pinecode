package project

import (
	"context"
	"errors"
	"os/exec"
	"strings"
)

func Branch(ctx context.Context, dir string) (current, defaultBranch string, err error) {
	out, err := gitRead(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD")
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
		return "", "", err
	}
	current = strings.TrimSpace(string(out))
	out, err = gitRead(ctx, dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD")
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
		return "", "", err
	}
	return current, strings.TrimPrefix(strings.TrimSpace(string(out)), "origin/"), nil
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
