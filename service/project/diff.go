package project

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type Change struct {
	File, Status, Patch  string
	Additions, Deletions int64
	More                 bool
}

func Changes(ctx context.Context, dir, mode, base string, lines int, patches, folders bool) ([]Change, error) {
	rootRaw, err := gitRead(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	root := filepath.Clean(strings.TrimRight(string(rootRaw), "\r\n"))
	scope, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(scope) {
		return nil, errors.New("location is outside checkout")
	}
	head, err := gitRead(ctx, root, "rev-parse", "--verify", "HEAD")
	ref := strings.TrimSpace(string(head))
	if err != nil {
		if !gitExit(err, 128) {
			return nil, err
		}
		ref = ""
	}
	committed := mode == "committed"
	if committed && ref == "" {
		return []Change{}, nil
	}
	if mode != "working" && ref != "" {
		if base == "" {
			_, name, e := Branch(ctx, root)
			if e != nil {
				return nil, e
			}
			if name != "" {
				base = "refs/remotes/origin/" + name
			}
		}
		if base != "" {
			raw, e := gitRead(ctx, root, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
			if e != nil {
				return nil, fmt.Errorf("invalid diff base: %w", e)
			}
			raw, e = gitRead(ctx, root, "merge-base", strings.TrimSpace(string(raw)), ref)
			if e != nil {
				return nil, fmt.Errorf("find merge base: %w", e)
			}
			ref = strings.TrimSpace(string(raw))
		}
	}
	common := []string{"--no-ext-diff", "--no-textconv", "--no-renames"}
	revisions := []string{}
	if ref != "" {
		revisions = append(revisions, ref)
	} else {
		revisions = append(revisions, "--cached")
	}
	if committed {
		revisions = append(revisions, "HEAD")
	}
	args := append([]string{"--literal-pathspecs", "diff", "--name-status", "-z"}, common...)
	args = append(args, revisions...)
	args = append(args, "--", scope)
	raw, err := gitRead(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	entries := map[string]Change{}
	fields := bytes.Split(bytes.TrimSuffix(raw, []byte{0}), []byte{0})
	if len(raw) > 0 {
		if len(fields)%2 != 0 {
			return nil, errors.New("invalid Git change list")
		}
		for i := 0; i < len(fields); i += 2 {
			file := string(fields[i+1])
			entries[file] = Change{File: file, Status: changeKind(string(fields[i]))}
		}
	}
	if !committed {
		listing := []string{"--literal-pathspecs", "ls-files", "--others", "--exclude-standard", "-z"}
		if folders {
			listing = append(listing, "--directory", "--no-empty-directory")
		}
		listing = append(listing, "--", scope)
		raw, err = gitRead(ctx, root, listing...)
		if err != nil {
			return nil, err
		}
		for file := range strings.SplitSeq(string(raw), "\x00") {
			if file != "" {
				entries[file] = Change{File: file, Status: "added", More: strings.HasSuffix(file, "/")}
			}
		}
	}
	// Batch numstat for all tracked files in one git process instead of spawning N processes.
	trackedStats := map[string][2]int64{}
	if len(fields) > 0 && len(raw) > 0 {
		statArgs := append([]string{"--literal-pathspecs", "diff", "--numstat", "-z"}, common...)
		statArgs = append(statArgs, revisions...)
		statArgs = append(statArgs, "--", scope)
		statOut, statErr := gitRead(ctx, root, statArgs...)
		if statErr != nil {
			return nil, statErr
		}
		for _, rec := range bytes.Split(bytes.TrimSuffix(statOut, []byte{0}), []byte{0}) {
			if len(rec) == 0 {
				continue
			}
			parts := bytes.SplitN(rec, []byte{'\t'}, 3)
			if len(parts) == 3 {
				add, _ := strconv.ParseInt(string(parts[0]), 10, 64)
				del, _ := strconv.ParseInt(string(parts[1]), 10, 64)
				trackedStats[string(parts[2])] = [2]int64{add, del}
			}
		}
	}

	keys := make([]string, 0, len(entries))
	for file := range entries {
		keys = append(keys, file)
	}
	sort.Strings(keys)
	result := make([]Change, 0, len(keys))
	for _, file := range keys {
		change := entries[file]
		if change.More {
			result = append(result, change)
			continue
		}
		_, tracked := containsChange(fields, file)
		if tracked {
			if stat, ok := trackedStats[file]; ok {
				change.Additions = stat[0]
				change.Deletions = stat[1]
			}
		} else {
			path := filepath.Join(root, filepath.FromSlash(file))
			info, err := os.Lstat(path)
			if err != nil {
				return nil, err
			}
			if info.Mode().IsRegular() {
				canonical, err := filepath.EvalSymlinks(path)
				if err != nil {
					return nil, err
				}
				if canonical == path && info.Size() <= 4*1024*1024 {
					if data, err := os.ReadFile(path); err == nil && !bytes.ContainsRune(data[:min(len(data), 8000)], 0) {
						if len(data) > 0 {
							count := int64(bytes.Count(data, []byte{'\n'}))
							if data[len(data)-1] != '\n' {
								count++
							}
							change.Additions = count
						}
					}
				}
			}
		}
		if patches {
			runPatch := func() ([]byte, error) {
				args := []string{"--literal-pathspecs", "diff", "--unified=" + strconv.Itoa(lines)}
				args = append(args, common...)
				if tracked {
					args = append(args, revisions...)
					args = append(args, "--", file)
					return gitRead(ctx, root, args...)
				}
				path := filepath.Join(root, filepath.FromSlash(file))
				info, err := os.Lstat(path)
				if err != nil {
					return nil, err
				}
				if !info.Mode().IsRegular() {
					return nil, nil
				}
				canonical, err := filepath.EvalSymlinks(path)
				if err != nil {
					return nil, err
				}
				if canonical != path {
					return nil, nil
				}
				args = append(args, "--no-index", "--", os.DevNull, file)
				out, err := gitRead(ctx, root, args...)
				if gitExit(err, 1) {
					err = nil
				}
				return out, err
			}
			patch, err := runPatch()
			if err != nil {
				return nil, err
			}
			if len(patch) > 256*1024 {
				change.More = true
			} else {
				change.Patch = string(patch)
			}
		}
		result = append(result, change)
	}
	return result, nil
}

func gitExit(err error, code int) bool {
	var e *exec.ExitError
	return errors.As(err, &e) && e.ExitCode() == code
}
func changeKind(code string) string {
	switch code {
	case "A":
		return "added"
	case "D":
		return "deleted"
	default:
		return "modified"
	}
}
func containsChange(fields [][]byte, file string) (int, bool) {
	for i := 1; i < len(fields); i += 2 {
		if string(fields[i]) == file {
			return i, true
		}
	}
	return 0, false
}
