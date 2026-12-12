package canvas

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"auth/internal/workspace/webfs"
)

var utf8BOM = []byte{0xef, 0xbb, 0xbf}
var boardWrites sync.Mutex

const MaxPageBytes = 10 << 20

type ShowRequest struct {
	Path   string `json:"path"`
	File   string `json:"file"`
	Title  string `json:"title"`
	Device string `json:"device"`
	Root   string `json:"root"`
	Frame  string `json:"frame"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type Reference struct {
	File  string `json:"file"`
	Frame string `json:"frame,omitempty"`
}

type Frame struct {
	Workspace, Page, Root string
}

func localPath(path string) bool {
	return filepath.IsLocal(path) && !strings.Contains(path, `\`) && !webfs.HasDotSegment(path)
}

func boardPath(path string) bool {
	return localPath(path) && strings.EqualFold(filepath.Ext(path), ".canvas")
}

func openDocument(root *os.Root, path string) (*Document, error) {
	if !boardPath(path) {
		return nil, errors.New("expected a workspace-relative .canvas path")
	}
	if webfs.HiddenTarget(root.Name(), path) {
		return nil, errors.New("hidden canvas path")
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseDocument(f)
}

func frameFor(root *os.Root, page string) (Frame, error) {
	if !localPath(page) || !webfs.IsHTML(page) || webfs.HiddenTarget(root.Name(), page) {
		return Frame{}, errors.New("expected a workspace HTML file outside hidden directories")
	}
	folder := filepath.Dir(page)
	if folder == "." {
		return Frame{}, errors.New("put the preview page in a dedicated subdirectory")
	}
	dir, err := openFrameRoot(Frame{Workspace: root.Name(), Root: filepath.ToSlash(folder)})
	if err != nil {
		return Frame{}, err
	}
	defer dir.Close()
	info, err := dir.Stat(filepath.Base(page))
	if err != nil {
		return Frame{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxPageBytes {
		return Frame{}, errors.New("preview must be a regular HTML file up to 10 MiB")
	}
	return Frame{Workspace: root.Name(), Page: filepath.ToSlash(page), Root: filepath.ToSlash(folder)}, nil
}

func Lookup(directory, file, id string) (Frame, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Frame{}, err
	}
	defer root.Close()
	doc, err := openDocument(root, file)
	if err != nil {
		return Frame{}, err
	}
	i := doc.findNode(id)
	if i < 0 || doc.nodes[i].str("type") != NodeFile {
		return Frame{}, errors.New("canvas frame not found")
	}
	return frameFor(root, doc.nodes[i].str("file"))
}

func References(directory, file string) ([]Reference, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	doc, err := openDocument(root, file)
	if err != nil {
		return nil, err
	}
	var refs []Reference
	for _, node := range doc.nodes {
		if node.str("type") == NodeFile && webfs.IsHTML(node.str("file")) && node.str("id") != "" {
			refs = append(refs, Reference{File: file, Frame: node.str("id")})
		}
	}
	return refs, nil
}

func dimensions(req ShowRequest) (int, int, error) {
	if req.Width != 0 || req.Height != 0 {
		if req.Width < 320 || req.Width > 3840 || req.Height < 320 || req.Height > 4320 {
			return 0, 0, errors.New("custom preview requires width 320–3840 and height 320–4320")
		}
		return req.Width, req.Height, nil
	}
	switch req.Device {
	case "", "desktop":
		return 1280, 800, nil
	case "tablet":
		return 820, 1180, nil
	case "phone":
		return 390, 844, nil
	default:
		return 0, 0, errors.New("unknown device; use desktop, tablet or phone")
	}
}

func Show(directory string, req ShowRequest) (Reference, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Reference{}, err
	}
	defer root.Close()
	if boardPath(req.Path) {
		if _, err := openDocument(root, req.Path); err != nil {
			return Reference{}, err
		}
		return Reference{File: req.Path}, nil
	}
	frame, err := frameFor(root, req.Path)
	if err != nil {
		return Reference{}, err
	}
	if req.Root != "" && (!localPath(req.Root) || filepath.ToSlash(filepath.Clean(req.Root)) != frame.Root) {
		return Reference{}, errors.New("preview root must be the page's directory")
	}
	width, height, err := dimensions(req)
	if err != nil {
		return Reference{}, err
	}
	file := req.File
	if file == "" {
		file = "canvas/" + filepath.Base(frame.Root) + ".canvas"
	}
	if !boardPath(file) {
		return Reference{}, errors.New("invalid canvas path")
	}
	boardWrites.Lock()
	defer boardWrites.Unlock()
	doc, err := openDocument(root, file)
	if errors.Is(err, os.ErrNotExist) {
		doc = &Document{newlineAtEnd: true}
	} else if err != nil {
		return Reference{}, err
	}
	index := -1
	if req.Frame != "" {
		index = doc.findNode(req.Frame)
		if index < 0 || doc.nodes[index].str("type") != NodeFile {
			return Reference{}, errors.New("canvas frame not found")
		}
	} else {
		for i, n := range doc.nodes {
			if n.str("type") == NodeFile && n.str("file") == frame.Page && n.num("width") == width && n.num("height") == height {
				index = i
				break
			}
		}
	}
	if index < 0 {
		if len(doc.nodes) >= 256 {
			return Reference{}, errors.New("canvas node limit reached")
		}
		var node object
		x := 0
		for _, n := range doc.nodes {
			x = max(x, n.num("x")+n.num("width")+48)
		}
		node.set("id", newNodeID())
		node.set("type", NodeFile)
		node.set("x", x)
		node.set("y", 0)
		doc.nodes = append(doc.nodes, node)
		index = len(doc.nodes) - 1
	}
	n := &doc.nodes[index]
	n.set("file", frame.Page)
	n.set("width", width)
	n.set("height", height)
	if req.Title != "" {
		var extension object
		if raw, ok := n.get(coddyExt); ok {
			_ = extension.UnmarshalJSON(raw)
		}
		extension.set("title", cut(req.Title, 300))
		n.set(coddyExt, extension)
	}
	if err := writeDocument(root, file, doc.Marshal()); err != nil {
		return Reference{}, err
	}
	return Reference{File: file, Frame: n.str("id")}, nil
}

func writeDocument(root *os.Root, file string, data []byte) error {
	if len(data) > maxDocumentBytes {
		return errors.New("canvas document exceeds size limit")
	}
	folder := filepath.Dir(file)
	if err := root.MkdirAll(folder, 0700); err != nil {
		return err
	}
	parent, err := root.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer parent.Close()
	perm := os.FileMode(0644)
	if info, statErr := parent.Stat(filepath.Base(file)); statErr == nil {
		perm = info.Mode().Perm()
	}
	temp := ".pine-canvas-" + rand.Text()
	f, err := parent.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer func() { _ = parent.Remove(temp) }()
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return fmt.Errorf("write canvas: %w", err)
	}
	return parent.Rename(temp, filepath.Base(file))
}

// ReportKey distinguishes frames in different boards even when their node IDs match.
func ReportKey(ref Reference) string { return ref.File + "\x00" + ref.Frame }
