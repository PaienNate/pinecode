package skills

import "embed"

//go:embed all:bundled
var bundledFiles embed.FS

// Bundled returns the skills that ship with this server.
//
// They are the same instruction files the reference implementation ships, so a
// reader who knows those commands finds them here too.
func Bundled() []Skill {
	return LoadFS(bundledFiles, "bundled")
}
