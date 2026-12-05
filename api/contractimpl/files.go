package contractimpl

import (
	"auth/api/contract"
	"context"
	"crypto/rand"
	"errors"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// fileRoot opens the requested subdirectory relative to a server-owned root.
// The requested location itself is not authorization to open an arbitrary directory.
func (d Deps) fileRoot(directory string) (*os.Root, error) {
	base := d.Directory
	if value := os.Getenv("PINECODE_FILE_ROOT"); value != "" {
		base = value
	}
	rel, err := filepath.Rel(base, directory)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, huma.Error403Forbidden("location is outside configured file root")
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.OpenRoot(rel)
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
	root, err := d.fileRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := openScoped(root, dir, in.Path)
	if err != nil {
		return nil, fsError(in.Path, err)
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
	path := filepath.Clean(in.Path)
	if filepath.IsAbs(path) {
		path, err = filepath.Rel(dir, path)
		if err != nil {
			return nil, err
		}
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
	defer file.Close()
	entries, err := file.ReadDir(-1)
	if err != nil {
		return nil, fsError(path, err)
	}
	data := make([]contract.FileSystemEntry, 0, len(entries))
	for _, entry := range entries {
		data = append(data, contract.FileSystemEntry{Path: contract.RelativePath(filepath.Join(path, entry.Name())), Type: fileKind(entry)})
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
	defer root.Remove(temp)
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
	return &contract.ExperimentalFsWriteResponse{Body: contract.ExperimentalFsWriteResponseBody{Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)}, Data: contract.FileSystemWrite{Path: contract.AbsolutePath(filepath.Join(base, path))}}}, nil
}
