package skills

import "embed"

//go:embed bundled/*/SKILL.md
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
