package contractimpl

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"

	"auth/api/contract"
)

// fileRoot opens the directory the client named. A self-hosted server works on
// the machine the user is sitting at, so projects and the folder picker may
// open any directory on the host unless the operator explicitly confines file
// APIs with PINECODE_FILE_ROOT. PineCode's own runtime data directory (./data)
// is always blocked.
func (d Deps) fileRoot(directory string) (*os.Root, error) {
	cleanDir := filepath.Clean(directory)
	resolvedDir := canonicalPath(cleanDir)
	if root := strings.TrimSpace(os.Getenv("PINECODE_FILE_ROOT")); root != "" {
		if !pathWithinCanonical(resolvedDir, canonicalPath(root)) {
			return nil, humaBadRequest("path is outside configured PINECODE_FILE_ROOT")
		}
	}
	if dataDir, err := filepath.Abs("./data"); err == nil {
		if info, statErr := os.Stat(dataDir); statErr == nil && info.IsDir() {
			if pathWithinCanonical(resolvedDir, canonicalPath(dataDir)) {
				return nil, humaBadRequest("path overlaps server data directory")
			}
		}
	}
	return os.OpenRoot(cleanDir)
}

func canonicalPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		return eval
	}
	return abs
}

func pathWithinCanonical(resolvedTarget, resolvedRoot string) bool {
	rel, err := filepath.Rel(resolvedRoot, resolvedTarget)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func pathWithinRoot(target, root string) bool {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	if eval, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = eval
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	if eval, err := filepath.EvalSymlinks(absTarget); err == nil {
		absTarget = eval
	}
	return pathWithinCanonical(absTarget, absRoot)
}

func fsError(path string, err error) error {
	if errors.Is(err, os.ErrNotExist) {
		msg := "file not found: " + path
		return &taggedError{message: msg, body: contract.FileNotFoundErrorEncoded{Tag: "FileNotFoundError", Message: msg, Path: path}}
	}
	return humaBadRequest(err.Error())
}
func (d Deps) fileRead(in *contract.FsReadRequest) (any, error) {
	dir, err := d.resolve(in.LocationDirectory)
	if err != nil {
		return nil, err
	}
	path := in.Path
	if filepath.IsAbs(path) {
		// A file named by absolute path is read on its own: the project picker
		// can reach any folder on the machine.
		dir, path = filepath.Dir(path), filepath.Base(path)
	}
	root, err := d.fileRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := openScoped(root, dir, path)
	if err != nil {
		return nil, fsError(path, err)
	}
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		file.Close()
		return nil, humaBadRequest("not a regular file")
	}
	return &contract.FsReadResponse{Body: func(ctx huma.Context) {
		defer file.Close()
		g := humagin.Unwrap(ctx)
		ctx.SetHeader("X-Content-Type-Options", "nosniff")
		ctx.SetHeader("Content-Security-Policy", "sandbox; default-src 'none'")
		http.ServeContent(g.Writer, g.Request, stat.Name(), stat.ModTime(), file)
	}}, nil
}
func fileKind(entry fs.DirEntry) string {
	if entry.IsDir() {
		return "directory"
	}
	return "file"
}
func (d Deps) fileList(in *contract.FsListRequest) (any, error) {
	dir, err := d.resolve(in.LocationDirectory)
	if err != nil {
		return nil, err
	}
	// The folder to list: an absolute path names itself (the picker browses the
	// machine and may point anywhere), a relative one is joined to the location.
	// This mirrors fileRead and the reference contract, which lists an absolute
	// path "including parents and siblings outside its directory" and keeps
	// entry paths relative to the requested location: listing does not switch
	// locations, so a virtual "/api/..." path lists instead of failing with
	// "outside workspace".
	target := filepath.Clean(in.Path)
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	root, err := d.fileRoot(target)
	if err != nil {
		return nil, fsError(target, err)
	}
	defer root.Close()
	file, err := root.Open(".")
	if err != nil {
		return nil, fsError(target, err)
	}
	defer file.Close()
	entries, err := file.ReadDir(-1)
	if err != nil {
		return nil, fsError(target, err)
	}
	data := make([]contract.FileSystemEntry, 0, len(entries))
	for _, entry := range entries {
		relative, relErr := filepath.Rel(dir, filepath.Join(target, entry.Name()))
		if relErr != nil {
			relative = filepath.Join(target, entry.Name())
		}
		data = append(data, contract.FileSystemEntry{Path: contract.RelativePath(relative), Type: fileKind(entry)})
	}
	return &contract.FsListResponse{Body: contract.FsListResponseBody{Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)}, Data: data}}, nil
}
func (d Deps) fileFind(ctx context.Context, in *contract.FsFindRequest) (any, error) {
	dir, err := d.resolve(in.LocationDirectory)
	if err != nil {
		return nil, err
	}
	limit := 100
	if in.Limit != "" {
		n, err := strconv.Atoi(in.Limit)
		if err != nil || n <= 0 {
			return nil, humaBadRequest("invalid limit")
		}
		limit = min(n, 1000)
	}
	root, err := d.fileRoot(dir)
	if err != nil {
		return nil, fsError(dir, err)
	}
	defer root.Close()
	data := []contract.FileSystemEntry{}
	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if path == "." {
			return nil
		}
		if entry.IsDir() && (entry.Name() == ".git" || entry.Name() == "node_modules") {
			return fs.SkipDir
		}
		kind := fileKind(entry)
		if (in.Type == "" || in.Type == kind) && strings.Contains(strings.ToLower(path), strings.ToLower(in.Query)) {
			data = append(data, contract.FileSystemEntry{Path: contract.RelativePath(path), Type: kind})
			if len(data) == limit {
				return fs.SkipAll
			}
		}
		return nil
	})
	if err != nil {
		return nil, fsError(dir, err)
	}
	return &contract.FsFindResponse{Body: contract.FsFindResponseBody{Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)}, Data: data}}, nil
}

var privateUploads = sync.OnceValues(func() (string, error) { return os.MkdirTemp("", "pinecode-uploads-") })

func uploadRelative(path string) (string, bool) {
	base, err := privateUploads()
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(base, path)
	return rel, err == nil && filepath.IsLocal(rel) && rel != "."
}
func (d Deps) fileWrite(in *contract.ExperimentalFsWriteRequest) (any, error) {
	dir, err := d.resolve(in.LocationDirectory)
	if err != nil {
		return nil, err
	}
	base := dir
	path := in.Path
	if filepath.IsAbs(path) {
		if rel, upload := uploadRelative(path); upload {
			base, err = privateUploads()
			if err != nil {
				return nil, err
			}
			path = rel
		} else {
			path, err = filepath.Rel(dir, path)
			if err != nil {
				return nil, err
			}
		}
	}
	if !filepath.IsLocal(path) || path == "." {
		return nil, humaBadRequest("invalid write path")
	}
	var root *os.Root
	if base == dir {
		root, err = d.fileRoot(dir)
	} else {
		root, err = os.OpenRoot(base)
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	parent := filepath.Dir(path)
	if err := root.MkdirAll(parent, 0700); err != nil {
		return nil, fsError(path, err)
	}
	temp := filepath.Join(parent, ".pine-upload-"+rand.Text())
	file, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, fsError(path, err)
	}
	defer func() { _ = root.Remove(temp) }()
	_, err = file.Write(in.RawBody)
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = root.Rename(temp, path)
	}
	if err != nil {
		return nil, fsError(path, err)
	}
	fullPath := filepath.Join(base, path)
	if base == dir {
		contract.PublishLocatedEvent("filesystem.changed", dir, map[string]any{"file": fullPath, "event": "add"})
	}
	return &contract.ExperimentalFsWriteResponse{Body: contract.ExperimentalFsWriteResponseBody{Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)}, Data: contract.FileSystemWrite{Path: contract.AbsolutePath(fullPath)}}}, nil
}

func resolveFSPath(baseDir, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", humaBadRequest("path is required")
	}
	cleaned := filepath.Clean(filepath.FromSlash(trimmed))
	if cleaned == "." || cleaned == ".." {
		return "", humaBadRequest("invalid path")
	}
	if !filepath.IsAbs(cleaned) {
		if !filepath.IsLocal(cleaned) {
			return "", humaBadRequest("invalid path")
		}
		cleaned = filepath.Join(baseDir, cleaned)
	}
	base := filepath.Base(cleaned)
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return "", humaBadRequest("invalid path")
	}
	return cleaned, nil
}

func (d Deps) fileMkdir(in *contract.FsMkdirRequest) (any, error) {
	dir, err := d.resolve(in.LocationDirectory)
	if err != nil {
		return nil, err
	}
	target, err := resolveFSPath(dir, in.Body.Path)
	if err != nil {
		return nil, err
	}
	parentDir := filepath.Dir(target)
	baseName := filepath.Base(target)
	root, err := d.fileRoot(parentDir)
	if err != nil {
		return nil, fsError(target, err)
	}
	defer root.Close()
	if err := root.Mkdir(baseName, 0o750); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, huma.Error409Conflict("a file or folder with this name already exists")
		}
		return nil, fsError(target, err)
	}
	if pathWithinRoot(target, dir) {
		contract.PublishLocatedEvent("filesystem.changed", dir, map[string]any{"file": target, "event": "add"})
	}
	return &contract.FsMkdirResponse{Body: contract.FsUploadResult{Path: filepath.ToSlash(target)}}, nil
}

func (d Deps) fileRename(in *contract.FsRenameRequest) (any, error) {
	dir, err := d.resolve(in.LocationDirectory)
	if err != nil {
		return nil, err
	}
	fromTarget, err := resolveFSPath(dir, in.Body.From)
	if err != nil {
		return nil, err
	}
	toTarget, err := resolveFSPath(dir, in.Body.To)
	if err != nil {
		return nil, err
	}
	if fromTarget == toTarget {
		return &contract.FsRenameResponse{Body: contract.FsUploadResult{Path: filepath.ToSlash(toTarget)}}, nil
	}
	fromParentRoot, err := d.fileRoot(filepath.Dir(fromTarget))
	if err != nil {
		return nil, fsError(fromTarget, err)
	}
	defer fromParentRoot.Close()
	if _, err := fromParentRoot.Stat(filepath.Base(fromTarget)); err != nil {
		return nil, fsError(fromTarget, err)
	}
	toParentRoot, err := d.fileRoot(filepath.Dir(toTarget))
	if err != nil {
		return nil, fsError(toTarget, err)
	}
	defer toParentRoot.Close()
	if _, err := toParentRoot.Stat(filepath.Base(toTarget)); err == nil {
		return nil, huma.Error409Conflict("a file or folder with this name already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fsError(toTarget, err)
	}
	if err := os.Rename(fromTarget, toTarget); err != nil {
		return nil, fsError(toTarget, err)
	}
	if pathWithinRoot(fromTarget, dir) {
		contract.PublishLocatedEvent("filesystem.changed", dir, map[string]any{"file": fromTarget, "event": "unlink"})
	}
	if pathWithinRoot(toTarget, dir) {
		contract.PublishLocatedEvent("filesystem.changed", dir, map[string]any{"file": toTarget, "event": "add"})
	}
	return &contract.FsRenameResponse{Body: contract.FsUploadResult{Path: filepath.ToSlash(toTarget)}}, nil
}
