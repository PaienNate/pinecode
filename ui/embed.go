// Package ui serves the web application bundled inside the binary.
//
// The frontend is built by `make ui` and staged into dist/ by `make embed`, so
// a binary always carries the UI it serves.
package ui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var content embed.FS

// Root serves the embedded frontend files from dist/.
var Root fs.FS = mustSub(content, "dist")

func mustSub(fsys embed.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic("ui: embedded directory " + dir + ": " + err.Error())
	}
	return sub
}
