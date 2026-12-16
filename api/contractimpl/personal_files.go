package contractimpl

import (
	"context"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"

	"auth/api/contract"
)

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func personalQuickRoots(goos string, home string, stat func(string) (os.FileInfo, error)) []contract.PersonalFileRoot {
	roots := make([]contract.PersonalFileRoot, 0, 8)
	if home != "" {
		slash := filepath.ToSlash(home)
		roots = append(roots, contract.PersonalFileRoot{ID: slash, Label: slash, Path: slash})
	}
	if goos == "windows" {
		for drive := 'C'; drive <= 'Z'; drive++ {
			driveLabel := string(drive) + ":"
			driveOSPath := driveLabel + `\`
			info, err := stat(driveOSPath)
			if err != nil || !info.IsDir() {
				continue
			}
			drivePath := driveLabel + "/"
			roots = append(roots, contract.PersonalFileRoot{ID: drivePath, Label: driveLabel, Path: drivePath})
		}
	} else {
		roots = append(roots, contract.PersonalFileRoot{ID: "/", Label: "/", Path: "/"})
	}
	return roots
}

func personalParentDir(slashDir string) string {
	if slashDir == "" || slashDir == "/" {
		return ""
	}
	if len(slashDir) == 3 && slashDir[1] == ':' && slashDir[2] == '/' {
		return ""
	}
	trimmed := strings.TrimRight(slashDir, "/")
	idx := strings.LastIndexByte(trimmed, '/')
	if idx < 0 {
		return ""
	}
	if idx == 0 {
		return "/"
	}
	parent := trimmed[:idx]
	if len(parent) == 2 && parent[1] == ':' {
		return parent + "/"
	}
	return parent
}

func personalEntryJoin(slashDir, name string) string {
	if slashDir == "" || slashDir == "." {
		return name
	}
	if strings.HasSuffix(slashDir, "/") {
		return slashDir + name
	}
	return slashDir + "/" + name
}

func sortFileEntries(entries []contract.FileSystemEntry) {
	slices.SortStableFunc(entries, func(a, b contract.FileSystemEntry) int {
		if a.Type == b.Type {
			return 0
		}
		if a.Type == "directory" {
			return -1
		}
		return 1
	})
}

func personalHomeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", huma.Error404NotFound("home directory is unavailable")
	}
	if eval, evalErr := filepath.EvalSymlinks(home); evalErr == nil {
		return eval, nil
	}
	return filepath.Clean(home), nil
}

func (d Deps) personalFile(ctx context.Context, op string, in *contract.PersonalFileRequest, data []byte) (any, error) {
	if configured := strings.TrimSpace(os.Getenv("PINECODE_PERSONAL_FILE_ROOT")); configured != "" {
		return d.personalFileConfined(ctx, configured, op, in, data)
	}
	return d.personalFileHost(ctx, op, in, data)
}

func (d Deps) personalFileConfined(ctx context.Context, configured string, op string, in *contract.PersonalFileRequest, data []byte) (any, error) {
	if !filepath.IsAbs(configured) {
		return nil, humaBadRequest("PINECODE_PERSONAL_FILE_ROOT must be an absolute path")
	}
	canonical, err := filepath.EvalSymlinks(configured)
	if err != nil {
		return nil, huma.Error404NotFound("personal files root not found")
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, fsError(canonical, err)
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
		slashPath := ""
		if path != "." {
			slashPath = filepath.ToSlash(path)
		}
		response := &contract.PersonalFileListResponse{}
		response.Body.Path = slashPath
		response.Body.Parent = personalParentDir(slashPath)
		response.Body.Home = ""
		response.Body.Roots = []contract.PersonalFileRoot{}
		response.Body.Data = make([]contract.FileSystemEntry, 0, len(entries))
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			response.Body.Data = append(response.Body.Data, contract.FileSystemEntry{
				Path: contract.RelativePath(filepath.ToSlash(filepath.Join(path, entry.Name()))),
				Type: fileKind(entry),
			})
		}
		sortFileEntries(response.Body.Data)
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
		return servePersonalDownload(file)
	default:
		return nil, huma.Error404NotFound("unknown personal file operation")
	}
}

func resolveHostPersonalPath(raw string, home string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "." {
		return home
	}
	if runtime.GOOS == "windows" && len(trimmed) == 2 && trimmed[1] == ':' {
		return strings.ToUpper(trimmed) + `\`
	}
	cleaned := filepath.Clean(filepath.FromSlash(trimmed))
	if filepath.IsAbs(cleaned) {
		return cleaned
	}
	return filepath.Join(home, cleaned)
}

func (d Deps) personalFileHost(ctx context.Context, op string, in *contract.PersonalFileRequest, data []byte) (any, error) {
	home, err := personalHomeDir()
	if err != nil {
		return nil, err
	}
	if op != "personal.files.list" && strings.TrimSpace(in.Path) == "" {
		return nil, humaBadRequest("invalid personal file path")
	}
	target := resolveHostPersonalPath(in.Path, home)
	switch op {
	case "personal.files.list":
		entries, err := os.ReadDir(target)
		if err != nil {
			return nil, fsError(target, err)
		}
		slashDir := filepath.ToSlash(target)
		if runtime.GOOS == "windows" && len(slashDir) == 2 && slashDir[1] == ':' {
			slashDir += "/"
		}
		response := &contract.PersonalFileListResponse{}
		response.Body.Path = slashDir
		response.Body.Parent = personalParentDir(slashDir)
		response.Body.Home = filepath.ToSlash(home)
		response.Body.Roots = personalQuickRoots(runtime.GOOS, home, os.Stat)
		response.Body.Data = make([]contract.FileSystemEntry, 0, len(entries))
		for _, entry := range entries {
			kind := fileKind(entry)
			if entry.Type()&os.ModeSymlink != 0 {
				if info, statErr := os.Stat(filepath.Join(target, entry.Name())); statErr == nil && info.IsDir() {
					kind = "directory"
				}
			}
			response.Body.Data = append(response.Body.Data, contract.FileSystemEntry{
				Path: contract.RelativePath(personalEntryJoin(slashDir, entry.Name())),
				Type: kind,
			})
		}
		sortFileEntries(response.Body.Data)
		return response, nil
	case "personal.files.mkdir":
		if err := os.Mkdir(target, 0755); err != nil {
			return nil, fsError(target, err)
		}
		return &contract.PersonalFileMkdirResponse{}, nil
	case "personal.files.upload":
		parent := filepath.Dir(target)
		base := filepath.Base(target)
		parentRoot, err := os.OpenRoot(parent)
		if err != nil {
			return nil, fsError(target, err)
		}
		defer parentRoot.Close()
		result, err := uploadNewFile(ctx, parentRoot, base, data)
		if err != nil {
			return nil, err
		}
		return &contract.FsUploadResponse{Body: contract.FsUploadResult{Path: personalEntryJoin(filepath.ToSlash(parent), filepath.ToSlash(result))}}, nil
	case "personal.files.download":
		file, err := os.Open(target)
		if err != nil {
			return nil, fsError(target, err)
		}
		return servePersonalDownload(file)
	default:
		return nil, huma.Error404NotFound("unknown personal file operation")
	}
}

func servePersonalDownload(file *os.File) (any, error) {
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
		disposition := mime.FormatMediaType("attachment", map[string]string{"filename": stat.Name()})
		if disposition == "" {
			disposition = "attachment"
		}
		ctx.SetHeader("Content-Disposition", disposition)
		ctx.SetHeader("X-Content-Type-Options", "nosniff")
		ctx.SetHeader("Content-Security-Policy", "sandbox; default-src 'none'")
		http.ServeContent(g.Writer, g.Request, stat.Name(), stat.ModTime(), file)
	}}, nil
}
