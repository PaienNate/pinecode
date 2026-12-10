package llm

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	acpsdk "github.com/coder/acp-go-sdk"
)

const acpClientFileMaxBytes = 8 << 20 // 8 MiB

type acpSessionFSRoots struct {
	cwd        string
	extraRoots []string
}

// acpClientFS serves ACP client filesystem requests (fs/read_text_file and
// fs/write_text_file) strictly confined to each session's workspace roots,
// resolving symlinks (including above missing directories) before access.
type acpClientFS struct {
	mu    sync.RWMutex
	roots map[string]acpSessionFSRoots
}

func newACPClientFS() *acpClientFS {
	return &acpClientFS{
		roots: map[string]acpSessionFSRoots{},
	}
}

func (f *acpClientFS) registerSession(sessionID, cwd string, extraRoots []string) {
	if sessionID == "" {
		return
	}
	copied := make([]string, 0, len(extraRoots))
	for _, r := range extraRoots {
		if trimmed := strings.TrimSpace(r); trimmed != "" {
			copied = append(copied, filepath.Clean(trimmed))
		}
	}
	f.mu.Lock()
	f.roots[sessionID] = acpSessionFSRoots{
		cwd:        filepath.Clean(strings.TrimSpace(cwd)),
		extraRoots: copied,
	}
	f.mu.Unlock()
}

func (f *acpClientFS) forgetSession(sessionID string) {
	if sessionID == "" {
		return
	}
	f.mu.Lock()
	delete(f.roots, sessionID)
	f.mu.Unlock()
}

func (f *acpClientFS) sessionRoots(sessionID string) (acpSessionFSRoots, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	r, ok := f.roots[sessionID]
	return r, ok
}

func acpIsInsideRoot(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if rel == "." || rel == "" {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

// resolveScopedPath resolves requestPath relative to the session's cwd,
// canonicalizes symlinks down to the deepest existing ancestor (rejecting
// dangling symlinks), and verifies containment inside allowed roots.
func (f *acpClientFS) resolveScopedPath(sessionID, requestPath string) (string, *acpsdk.RequestError) {
	requestPath = strings.TrimSpace(requestPath)
	if requestPath == "" {
		return "", acpsdk.NewInvalidParams(map[string]any{"error": "path is required"})
	}
	outside := func() *acpsdk.RequestError {
		return acpsdk.NewInvalidParams(map[string]any{
			"error": fmt.Sprintf("path %q is outside the session workspace", requestPath),
		})
	}
	sr, ok := f.sessionRoots(sessionID)
	if !ok || (sr.cwd == "" && len(sr.extraRoots) == 0) {
		return "", outside()
	}

	var resolved string
	if filepath.IsAbs(requestPath) {
		resolved = filepath.Clean(requestPath)
	} else if sr.cwd != "" {
		resolved = filepath.Clean(filepath.Join(sr.cwd, requestPath))
	} else {
		return "", outside()
	}

	// Canonicalize the deepest existing ancestor so symlinks above missing
	// directories cannot escape the workspace. Reject dangling symlinks.
	candidate := resolved
	var missingSuffix []string
	var realPath string
	for {
		canonical, err := filepath.EvalSymlinks(candidate)
		if err == nil {
			parts := append([]string{canonical}, missingSuffix...)
			realPath = filepath.Join(parts...)
			break
		}
		// Walk up only past genuinely missing entries; if Lstat succeeds
		// (e.g. a dangling symlink) or fails with non-NotExist, reject.
		if _, lerr := os.Lstat(candidate); lerr == nil || !os.IsNotExist(lerr) {
			return "", outside()
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			return "", outside()
		}
		missingSuffix = append([]string{filepath.Base(candidate)}, missingSuffix...)
		candidate = parent
	}

	allowed := make([]string, 0, 1+len(sr.extraRoots))
	if sr.cwd != "" {
		allowed = append(allowed, sr.cwd)
	}
	allowed = append(allowed, sr.extraRoots...)

	for _, root := range allowed {
		canonRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			canonRoot = filepath.Clean(root)
		}
		if acpIsInsideRoot(canonRoot, realPath) {
			return realPath, nil
		}
	}
	return "", outside()
}

func (f *acpClientFS) readTextFile(req acpReadTextFileRequest) (acpReadTextFileResponse, *acpsdk.RequestError) {
	target, reqErr := f.resolveScopedPath(req.SessionID, req.Path)
	if reqErr != nil {
		return acpReadTextFileResponse{}, reqErr
	}
	info, err := os.Stat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return acpReadTextFileResponse{}, &acpsdk.RequestError{
				Code:    -32002,
				Message: "Resource not found",
				Data:    map[string]any{"path": req.Path},
			}
		}
		return acpReadTextFileResponse{}, acpsdk.NewInternalError(map[string]any{"error": err.Error()})
	}
	if !info.Mode().IsRegular() || info.Size() > acpClientFileMaxBytes {
		return acpReadTextFileResponse{}, acpsdk.NewInvalidParams(map[string]any{
			"error": fmt.Sprintf("file %q is not a readable text file under %d bytes", req.Path, acpClientFileMaxBytes),
		})
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return acpReadTextFileResponse{}, acpsdk.NewInternalError(map[string]any{"error": err.Error()})
	}
	if len(data) > acpClientFileMaxBytes {
		return acpReadTextFileResponse{}, acpsdk.NewInvalidParams(map[string]any{
			"error": fmt.Sprintf("file %q exceeds %d bytes", req.Path, acpClientFileMaxBytes),
		})
	}
	if !utf8.Valid(data) {
		return acpReadTextFileResponse{}, acpsdk.NewInvalidParams(map[string]any{
			"error": fmt.Sprintf("file %q is not valid UTF-8 text", req.Path),
		})
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return acpReadTextFileResponse{}, acpsdk.NewInvalidParams(map[string]any{
			"error": fmt.Sprintf("file %q contains binary data", req.Path),
		})
	}
	text := string(data)
	if req.Line == nil && req.Limit == nil {
		return acpReadTextFileResponse{Content: text}, nil
	}
	// ACP lines are 1-indexed; limit is a line count.
	lines := strings.Split(text, "\n")
	start := 0
	if req.Line != nil && *req.Line > 1 {
		start = *req.Line - 1
	}
	if start >= len(lines) {
		return acpReadTextFileResponse{Content: ""}, nil
	}
	end := len(lines)
	if req.Limit != nil {
		if *req.Limit <= 0 {
			return acpReadTextFileResponse{Content: ""}, nil
		}
		if start+*req.Limit < end {
			end = start + *req.Limit
		}
	}
	return acpReadTextFileResponse{Content: strings.Join(lines[start:end], "\n")}, nil
}

func (f *acpClientFS) writeTextFile(req acpWriteTextFileRequest) (acpWriteTextFileResponse, *acpsdk.RequestError) {
	if len(req.Content) > acpClientFileMaxBytes {
		return acpWriteTextFileResponse{}, acpsdk.NewInvalidParams(map[string]any{
			"error": fmt.Sprintf("content exceeds %d bytes", acpClientFileMaxBytes),
		})
	}
	target, reqErr := f.resolveScopedPath(req.SessionID, req.Path)
	if reqErr != nil {
		return acpWriteTextFileResponse{}, reqErr
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return acpWriteTextFileResponse{}, acpsdk.NewInternalError(map[string]any{"error": err.Error()})
	}
	// Re-verify after creating directories in case of concurrent symlink swap.
	if _, reqErr := f.resolveScopedPath(req.SessionID, target); reqErr != nil {
		return acpWriteTextFileResponse{}, reqErr
	}
	if err := os.WriteFile(target, []byte(req.Content), 0o644); err != nil {
		return acpWriteTextFileResponse{}, acpsdk.NewInternalError(map[string]any{"error": err.Error()})
	}
	return acpWriteTextFileResponse{}, nil
}
