package contractimpl

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"

	"auth/api/contract"
)

func (d Deps) personalRoot(header string) (*os.Root, error) {
	base := os.Getenv("PINECODE_PERSONAL_FILE_ROOT")
	password := os.Getenv("PINECODE_PERSONAL_FILE_PASSWORD")
	if !filepath.IsAbs(base) || password == "" {
		return nil, huma.Error404NotFound("personal files are not configured")
	}
	req := http.Request{Header: http.Header{"Authorization": {header}}}
	user, provided, ok := req.BasicAuth()
	expected, actual := sha256.Sum256([]byte(password)), sha256.Sum256([]byte(provided))
	if !ok || user != "opencode" || subtle.ConstantTimeCompare(expected[:], actual[:]) != 1 {
		return nil, huma.Error401Unauthorized("personal files require the server password")
	}
	canonical, err := filepath.EvalSymlinks(base)
	if err != nil {
		return nil, huma.Error404NotFound("personal files are not configured")
	}
	for _, root := range []string{d.Directory, os.Getenv("PINECODE_FILE_ROOT")} {
		if root == "" {
			continue
		}
		workspace, err := filepath.EvalSymlinks(root)
		if err != nil || pathWithin(workspace, canonical) || pathWithin(canonical, workspace) {
			return nil, huma.Error404NotFound("personal files require a separate configured directory")
		}
	}
	return os.OpenRoot(canonical)
}

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func (d Deps) personalFile(ctx context.Context, op string, in *contract.PersonalFileRequest, data []byte) (any, error) {
	root, err := d.personalRoot(in.Authorization)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	path := filepath.Clean(in.Path)
	if !filepath.IsLocal(path) || (path == "." && op != "personal.files.list") {
		return nil, humaBadRequest("invalid personal file path")
	}
	switch op {
	case "personal.files.list":
		entries, err := fs.ReadDir(root.FS(), path)
		if err != nil {
			return nil, fsError(path, err)
		}
		response := &contract.PersonalFileListResponse{}
		response.Body.Data = make([]contract.FileSystemEntry, 0, len(entries))
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			response.Body.Data = append(response.Body.Data, contract.FileSystemEntry{Path: contract.RelativePath(filepath.ToSlash(filepath.Join(path, entry.Name()))), Type: fileKind(entry)})
		}
		return response, nil
	case "personal.files.mkdir":
		if err := root.Mkdir(path, 0700); err != nil {
			return nil, fsError(path, err)
		}
		return &contract.PersonalFileMkdirResponse{}, nil
	case "personal.files.upload":
		result, err := uploadNewFile(ctx, root, path, data)
		if err != nil {
			return nil, err
		}
		return &contract.FsUploadResponse{Body: contract.FsUploadResult{Path: filepath.ToSlash(result)}}, nil
	case "personal.files.download":
		file, err := root.Open(path)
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
			ctx.SetHeader("Cache-Control", "no-store")
			ctx.SetHeader("Content-Type", "application/octet-stream")
			ctx.SetHeader("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": stat.Name()}))
			ctx.SetHeader("X-Content-Type-Options", "nosniff")
			ctx.SetHeader("Content-Security-Policy", "sandbox; default-src 'none'")
			http.ServeContent(g.Writer, g.Request, stat.Name(), stat.ModTime(), file)
		}}, nil
	default:
		return nil, huma.Error404NotFound("unknown personal file operation")
	}
}
