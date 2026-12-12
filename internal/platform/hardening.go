package platform

import "strings"

var dangerousLoaderEnvKeys = []string{
	"LD_PRELOAD",
	"LD_AUDIT",
	"LD_DEBUG",
	"DYLD_INSERT_LIBRARIES",
	"DYLD_FORCE_FLAT_NAMESPACE",
	"DYLD_LIBRARY_PATH",
}

// ScrubDangerousLoaderEnv removes dynamic-linker injection variables from env.
func ScrubDangerousLoaderEnv(env []string) []string {
	if len(env) == 0 {
		return env
	}
	out := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if isDangerousLoaderEnv(name) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func isDangerousLoaderEnv(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	for _, k := range dangerousLoaderEnvKeys {
		if upper == k {
			return true
		}
	}
	return false
}
