package skills

import (
	"embed"

	extskills "github.com/PaienNate/pineagent/skills"
)

//go:embed all:bundled
var bundledFiles embed.FS

// Bundled returns the built-in skills compiled into the PineCode server binary.
func Bundled() []extskills.Skill {
	list := extskills.LoadFS(bundledFiles, "bundled")
	for i := range list {
		list[i].Scope = extskills.ScopeBundled
	}

	return list
}

// ReadBundledFile safely reads a companion file relative to a bundled skill's directory.
func ReadBundledFile(skillPath, rel string) ([]byte, error) {
	return extskills.ReadFSFile(bundledFiles, skillPath, rel)
}
