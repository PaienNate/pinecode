package skills

import (
	"embed"
	"io/fs"
	"path"
	"strings"
)

//go:embed all:bundled
var bundledFiles embed.FS

// Bundled returns the skills that ship with this server.
//
// They are the same instruction files the reference implementation ships, so a
// reader who knows those commands finds them here too. Every one of them is
// read-only: it is compiled into the binary, so the settings page offers a
// switch but no delete.
func Bundled() []Skill {
	list := LoadFS(bundledFiles, "bundled")
	for i := range list {
		list[i].Scope = ScopeBundled
	}

	return list
}

// ReadBundledFile reads a file relative to a bundled skill's directory.
func ReadBundledFile(skillPath, rel string) ([]byte, error) {
	dir := path.Dir(strings.ReplaceAll(skillPath, "\\", "/"))
	cleanRel := path.Clean(strings.TrimPrefix(strings.ReplaceAll(rel, "\\", "/"), "/"))
	if cleanRel == "." || cleanRel == "" || cleanRel == ".." || strings.HasPrefix(cleanRel, "../") {
		return nil, fs.ErrInvalid
	}
	target := path.Join(dir, cleanRel)
	if !strings.HasPrefix(target, dir+"/") {
		return nil, fs.ErrInvalid
	}
	return fs.ReadFile(bundledFiles, target)
}
