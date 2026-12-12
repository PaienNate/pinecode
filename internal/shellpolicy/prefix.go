package shellpolicy

import "strings"

// bannedSingleCommands lists overly broad single-command binaries that must
// never be persisted as blanket `cmd *` allow rules (modeled after Codex's
// BANNED_PREFIX_SUGGESTIONS).
var bannedSingleCommands = map[string]bool{
	"sh":         true,
	"bash":       true,
	"zsh":        true,
	"dash":       true,
	"ash":        true,
	"fish":       true,
	"busybox":    true,
	"pwsh":       true,
	"powershell": true,
	"cmd":        true,
	"python":     true,
	"python3":    true,
	"node":       true,
	"deno":       true,
	"bun":        true,
	"perl":       true,
	"ruby":       true,
	"php":        true,
	"awk":        true,
	"sed":        true,
	"sudo":       true,
	"doas":       true,
	"su":         true,
	"env":        true,
	"xargs":      true,
	"exec":       true,
	"eval":       true,
	"rm":         true,
	"rmdir":      true,
	"dd":         true,
	"chmod":      true,
	"chown":      true,
	"kill":       true,
	"pkill":      true,
	"killall":    true,
	"curl":       true,
	"wget":       true,
	"ssh":        true,
	"scp":        true,
	"rsync":      true,
	"git":        true,
	"docker":     true,
	"kubectl":    true,
	"npm":        true,
	"pnpm":       true,
	"yarn":       true,
	"npx":        true,
	"pnpx":       true,
}

// bannedTwoTokenPrefixes lists two-token prefixes that remain too broad to
// safely auto-approve (for example `bash -lc`, `python3 -c`, `npm run`).
var bannedTwoTokenPrefixes = map[string]bool{
	"bash -c":             true,
	"bash -lc":            true,
	"sh -c":               true,
	"sh -lc":              true,
	"zsh -c":              true,
	"zsh -lc":             true,
	"busybox sh":          true,
	"cmd /c":              true,
	"cmd /k":              true,
	"pwsh -c":             true,
	"pwsh -command":       true,
	"powershell -c":       true,
	"powershell -command": true,
	"python -c":           true,
	"python3 -c":          true,
	"node -e":             true,
	"node --eval":         true,
	"npm run":             true,
	"npm exec":            true,
	"pnpm run":            true,
	"pnpm exec":           true,
	"yarn run":            true,
	"git push":            true,
	"git reset":           true,
	"git clean":           true,
	"git rebase":          true,
	"git checkout":        true,
	"git restore":         true,
	"docker run":          true,
	"docker exec":         true,
	"kubectl apply":       true,
	"kubectl delete":      true,
	"kubectl exec":        true,
}

// subcommandCLIs lists tools whose first positional argument is a meaningful
// subcommand (e.g. `go test`, `git status`, `cargo check`) so we scope saved
// allow prefixes to `tool subcmd *` instead of the whole binary.
var subcommandCLIs = map[string]bool{
	"go":        true,
	"git":       true,
	"cargo":     true,
	"rustup":    true,
	"docker":    true,
	"podman":    true,
	"kubectl":   true,
	"helm":      true,
	"terraform": true,
	"npm":       true,
	"pnpm":      true,
	"yarn":      true,
	"bun":       true,
	"deno":      true,
	"gh":        true,
	"glab":      true,
	"brew":      true,
	"apt":       true,
	"apt-get":   true,
	"systemctl": true,
	"uv":        true,
	"pip":       true,
	"pip3":      true,
	"poetry":    true,
	"dotnet":    true,
	"aws":       true,
	"gcloud":    true,
	"az":        true,
}

// SuggestSavePrefix computes a safe wildcard prefix for "Always allow" rules
// from parsed argv tokens. It returns ("", false) whenever the command would
// only yield an overly broad or banned prefix.
func SuggestSavePrefix(args []string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	cmd := baseCmdName(args[0])
	if cmd == "" {
		return "", false
	}

	if len(args) >= 2 {
		sub := strings.TrimSpace(args[1])
		twoKey := cmd + " " + strings.ToLower(sub)
		if bannedTwoTokenPrefixes[twoKey] {
			return "", false
		}
		if subcommandCLIs[cmd] && sub != "" && !strings.HasPrefix(sub, "-") && !strings.ContainsAny(sub, "/\\*?") {
			return args[0] + " " + sub + " *", true
		}
	}

	if bannedSingleCommands[cmd] {
		return "", false
	}
	return args[0] + " *", true
}
