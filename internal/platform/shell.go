// Package platform provides the small amount of host-platform detection shared
// by configuration, tools, and prompt construction.
package platform

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// ShellKind identifies a supported command interpreter.
type ShellKind string

const (
	ShellPwsh       ShellKind = "pwsh"
	ShellPowerShell ShellKind = "powershell"
	ShellCmd        ShellKind = "cmd"
	ShellBash       ShellKind = "bash"
	ShellBusyBox    ShellKind = "busybox"
	ShellZsh        ShellKind = "zsh"
	ShellSh         ShellKind = "sh"
)

// ShellOption describes one command interpreter selectable in settings.
type ShellOption struct {
	Name       string
	Path       string
	Acceptable bool
	Portable   bool
}

// LookupFunc resolves an executable name to a path.
type LookupFunc func(string) (string, error)

// Shell is a detected command interpreter and its resolved executable path.
type Shell struct {
	Kind ShellKind
	Path string
}

// Command converts a command string into executable and argv values for the shell.
// PowerShell commands are wrapped (see wrapPowerShellCommand) so that output
// encoding and exit codes survive; the command text itself is never rewritten.
func (s Shell) Command(command string) (string, []string) {
	switch s.Kind {
	case ShellPwsh, ShellPowerShell:
		return s.Path, []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", wrapPowerShellCommand(command)}
	case ShellCmd:
		return s.Path, []string{"/c", command}
	case ShellBusyBox:
		return s.Path, []string{"sh", "-c", command}
	case ShellZsh:
		// zsh aborts the whole command on an unmatched glob; pass it through literally like bash.
		return s.Path, []string{"+o", "nomatch", "-c", command}
	default:
		return s.Path, []string{"-c", command}
	}
}

// InteractiveArgs returns the arguments that start the shell as a session
// reading commands from a pipe, rather than running one command and exiting.
//
// PowerShell prints a banner over the first command unless -NoLogo; the profile
// is deliberately left in place, because this shell belongs to a person and its
// prompt, aliases and functions are what they expect. cmd.exe echoes every line
// it reads from a pipe, which would print each command twice next to the echo
// the caller writes itself: /q turns that off and takes the prompt with it.
func (s Shell) InteractiveArgs() []string {
	switch s.Kind {
	case ShellPwsh, ShellPowerShell:
		return []string{"-NoLogo"}
	case ShellCmd:
		return []string{"/q"}
	case ShellBusyBox:
		return []string{"sh"}
	default:
		return nil
	}
}

// PromptLabel returns a concise human/model-readable shell name for prompts.
func (s Shell) PromptLabel() string {
	if s.Kind == ShellBusyBox {
		return "busybox sh (POSIX)"
	}
	return string(s.Kind)
}

// EchoesInput reports whether the shell prints a prompt and the command it
// read back into its own output.
//
// PowerShell does, even reading a pipe, so a caller that writes an echo of its
// own would show every command twice. cmd.exe does too, which is what /q turns
// off; bash and sh reading a pipe print nothing of the kind.
func (s Shell) EchoesInput() bool {
	switch s.Kind {
	case ShellPwsh, ShellPowerShell:
		return true
	default:
		return false
	}
}

// SessionPrologue returns what is written into a freshly started interactive
// shell before the first command of a person, or an empty string when the shell
// needs nothing.
//
// On Windows it settles the encoding, the way wrapPowerShellCommand does for a
// one-shot command: without it a console program writes in the console output
// code page (866 on a Russian install) and its text reaches the browser as
// mojibake. Bash is asked for its history, which it keeps off for input that is
// not a terminal, so the `history` builtin lists what was typed here.
func (s Shell) SessionPrologue() string {
	switch s.Kind {
	case ShellPwsh, ShellPowerShell:
		return powerShellPrologue
	case ShellCmd:
		return "chcp 65001 >nul 2>&1\r\n"
	case ShellBash:
		return "set -o history\n"
	default:
		return ""
	}
}

// DetectShell selects the first available shell for goos.
func DetectShell(goos string, lookup LookupFunc) Shell {
	if lookup == nil {
		lookup = exec.LookPath
	}
	if goos == "windows" {
		for _, candidate := range []struct {
			name string
			kind ShellKind
		}{
			{name: "pwsh", kind: ShellPwsh},
			{name: "powershell", kind: ShellPowerShell},
			{name: "cmd", kind: ShellCmd},
		} {
			if path, err := lookup(candidate.name); err == nil {
				return Shell{Kind: candidate.kind, Path: path}
			}
		}
		return Shell{Kind: ShellCmd, Path: "cmd.exe"}
	}

	for _, candidate := range []struct {
		name string
		kind ShellKind
	}{
		{name: "bash", kind: ShellBash},
		{name: "sh", kind: ShellSh},
	} {
		if path, err := lookup(candidate.name); err == nil {
			return Shell{Kind: candidate.kind, Path: path}
		}
	}
	return Shell{Kind: ShellSh, Path: "sh"}
}

// CurrentShell detects the default shell for the running process. If the
// operator dropped an acceptable portable shell into data/shell/, it takes
// precedence; otherwise host shell detection runs as usual.
func CurrentShell() Shell {
	for _, opt := range PortableShells() {
		if opt.Acceptable {
			return shellFromPath(opt.Path)
		}
	}
	return DetectShell(runtime.GOOS, exec.LookPath)
}

// ResolveShell returns a Shell for an explicit configured path, executable name,
// or friendly option name (such as "Git Bash" or "PowerShell 7" saved by the
// settings UI). Falls back to CurrentShell when configured is empty.
func ResolveShell(configured string) Shell {
	trimmed := strings.TrimSpace(configured)
	if trimmed == "" {
		return CurrentShell()
	}
	return resolveShellWithOptions(trimmed, AvailableShells(""), runtime.GOOS)
}

func resolveShellWithOptions(trimmed string, options []ShellOption, goos string) Shell {
	// 1. Exact match against detected shell options by friendly Name or Path.
	//    The UI stores shell.name when unambiguous (e.g. "Git Bash", "PowerShell 7",
	//    "zsh") and shell.path when ambiguous.
	for _, opt := range options {
		if strings.EqualFold(opt.Path, trimmed) || strings.EqualFold(opt.Name, trimmed) {
			return shellFromPath(opt.Path)
		}
	}

	// 2. On Windows, a POSIX-style bash path (e.g. SHELL=/usr/bin/bash inherited
	//    from a Git Bash / MSYS2 terminal) cannot be launched directly by Win32;
	//    map it to the detected Git Bash executable when available.
	if goos == "windows" && strings.HasPrefix(trimmed, "/") && shellBaseName(trimmed) == "bash" {
		for _, opt := range options {
			if opt.Acceptable && shellBaseName(opt.Path) == "bash" {
				return shellFromPath(opt.Path)
			}
		}
	}

	// 3. If configured is a bare name without path separators (e.g. "bash", "pwsh"),
	//    match against detected basenames first (preferring acceptable/primary shells
	//    like Git Bash over WSL bash.exe on Windows) before falling back to PATH.
	if !strings.ContainsAny(trimmed, `/\`) {
		wantBase := strings.ToLower(strings.TrimSuffix(trimmed, ".exe"))
		for _, opt := range options {
			if !opt.Acceptable {
				continue
			}
			if shellBaseName(opt.Path) == wantBase {
				return shellFromPath(opt.Path)
			}
		}
		if found, err := exec.LookPath(trimmed); err == nil {
			return shellFromPath(found)
		}
	}

	return shellFromPath(trimmed)
}

func shellBaseName(p string) string {
	base := p
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	return strings.ToLower(strings.TrimSuffix(base, ".exe"))
}

func shellFromPath(path string) Shell {
	base := shellBaseName(path)
	switch {
	case base == "pwsh":
		return Shell{Kind: ShellPwsh, Path: path}
	case base == "powershell":
		return Shell{Kind: ShellPowerShell, Path: path}
	case base == "cmd":
		return Shell{Kind: ShellCmd, Path: path}
	case base == "bash":
		return Shell{Kind: ShellBash, Path: path}
	case base == "busybox" || strings.HasPrefix(base, "busybox"):
		return Shell{Kind: ShellBusyBox, Path: path}
	case base == "zsh":
		return Shell{Kind: ShellZsh, Path: path}
	case base == "sh":
		return Shell{Kind: ShellSh, Path: path}
	default:
		return Shell{Kind: ShellKind(base), Path: path}
	}
}

// AvailableShells discovers portable shells under data/shell/ followed by
// shells installed on the host, always preserving a valid configured shell path
// even if it lives outside standard locations.
func AvailableShells(configured string) []ShellOption {
	trimmed := strings.TrimSpace(configured)
	portable := PortableShells()

	hostConfigured := trimmed
	if hostConfigured != "" {
		for _, opt := range portable {
			if strings.EqualFold(opt.Path, hostConfigured) || strings.EqualFold(opt.Name, hostConfigured) {
				hostConfigured = ""
				break
			}
		}
	}

	host := detectHostShells(hostConfigured)
	if len(portable) == 0 {
		return host
	}

	merged := make([]ShellOption, 0, len(portable)+len(host))
	seen := make(map[string]bool, len(portable)+len(host))
	for _, list := range [][]ShellOption{portable, host} {
		for _, opt := range list {
			key := canonicalShellKey(opt.Path, runtime.GOOS)
			if key != "" && seen[key] {
				continue
			}
			if key != "" {
				seen[key] = true
			}
			merged = append(merged, opt)
		}
	}
	return merged
}

// Environment describes the host facts exposed to the model.
type Environment struct {
	OS    string
	Arch  string
	Shell Shell
}

// CurrentEnvironment detects the current host environment.
func CurrentEnvironment() Environment {
	return Environment{OS: runtime.GOOS, Arch: runtime.GOARCH, Shell: CurrentShell()}
}

// PromptContext renders the host facts appended to the system prompt.
func (e Environment) PromptContext() string {
	return fmt.Sprintf("<environment_context>\n<os>%s</os>\n<arch>%s</arch>\n<shell>%s</shell>\n</environment_context>", e.OS, e.Arch, e.Shell.Kind)
}
