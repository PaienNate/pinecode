package fs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"auth/internal/workspace/hashline"
	"auth/internal/workspace/textenc"
	"auth/internal/workspace/tooling"
)

func relPathHasHiddenSegment(rel string) bool {
	if rel == "" || rel == "." {
		return false
	}
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

// ReadTool returns the read built-in: file contents with optional line window, or directory listing when the path is a directory.
func ReadTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "read",
			Description: "Read a file as text, or list a directory's entries. Text in another encoding (UTF-16, a legacy code page) is converted to UTF-8. A PNG, JPEG, GIF or WebP image (told by its content, not its name) is shown to you as a picture when your model accepts images: use it to look at a screenshot, a diagram or a rendered page instead of guessing from its name; up to 3.75 MB and 8000 pixels a side, a GIF as its first frame. Any other binary file (a PDF, an archive), and a picture your model cannot take, is refused with its type and size instead of its bytes. For files, optional offset and limit select a 1-based line range (offset defaults to 1). For directories, list immediate children or recurse with recursive. Large outputs are truncated; if a file read is truncated, page with offset/limit. Read results are ephemeral: once you move on, an unmarked page collapses to a placeholder. Set keep:true to pin a page whose contents you will need later.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Path to a file or directory (absolute or relative to working directory)",
					},
					"offset": map[string]interface{}{
						"type":        "integer",
						"description": "For files: 1-based start line (optional)",
					},
					"limit": map[string]interface{}{
						"type":        "integer",
						"description": "For files: maximum number of lines to read from offset (optional)",
					},
					"recursive": map[string]interface{}{
						"type":        "boolean",
						"description": "For directories: include subdirectories recursively (default: false)",
					},
					"show_hidden": map[string]interface{}{
						"type":        "boolean",
						"description": "For directories: include dotfiles and dot-directories (default: false)",
					},
					"keep": map[string]interface{}{
						"type":        "boolean",
						"description": "Pin this page in context: it survives eviction until you write to the file (default: false).",
					},
				},
				"required": []string{"path"},
			},
		},
		Execute: executeRead,
	}
}

type readArgs struct {
	Path       string `json:"path"`
	Offset     int    `json:"offset"`
	Limit      int    `json:"limit"`
	Recursive  bool   `json:"recursive"`
	ShowHidden bool   `json:"show_hidden"`
	// Keep pins this page against context eviction. It is consumed by the agent's
	// context-projection pass (internal/agent), not by executeRead.
	Keep bool `json:"keep"`
}

func executeRead(_ context.Context, argsJSON string, env *tooling.Env) (string, error) {
	args, err := tooling.ParseArgs[readArgs](argsJSON)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(args.Path) == "" {
		return "", errors.New("read: path is required")
	}

	path, err := ResolveToolPath(args.Path, env)
	if err != nil {
		return "", err
	}
	if err := checkReadBoundary("read", path, env, IsLocal(args.Path)); err != nil {
		return "", err
	}

	st, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}

	if st.IsDir() {
		return listDirContent(path, args.Recursive, args.ShowHidden, sessionStoreRoot(env.SessionDir))
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("read: %s is not a regular file (mode %s)", args.Path, st.Mode().Type())
	}

	// A picture over the limit is refused by its size on disk, before the
	// whole file is loaded to be refused anyway.
	if st.Size() > readImageMaxBytes {
		if kind := sniffFileHead(path); readImageFormats[kind] != "" {
			return "", oversizedImage(args.Path, kind, st.Size(), env)
		}
	}
	if st.Size() > readTextMaxBytes {
		return "", fmt.Errorf("read: %s is too large (%d bytes, limit %d bytes); inspect it with targeted commands or offset/limit tools",
			args.Path, st.Size(), readTextMaxBytes)
	}
	data, err := readRegularFileBounded(path, readTextMaxBytes)
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}
	if kind := sniffKind(data); readImageFormats[kind] != "" {
		return readImage(args.Path, path, data, kind, env)
	}

	content, err := decodeText(data)
	if err != nil {
		return "", fmt.Errorf("read: %s %w (%s, %d bytes); read shows text files only",
			args.Path, err, sniffKind(data), len(data))
	}
	// The snapshot hashes the whole file; the window is what the model is shown
	// and therefore what it may later edit. Recording the window is what makes
	// "you never read that line" a checkable claim rather than a nag.
	full := content
	lines := hashline.SplitLines(full)
	limit := args.Limit
	if limit <= 0 && env != nil {
		if lineCap := env.OutputLineLimit("read"); lineCap > 0 {
			limit = lineCap
		}
	}
	window := hashline.Window(len(lines), args.Offset, limit)
	if args.Offset > max(1, len(lines)) {
		return "", fmt.Errorf("read: offset %d is beyond end of file (%d lines)", args.Offset, len(lines))
	}

	store := hashline.ForSession(env.SessionID)
	key, err := canonicalPath(path)
	if err != nil {
		return "", fmt.Errorf("read: canonicalize path: %w", err)
	}
	tag := store.Record(key, full, []hashline.Span{window})

	if len(lines) == 0 {
		return hashline.Header(args.Path, tag), nil
	}
	shown := lines[window.Start-1 : window.End]
	out := hashline.Header(args.Path, tag) + "\n" + hashline.NumberLines(shown, window.Start)
	if args.Limit <= 0 && window.End < len(lines) {
		out += fmt.Sprintf("\n[showing lines %d-%d of %d; use offset/limit to read further]", window.Start, window.End, len(lines))
	}
	return out, nil
}

func readRegularFileBounded(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds %d byte limit", path, maxBytes)
	}
	return data, nil
}

// binarySniffLen is how much of a file decodeText looks for a NUL byte in,
// the same window git uses to tell binary from text.
const (
	binarySniffLen   = 8000
	readTextMaxBytes = 10 * 1024 * 1024
)

var (
	errBinaryFile  = errors.New("is a binary file, not text")
	errUndecodable = errors.New("is binary, or text in an encoding that could not be detected")
)

// decodeText returns a file's content as text. A signature the content
// sniffer knows as something other than text (an image, a PDF, an archive) is
// refused; the rest is decoded to UTF-8 the way mentions are (a BOM, UTF-16,
// a legacy code page), so a PNG never reaches the model as pages of noise.
// Content no decoder identifies is refused when it carries a NUL byte and
// returned as it stands otherwise: the providers replace what is not UTF-8.
func decodeText(data []byte) (string, error) {
	if kind := sniffKind(data); !strings.HasPrefix(kind, "text/") && kind != "application/octet-stream" {
		return "", errBinaryFile
	}
	text, _, err := textenc.DecodeToUTF8(data)
	if err == nil {
		return text, nil
	}
	head := data
	if len(head) > binarySniffLen {
		head = head[:binarySniffLen]
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return "", errUndecodable
	}
	return string(data), nil
}

// sniffKind names the sniffed content type of a file, without parameters.
func sniffKind(data []byte) string {
	kind := http.DetectContentType(data)
	if i := strings.IndexByte(kind, ';'); i >= 0 {
		kind = kind[:i]
	}
	return kind
}

const readDirMaxEntries = 2000

var errDirLimitReached = errors.New("directory entry limit reached")

func listDirContent(dirPath string, recursive, showHidden bool, storeRoot string) (string, error) {
	var entries []string
	var err error
	truncated := false
	if recursive {
		err = filepath.Walk(dirPath, func(p string, info os.FileInfo, errWalk error) error {
			if errWalk != nil {
				return nil //nolint:nilerr // an unreadable entry is skipped, not fatal
			}
			rel, relErr := filepath.Rel(dirPath, p)
			if relErr != nil || rel == "." {
				return nil //nolint:nilerr // an unreadable entry is skipped, not fatal
			}
			if storeRoot != "" && isWithinDir(p, storeRoot) {
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if info.IsDir() && info.Name() == "node_modules" {
				return filepath.SkipDir
			}
			if !showHidden && relPathHasHiddenSegment(rel) {
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if len(entries) >= readDirMaxEntries {
				truncated = true
				return errDirLimitReached
			}
			if info.IsDir() {
				entries = append(entries, rel+"/")
			} else {
				entries = append(entries, rel)
			}
			return nil
		})
		if errors.Is(err, errDirLimitReached) {
			err = nil
		}
	} else {
		var des []os.DirEntry
		des, err = os.ReadDir(dirPath)
		for _, de := range des {
			if storeRoot != "" && isWithinDir(filepath.Join(dirPath, de.Name()), storeRoot) {
				continue
			}
			if !showHidden && strings.HasPrefix(de.Name(), ".") {
				continue
			}
			if len(entries) >= readDirMaxEntries {
				truncated = true
				break
			}
			if de.IsDir() {
				entries = append(entries, de.Name()+"/")
			} else {
				entries = append(entries, de.Name())
			}
		}
	}

	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}

	out := strings.Join(entries, "\n")
	if truncated {
		out += fmt.Sprintf("\n\n(truncated at %d entries; target a subdirectory or use list/glob)", readDirMaxEntries)
	}
	return out, nil
}
