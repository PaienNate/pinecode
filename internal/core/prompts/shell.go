package prompts

import (
	"fmt"
	"strings"

	"auth/internal/host/platform"
)

// ShellGuidance returns the syntax and path rules for the shell a command
// runs in. The copy is keyed by the shell's dialect, not just its display
// name, so a model writing a command on Windows is told which syntax the
// configured interpreter actually accepts.
func ShellGuidance(shell platform.Shell, goos string) string {
	switch shell.Kind {
	case platform.ShellPwsh:
		return strings.Join([]string{
			"Active shell syntax: PowerShell 7+ (pwsh). Use PowerShell syntax, not bash/POSIX:",
			`- Environment: $env:NAME = "value".`,
			"- Filesystem: `Get-ChildItem`, `Get-Content`, `Set-Content`, `Copy-Item`, `Move-Item`, `Remove-Item`, `Select-String`.",
			"- `&&` and `||` work in PowerShell 7+; use `nul`, not `/dev/null`; check `$LASTEXITCODE` for native command exit codes.",
		}, "\n")
	case platform.ShellPowerShell:
		return strings.Join([]string{
			"Active shell syntax: Windows PowerShell 5.1. Use PowerShell syntax, not bash/POSIX:",
			`- Environment: $env:NAME = "value".`,
			"- Filesystem: `Get-ChildItem`, `Get-Content`, `Set-Content`, `Copy-Item`, `Move-Item`, `Remove-Item`, `Select-String`.",
			"- `&&` and `||` are NOT supported; chain with `;` or `if ($?) { ... }`. Avoid PowerShell 7-only syntax.",
			"- Use `nul`, not `/dev/null`; check `$LASTEXITCODE` for native command exit codes.",
		}, "\n")
	case platform.ShellCmd:
		return strings.Join([]string{
			"Active shell syntax: cmd.exe. Use cmd syntax, not PowerShell or bash:",
			"- Environment: `set NAME=value`; read with `%NAME%`.",
			"- Filesystem: `dir`, `type`, `copy`, `move`, `del`, `rmdir`, `mkdir`.",
			"- Chain with `&&` or `&`; use `nul`, not `/dev/null`; quote paths containing spaces.",
		}, "\n")
	case platform.ShellBash:
		if goos == "windows" {
			return windowsBashGuidance(shell.Path)
		}
		return strings.Join([]string{
			"Active shell syntax: bash. Use bash/POSIX syntax, not PowerShell or cmd:",
			"- Environment: `export NAME=value` and `$NAME`; use `/dev/null` and forward-slash paths.",
			"- Standard commands: `ls`, `cp`, `mv`, `rm`, `grep`, `sed`, `find`, `cat`.",
		}, "\n")
	case platform.ShellZsh:
		return strings.Join([]string{
			"Active shell syntax: zsh. Use zsh/POSIX syntax, not PowerShell or cmd:",
			"- Environment: `export NAME=value` and `$NAME`; use `/dev/null` and forward-slash paths.",
			"- Unmatched globs are passed literally (the wrapper runs zsh with `no_nomatch`); quote paths containing spaces.",
		}, "\n")
	case platform.ShellSh, platform.ShellKind("dash"), platform.ShellKind("ksh"):
		return strings.Join([]string{
			"Active shell syntax: POSIX sh. Use POSIX shell syntax only:",
			"- Avoid bashisms: no arrays, `[[ ... ]]`, `function`, `source`, or process substitution.",
			"- Environment: `export NAME=value` and `$NAME`; use `$(...)`, `command -v`, `/dev/null`, and forward-slash paths.",
		}, "\n")
	case platform.ShellBusyBox:
		return strings.Join([]string{
			"Active shell syntax: BusyBox sh (POSIX/ash). Use POSIX shell syntax only:",
			"- Avoid bashisms (arrays, `[[ ... ]]`, `function`, `source`); prefer basic BusyBox applets such as `ls`, `cp`, `mv`, `rm`, `grep`, `sed`, `find`, `cat`.",
			"- Environment: `export NAME=value` and `$NAME`; use `/dev/null` and forward-slash paths.",
		}, "\n")
	case platform.ShellKind("fish"):
		return strings.Join([]string{
			"Active shell syntax: fish. Use fish syntax, not bash/PowerShell:",
			"- Environment: `set -x NAME value`; reference variables as `$NAME`.",
			"- Use `;`, `and`, and `or` for command flow; avoid bash/POSIX constructs and use fish builtins (`string`, `string collect`).",
		}, "\n")
	case platform.ShellKind("nu"):
		return strings.Join([]string{
			"Active shell syntax: Nushell. Use Nushell syntax, not bash/PowerShell:",
			`- Environment: $env.NAME = "value"; reference variables as $env.NAME.`,
			"- Use Nushell pipeline commands (`ls`, `open`, `get`, `where`, `each`, `save`) rather than POSIX or PowerShell syntax.",
		}, "\n")
	default:
		label := strings.TrimSpace(shell.PromptLabel())
		if label == "" {
			label = string(shell.Kind)
		}
		return fmt.Sprintf("Active shell syntax: %s. Use this shell's native syntax; do not assume bash, PowerShell, or cmd.", label)
	}
}

func windowsBashGuidance(path string) string {
	normalized := strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	switch {
	case strings.Contains(normalized, "/system32/bash") || strings.Contains(normalized, "wsl"):
		return strings.Join([]string{
			"Active shell syntax: WSL Bash (POSIX bash inside WSL). Use bash/POSIX syntax, not PowerShell:",
			"- Commands run inside the Linux environment; use `export NAME=value`, `$NAME`, `/dev/null`, and POSIX/GNU tools.",
			"- Windows drives use `/mnt/c/...`; do not pass `C:\\...` paths directly.",
			"- Do not choose PowerShell syntax merely because the OS is Windows.",
		}, "\n")
	case strings.Contains(normalized, "cygwin"):
		return strings.Join([]string{
			"Active shell syntax: Cygwin Bash (POSIX bash on Windows). Use bash/POSIX syntax, not PowerShell:",
			"- Environment: `export NAME=value` and `$NAME`; use `/dev/null` and POSIX/GNU tools.",
			"- Use forward slashes; convert `C:\\...` paths to `/cygdrive/c/...` before passing them to bash.",
			"- Do not choose PowerShell syntax merely because the OS is Windows.",
		}, "\n")
	case strings.Contains(normalized, "msys"):
		return strings.Join([]string{
			"Active shell syntax: MSYS2 Bash (POSIX bash on Windows). Use bash/POSIX syntax, not PowerShell:",
			"- Environment: `export NAME=value` and `$NAME`; use `/dev/null` and POSIX/GNU tools.",
			"- Use forward slashes; convert `C:\\...` paths to `/c/...` before passing them to bash.",
			"- Do not choose PowerShell syntax merely because the OS is Windows.",
		}, "\n")
	default:
		return strings.Join([]string{
			"Active shell syntax: Git Bash (POSIX bash on Windows, executed via `bash -c`). Use bash/POSIX syntax, not PowerShell:",
			"- Environment: `export NAME=value` and `$NAME`; use `/dev/null`.",
			"- Commands: `ls`, `cp`, `mv`, `rm`, `grep`, `sed`, `find`, `cat`.",
			"- Use forward slashes; convert `C:\\...` paths to `/c/...` before passing them to bash.",
			"- Do not choose PowerShell syntax merely because the OS is Windows.",
		}, "\n")
	}
}
