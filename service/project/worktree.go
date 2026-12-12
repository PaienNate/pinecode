package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"auth/internal/host/platform"
)

// WorktreeOwnerRecord encodes worktree ownership together with process identity
// (PID + process start timestamp) to guard against PID reuse when diagnosing or
// cleaning up orphaned worktrees.
type WorktreeOwnerRecord struct {
	Token            string `json:"token"`
	PID              int    `json:"pid"`
	ProcessStartedAt int64  `json:"processStartedAt"`
}

var processStartedAtUnixMilli = time.Now().UnixMilli()

// EncodeWorktreeOwner formats a worktree ownership marker containing token,
// current PID, and process start timestamp.
func EncodeWorktreeOwner(token string) string {
	raw, err := json.Marshal(WorktreeOwnerRecord{
		Token:            token,
		PID:              os.Getpid(),
		ProcessStartedAt: processStartedAtUnixMilli,
	})
	if err != nil {
		return token
	}
	return string(raw)
}

func gitRead(ctx context.Context, root string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	platform.HideWindow(cmd)
	cmd.Env = []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	return cmd.Output()
}

func Worktrees(ctx context.Context, root string) ([]string, error) {
	output, err := gitRead(ctx, root, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, fmt.Errorf("list Git worktrees: %w", err)
	}
	rows := []string{}
	for field := range strings.SplitSeq(string(output), "\x00") {
		name, ok := strings.CutPrefix(field, "worktree ")
		if !ok {
			continue
		}
		dir := filepath.Clean(name)
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		resolved, err := ResolveDirectory(dir)
		if err != nil || resolved.Vcs != "git" || !SamePath(resolved.Canonical, root) {
			continue
		}
		rows = append(rows, resolved.Directory)
	}
	return rows, nil
}

// InitGit initializes Git in a directory that has no discovered VCS.
func InitGit(ctx context.Context, dir string) error {
	_, err := gitRead(ctx, dir, "init", "--quiet")
	if err != nil {
		return fmt.Errorf("initialize Git repository: %w", err)
	}
	return nil
}

// WorktreeMarker is private to the Git administrative directory, not the checkout.
func WorktreeMarker(ctx context.Context, root, dir string) (string, error) {
	loc, err := ResolveDirectory(dir)
	if err != nil || !SamePath(loc.Canonical, root) || SamePath(loc.Directory, root) {
		return "", errors.New("not a linked checkout of this project")
	}
	out, err := gitRead(ctx, dir, "rev-parse", "--absolute-git-dir", "--show-toplevel")
	if err != nil {
		return "", err
	}
	parts := strings.Split(strings.TrimRight(string(out), "\r\n"), "\n")
	if len(parts) != 2 || !SamePath(strings.TrimSuffix(parts[1], "\r"), dir) {
		return "", errors.New("not a checkout root")
	}
	gitDir := filepath.Clean(strings.TrimSuffix(parts[0], "\r"))
	if !SamePath(filepath.Dir(gitDir), filepath.Join(root, ".git", "worktrees")) {
		return "", errors.New("unexpected Git administration directory")
	}
	return filepath.Join(gitDir, "pinecode-owner"), nil
}

func WorktreeOwned(ctx context.Context, root, dir, token string) bool {
	marker, err := WorktreeMarker(ctx, root, dir)
	if err != nil {
		return false
	}
	info, err := os.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 4096 {
		return false
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		return false
	}
	text := strings.TrimSpace(string(raw))
	if text == token {
		return true
	}
	var rec WorktreeOwnerRecord
	if json.Unmarshal([]byte(text), &rec) == nil && rec.Token == token {
		return true
	}
	return false
}

func AddWorktree(ctx context.Context, root, from, dir, ref string) error {
	if ref == "" {
		ref = "HEAD"
	}
	commit, err := gitRead(ctx, from, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return fmt.Errorf("resolve starting commit: %w", err)
	}
	_, err = gitRead(ctx, root, "-c", "core.hooksPath="+os.DevNull, "worktree", "add", "--detach", "--", dir, strings.TrimSpace(string(commit)))
	return err
}

func RemoveCleanWorktree(ctx context.Context, root, dir string) error {
	return RemoveWorktree(ctx, root, dir, false)
}

// RemoveWorktree removes a linked Git worktree. When force is false it refuses
// dirty checkouts or unprotected commits; when force is true it passes --force
// and also cleans up orphaned worktree directories whose main repository is gone.
func RemoveWorktree(ctx context.Context, root, dir string, force bool) error {
	if !force {
		refs, err := gitRead(ctx, dir, "for-each-ref", "--contains=HEAD", "--format=%(refname)", "refs/heads", "refs/remotes", "refs/tags")
		if err != nil {
			return err
		}
		if len(strings.TrimSpace(string(refs))) == 0 {
			return errors.New("checkout has commits not protected by another reference")
		}
		dirty, err := gitRead(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored=matching")
		if err != nil {
			return err
		}
		if len(dirty) > 0 {
			return errors.New("checkout contains changes or untracked files")
		}
		_, err = gitRead(ctx, root, "worktree", "remove", "--", dir)
		return err
	}

	rootInfo, rootErr := os.Stat(root)
	if rootErr == nil && rootInfo.IsDir() {
		if _, err := gitRead(ctx, root, "worktree", "remove", "--force", "--", dir); err == nil {
			return nil
		}
		// Fallback for locked/orphaned worktrees: remove directory and prune Git metadata.
		if err := os.RemoveAll(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		_, _ = gitRead(ctx, root, "worktree", "prune")
		return nil
	}

	// Main repository directory no longer exists: clean up the orphaned checkout folder directly.
	if err := os.RemoveAll(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
