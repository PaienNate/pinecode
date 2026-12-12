package shellpolicy

import (
	"path/filepath"
	"strings"
)

func baseCmdName(arg string) string {
	cleaned := strings.TrimSpace(arg)
	cleaned = strings.ReplaceAll(cleaned, "\\", "/")
	base := filepath.Base(cleaned)
	return strings.ToLower(strings.TrimSuffix(base, ".exe"))
}

// unwrapCommandPrefix strips transparent wrapper binaries such as sudo, doas,
// env, command, nohup, and timeout so the inner command is inspected too.
func unwrapCommandPrefix(args []string) []string {
	if len(args) < 2 {
		return nil
	}
	cur := args
	for len(cur) >= 2 {
		name := baseCmdName(cur[0])
		switch name {
		case "sudo", "doas":
			i := 1
			for i < len(cur) && strings.HasPrefix(cur[i], "-") {
				// Skip option values for common flags like -u user, -g group.
				if (cur[i] == "-u" || cur[i] == "-g" || cur[i] == "-C" || cur[i] == "-h") && i+1 < len(cur) {
					i += 2
					continue
				}
				i++
			}
			if i >= len(cur) {
				return nil
			}
			cur = cur[i:]
		case "env":
			i := 1
			for i < len(cur) && (strings.HasPrefix(cur[i], "-") || strings.Contains(cur[i], "=")) {
				i++
			}
			if i >= len(cur) {
				return nil
			}
			cur = cur[i:]
		case "command", "nohup", "time", "exec":
			i := 1
			for i < len(cur) && strings.HasPrefix(cur[i], "-") {
				i++
			}
			if i >= len(cur) {
				return nil
			}
			cur = cur[i:]
		case "timeout":
			i := 1
			for i < len(cur) && strings.HasPrefix(cur[i], "-") {
				if (cur[i] == "-s" || cur[i] == "-k") && i+1 < len(cur) {
					i += 2
					continue
				}
				i++
			}
			// Skip duration argument.
			if i+1 >= len(cur) {
				return nil
			}
			cur = cur[i+1:]
		default:
			if len(cur) == len(args) {
				return nil
			}
			return cur
		}
	}
	if len(cur) == len(args) {
		return nil
	}
	return cur
}

// unwrapNestedShellCommand extracts the script argument passed to nested shells
// such as `bash -lc "..."`, `sh -c '...'`, `busybox sh -c "..."`, or `cmd /c ...`.
func unwrapNestedShellCommand(args []string) (string, bool) {
	if len(args) < 3 {
		return "", false
	}
	name := baseCmdName(args[0])
	switch name {
	case "bash", "sh", "zsh", "dash", "ash", "ksh", "fish":
		for i := 1; i < len(args)-1; i++ {
			flag := args[i]
			if flag == "-c" || flag == "-lc" || flag == "-ic" || flag == "-ec" || flag == "-xc" ||
				(strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "--") && strings.Contains(flag, "c")) {
				return args[i+1], true
			}
		}
	case "busybox":
		if len(args) >= 4 && (args[1] == "sh" || args[1] == "ash") {
			return unwrapNestedShellCommand(args[1:])
		}
	case "cmd":
		for i := 1; i < len(args)-1; i++ {
			if strings.EqualFold(args[i], "/c") || strings.EqualFold(args[i], "/k") {
				return strings.Join(args[i+1:], " "), true
			}
		}
	case "pwsh", "powershell":
		for i := 1; i < len(args)-1; i++ {
			lower := strings.ToLower(args[i])
			if lower == "-c" || lower == "-command" {
				return strings.Join(args[i+1:], " "), true
			}
		}
	}
	return "", false
}

func classifyDanger(raw string, commands []Command) (bool, string) {
	if ok, reason := detectPipeToShell(raw); ok {
		return true, reason
	}
	if ok, reason := detectWindowsTextHazard(raw); ok {
		return true, reason
	}
	for _, cmd := range commands {
		if ok, reason := isDangerousCommand(cmd.Args); ok {
			return true, reason
		}
	}
	return false, ""
}

func detectPipeToShell(raw string) (bool, string) {
	lower := strings.ToLower(raw)
	if !strings.Contains(lower, "|") {
		return false, ""
	}
	segments := strings.Split(lower, "|")
	for i := range len(segments) - 1 {
		left := strings.TrimSpace(segments[i])
		right := strings.TrimSpace(segments[i+1])
		if (strings.HasPrefix(left, "curl ") || strings.HasPrefix(left, "wget ")) &&
			(right == "sh" || right == "bash" || right == "zsh" ||
				strings.HasPrefix(right, "sh ") || strings.HasPrefix(right, "bash ") ||
				strings.HasPrefix(right, "zsh ") || strings.HasPrefix(right, "sudo sh") ||
				strings.HasPrefix(right, "sudo bash")) {
			return true, "piping remote download directly into a shell"
		}
	}
	return false, ""
}

func isDangerousCommand(args []string) (bool, string) {
	if len(args) == 0 {
		return false, ""
	}
	name := baseCmdName(args[0])

	if name == "busybox" && len(args) > 1 {
		return isDangerousCommand(args[1:])
	}

	switch name {
	case "rm":
		return isDangerousRM(args[1:])
	case "git":
		return isDangerousGit(args[1:])
	case "mkfs", "mkfs.ext4", "mkfs.ext3", "mkfs.xfs", "mkfs.btrfs", "mkfs.vfat", "mkfs.ntfs", "fdisk", "parted", "wipefs":
		return true, "disk partitioning or filesystem formatting command"
	case "dd":
		for _, a := range args[1:] {
			if strings.HasPrefix(strings.ToLower(a), "of=/dev/") {
				return true, "raw block device write with dd"
			}
		}
	case "chmod":
		hasRecursive := false
		for _, a := range args[1:] {
			if a == "-R" || a == "--recursive" {
				hasRecursive = true
			}
			if hasRecursive && (a == "/" || a == "/*" || a == "~") {
				return true, "recursive chmod on root or home directory"
			}
		}
	case "chown":
		hasRecursive := false
		for _, a := range args[1:] {
			if a == "-R" || a == "--recursive" {
				hasRecursive = true
			}
			if hasRecursive && (a == "/" || a == "/*") {
				return true, "recursive chown on root directory"
			}
		}
	case "shutdown", "reboot", "halt", "poweroff", "init":
		return true, "system power or runlevel state command"
	case "rd", "rmdir":
		return isDangerousWindowsDelete(name, args[1:])
	case "del", "erase":
		return isDangerousWindowsDelete(name, args[1:])
	case "reg":
		if len(args) >= 2 && strings.EqualFold(args[1], "delete") {
			return true, "Windows registry deletion"
		}
	case "diskpart", "bcdedit", "format":
		return true, "Windows disk or boot configuration command"
	case "remove-item", "ri", "format-volume", "clear-disk", "stop-computer", "restart-computer":
		return isDangerousPowerShellCmd(name, args[1:])
	}
	return false, ""
}

func isDangerousRM(args []string) (bool, string) {
	recursive := false
	force := false
	var targets []string
	for _, a := range args {
		if a == "--" {
			continue
		}
		if strings.HasPrefix(a, "-") {
			if a == "--recursive" {
				recursive = true
			} else if a == "--force" {
				force = true
			} else if !strings.HasPrefix(a, "--") {
				if strings.ContainsAny(a[1:], "rR") {
					recursive = true
				}
				if strings.Contains(a[1:], "f") {
					force = true
				}
			}
			continue
		}
		targets = append(targets, a)
	}
	for _, t := range targets {
		cleaned := strings.TrimSpace(t)
		if cleaned == "/" || cleaned == "/*" || cleaned == "~" || cleaned == "~/*" || cleaned == ".." || cleaned == "../" {
			return true, "destructive rm targeting root, home, or parent directory"
		}
	}
	if recursive && force && len(targets) > 0 {
		// Allow harmless build-dir / temp cleanup only when explicitly under /tmp.
		allTmp := true
		for _, t := range targets {
			if !strings.HasPrefix(t, "/tmp/") && !strings.HasPrefix(t, "/var/tmp/") {
				allTmp = false
				break
			}
		}
		if !allTmp {
			return true, "recursive forced removal (rm -rf)"
		}
	}
	return false, ""
}

func isDangerousGit(args []string) (bool, string) {
	// Skip leading global git flags like -C <dir>, -c k=v.
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		if (args[i] == "-C" || args[i] == "-c" || args[i] == "--git-dir" || args[i] == "--work-tree") && i+1 < len(args) {
			i += 2
			continue
		}
		i++
	}
	if i >= len(args) {
		return false, ""
	}
	sub := strings.ToLower(args[i])
	rest := args[i+1:]

	switch sub {
	case "reset":
		for _, a := range rest {
			if a == "--hard" || a == "--merge" {
				return true, "destructive git reset " + a
			}
		}
	case "clean":
		for _, a := range rest {
			if a == "--force" || (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a[1:], "f")) {
				return true, "destructive git clean -f"
			}
		}
	case "push":
		for _, a := range rest {
			if a == "-f" || a == "--force" || a == "--force-with-lease" || a == "--mirror" || a == "--delete" {
				return true, "destructive git push " + a
			}
		}
	case "branch":
		for _, a := range rest {
			if a == "-D" {
				return true, "forced git branch deletion (-D)"
			}
		}
	case "checkout":
		for _, a := range rest {
			if a == "--" || a == "." || a == "--force" || a == "-f" {
				return true, "destructive git checkout discarding working tree changes"
			}
		}
	case "restore":
		for _, a := range rest {
			if a == "." || a == "--worktree" || a == "-W" {
				return true, "destructive git restore discarding working tree changes"
			}
		}
	}
	return false, ""
}

func isDangerousWindowsDelete(name string, args []string) (bool, string) {
	for _, a := range args {
		lower := strings.ToLower(a)
		if lower == "/s" || lower == "/f" {
			return true, "recursive or forced Windows " + name
		}
	}
	return false, ""
}

func isDangerousPowerShellCmd(name string, args []string) (bool, string) {
	switch name {
	case "format-volume", "clear-disk", "stop-computer", "restart-computer":
		return true, "destructive PowerShell system command (" + name + ")"
	case "remove-item", "ri":
		hasRecurse := false
		hasForce := false
		for _, a := range args {
			lower := strings.ToLower(a)
			if lower == "-recurse" || lower == "-r" {
				hasRecurse = true
			}
			if lower == "-force" || lower == "-fo" {
				hasForce = true
			}
		}
		if hasRecurse && hasForce {
			return true, "destructive PowerShell Remove-Item -Recurse -Force"
		}
	}
	return false, ""
}

func detectWindowsTextHazard(raw string) (bool, string) {
	lower := strings.ToLower(raw)
	for _, pattern := range []struct {
		needle string
		reason string
	}{
		{"format-volume", "destructive PowerShell Format-Volume"},
		{"clear-disk", "destructive PowerShell Clear-Disk"},
		{"stop-computer", "PowerShell Stop-Computer"},
		{"restart-computer", "PowerShell Restart-Computer"},
	} {
		if strings.Contains(lower, pattern.needle) {
			return true, pattern.reason
		}
	}
	if strings.Contains(lower, "remove-item") && strings.Contains(lower, "-recurse") && strings.Contains(lower, "-force") {
		return true, "destructive PowerShell Remove-Item -Recurse -Force"
	}
	return false, ""
}
