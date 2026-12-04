// Package ui serves the built-in pages that ship inside the binary.
//
// The Go side only ships the legacy authentication pages (login, sign-up,
// password reset, consent). The application frontend lives in ui/packages and
// is built separately; it is mounted from disk, not embedded.
package ui

import (
	"embed"
	"io/fs"

	"auth/ui/reference"
)

// Static is the embedded bundle of the legacy pages.
var Static embed.FS = reference.Static

// Root is Static with the reference/ prefix stripped, so index.html and assets/
// resolve from the site root where the static handler expects them.
var Root = mustSub(reference.Static, "reference")

func mustSub(fsys embed.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic("ui: embedded directory " + dir + ": " + err.Error())
	}
	return sub
}
