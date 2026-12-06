package project

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const snapshotBudget = 4 << 20
const snapshotFileLimit = 128 << 10

// Capture samples tracked and non-ignored regular files through the caller's scoped root.
// A capture that exceeds the budget is unavailable, not a partial tree.
func Capture(ctx context.Context, root *os.Root, dir string, exclude func(string) bool) (map[string][]byte, error) {
	paths, err := gitRead(ctx, dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", ".")
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	total := 0
	for path := range strings.SplitSeq(string(paths), "\x00") {
		if path == "" || (exclude != nil && exclude(path)) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, ok := files[path]; ok {
			continue
		}
		if !filepath.IsLocal(path) {
			return nil, errors.New("invalid snapshot path")
		}
		info, err := root.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if len(files) >= 2048 || info.Size() > snapshotFileLimit || total+int(info.Size()) > snapshotBudget {
			return nil, errors.New("workspace exceeds snapshot limits")
		}
		file, err := root.Open(path)
		if err != nil {
			return nil, err
		}
		active, err := file.Stat()
		if err != nil || !os.SameFile(info, active) {
			file.Close()
			return nil, errors.New("workspace changed during snapshot")
		}
		data, err := io.ReadAll(io.LimitReader(file, snapshotFileLimit+1))
		file.Close()
		if err != nil {
			return nil, err
		}
		total += len(data)
		if len(data) > snapshotFileLimit || total > snapshotBudget {
			return nil, errors.New("workspace exceeds snapshot limits")
		}
		files[path] = data
	}
	return files, nil
}
