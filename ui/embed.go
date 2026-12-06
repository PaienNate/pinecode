// Package ui serves the pages that ship inside the binary.
//
// The application frontend is built by `make ui` and staged into dist/ by
// `make embed`, so a binary always carries the UI it serves. The OAuth, password
// reset and admin pages live in pages/ and are served beside it; dist wins when
// both hold the same name.
package ui

import (
	"embed"
	"errors"
	"io/fs"
)

//go:embed all:dist all:pages
var content embed.FS

// Root serves the frontend at the site root: files from dist/ first, then the
// standalone pages from pages/.
var Root fs.FS = overlay{primary: mustSub(content, "dist"), fallback: mustSub(content, "pages")}

// overlay opens a name in the primary filesystem and falls back to the second
// one when the primary has no such path.
type overlay struct {
	primary  fs.FS
	fallback fs.FS
}

func (o overlay) Open(name string) (fs.File, error) {
	file, err := o.primary.Open(name)
	if err == nil {
		return file, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return o.fallback.Open(name)
}

func mustSub(fsys embed.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic("ui: embedded directory " + dir + ": " + err.Error())
	}
	return sub
}
