//go:build windows

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func detectHostShells(configured string) []ShellOption {
	options := make([]ShellOption, 0, 10)
	seen := make(map[string]bool, 10)
	seenGitRoots := make(map[string]bool, 4)

	add := func(name, rawPath string, acceptable bool) {
		resolved, ok := shellStatFile(rawPath)
		if !ok {
			return
		}
		key := strings.ToLower(filepath.Clean(resolved))
		if eval, err := filepath.EvalSymlinks(resolved); err == nil {
			key = strings.ToLower(filepath.Clean(eval))
		}
		if seen[key] {
			return
		}
		seen[key] = true
		label := strings.TrimSpace(name)
		if label == "" {
			label = filepath.Base(resolved)
		}
		options = append(options, ShellOption{
			Name:       label,
			Path:       resolved,
			Acceptable: acceptable,
		})
	}

	addGitRoot := func(root string) {
		root = strings.TrimSpace(root)
		if root == "" {
			return
		}
		rootKey := strings.ToLower(filepath.Clean(root))
		if seenGitRoots[rootKey] {
			return
		}
		// Prefer Git\bin\bash.exe (official shim that initializes PATH) over usr\bin\bash.exe.
		if binBash := filepath.Join(root, "bin", "bash.exe"); func() bool { _, ok := shellStatFile(binBash); return ok }() {
			seenGitRoots[rootKey] = true
			add("Git Bash", binBash, true)
			return
		}
		if usrBash := filepath.Join(root, "usr", "bin", "bash.exe"); func() bool { _, ok := shellStatFile(usrBash); return ok }() {
			seenGitRoots[rootKey] = true
			add("Git Bash", usrBash, true)
		}
	}

	// 1. Git Bash: honor PINECODE_GIT_BASH_PATH / OPENCODE_GIT_BASH_PATH first,
	//    then discover from git.exe on PATH, Windows Registry (GitForWindows),
	//    standard install roots, and Scoop.
	for _, env := range []string{"PINECODE_GIT_BASH_PATH", "OPENCODE_GIT_BASH_PATH"} {
		if explicit := strings.TrimSpace(os.Getenv(env)); explicit != "" {
			add("Git Bash", explicit, true)
		}
	}
	if gitPath, err := exec.LookPath("git.exe"); err == nil {
		// git.exe is usually under <GitRoot>\cmd\git.exe or <GitRoot>\bin\git.exe.
		addGitRoot(filepath.Dir(filepath.Dir(gitPath)))
	}
	for _, rootKey := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		for _, subKey := range []string{`SOFTWARE\GitForWindows`, `SOFTWARE\WOW6432Node\GitForWindows`} {
			if k, regErr := registry.OpenKey(rootKey, subKey, registry.QUERY_VALUE); regErr == nil {
				if installPath, _, valErr := k.GetStringValue("InstallPath"); valErr == nil {
					addGitRoot(installPath)
				}
				_ = k.Close()
			}
		}
	}
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
		if root := os.Getenv(env); root != "" {
			addGitRoot(filepath.Join(root, "Git"))
		}
	}
	if localAppData := os.Getenv("LocalAppData"); localAppData != "" {
		addGitRoot(filepath.Join(localAppData, "Programs", "Git"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		addGitRoot(filepath.Join(home, "scoop", "apps", "git", "current"))
	}

	// 2. PowerShell 7 (pwsh.exe).
	if p, err := exec.LookPath("pwsh.exe"); err == nil {
		add("PowerShell 7", p, true)
	}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		add("PowerShell 7", filepath.Join(pf, "PowerShell", "7", "pwsh.exe"), true)
		add("PowerShell 7 Preview", filepath.Join(pf, "PowerShell", "7-preview", "pwsh.exe"), true)
	}
	if localAppData := os.Getenv("LocalAppData"); localAppData != "" {
		add("PowerShell 7", filepath.Join(localAppData, "Microsoft", "WindowsApps", "pwsh.exe"), true)
	}

	// 3. Windows PowerShell 5.1.
	if p, err := exec.LookPath("powershell.exe"); err == nil {
		add("Windows PowerShell", p, true)
	}
	if sysRoot := os.Getenv("SystemRoot"); sysRoot != "" {
		add("Windows PowerShell", filepath.Join(sysRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), true)
	}

	// 4. Command Prompt (cmd.exe).
	if comspec := os.Getenv("COMSPEC"); comspec != "" {
		add("Command Prompt (cmd)", comspec, true)
	}
	if sysRoot := os.Getenv("SystemRoot"); sysRoot != "" {
		add("Command Prompt (cmd)", filepath.Join(sysRoot, "System32", "cmd.exe"), true)
	}
	if p, err := exec.LookPath("cmd.exe"); err == nil {
		add("Command Prompt (cmd)", p, true)
	}

	// 5. Additional Unix-like shells on Windows (MSYS2, Cygwin, WSL bash, PATH bash, Nushell, Fish).
	add("MSYS2 Bash", `C:\msys64\usr\bin\bash.exe`, true)
	add("MSYS2 Zsh", `C:\msys64\usr\bin\zsh.exe`, true)
	add("Cygwin Bash", `C:\cygwin64\bin\bash.exe`, true)
	if p, err := exec.LookPath("bash.exe"); err == nil {
		lower := strings.ToLower(p)
		switch {
		case strings.Contains(lower, `\system32\bash.exe`):
			add("WSL Bash", p, false)
		case strings.Contains(lower, `\git\`):
			// Avoid duplicating Git Bash if already added via bin\bash.exe.
			addGitRoot(filepath.Dir(filepath.Dir(p)))
		default:
			add("Bash", p, true)
		}
	}
	if p, err := exec.LookPath("nu.exe"); err == nil {
		add("Nushell", p, false)
	}
	if p, err := exec.LookPath("fish.exe"); err == nil {
		add("Fish", p, false)
	}

	// 6. Always keep the operator's configured shell if it exists.
	if configured != "" {
		if resolved, err := exec.LookPath(configured); err == nil {
			add("", resolved, false)
		} else {
			add("", configured, false)
		}
	}

	return options
}

func shellStatFile(path string) (string, bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", false
	}
	info, err := os.Stat(path) // #nosec G703 -- host shell discovery from standard paths or operator config
	if err != nil {
		// Microsoft Store apps (such as PowerShell 7 in WindowsApps) install
		// App Execution Aliases (reparse points) that can fail os.Stat with
		// access denied even though they are directly launchable.
		linfo, lerr := os.Lstat(path) // #nosec G703 -- fallback check for Windows App Execution Aliases
		if lerr != nil || linfo.IsDir() {
			return "", false
		}
	} else if info.IsDir() {
		return "", false
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs, true
	}
	return path, true
}
