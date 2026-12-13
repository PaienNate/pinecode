// Package sshtool exposes PineCode's managed SSH hosts as passwordless AI tools
// (`ssh_list_hosts`, `ssh_exec`, `ssh_sftp_list`, `ssh_sftp_read`,
// `ssh_sftp_write`) and a loopback Streamable HTTP MCP server for ACP agents.
// Credentials remain strictly server-side inside sshbox and are never exposed
// to models.
package sshtool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"

	"auth/internal/security/shellpolicy"
	"auth/internal/workspace/sshbox"
	"auth/internal/workspace/tooling"
)

const (
	defaultAIReadMaxBytes = 256 * 1024
	maxAIExecTimeoutSec   = 300
	defaultAIExecTimeout  = 45
)

// AllTools returns the built-in SSH tool set.
func AllTools() []*tooling.Tool {
	return []*tooling.Tool{
		ListHostsTool(),
		ExecTool(),
		SFTPListTool(),
		SFTPReadTool(),
		SFTPWriteTool(),
	}
}

// ToolNames lists every SSH tool name exposed by this package.
func ToolNames() []string {
	return []string{
		"ssh_list_hosts",
		"ssh_exec",
		"ssh_sftp_list",
		"ssh_sftp_read",
		"ssh_sftp_write",
	}
}

// RenderHostDirectory produces a compact, credential-free summary of SSH hosts
// accessible to AI for system-prompt awareness. Returns empty string when no
// usable hosts are configured.
func RenderHostDirectory(ctx context.Context, mgr *sshbox.Manager) string {
	if mgr == nil {
		return ""
	}
	hosts, err := mgr.ListHosts(ctx)
	if err != nil || len(hosts) == 0 {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, h := range hosts {
		if h.AIPolicy == sshbox.AIPolicyDeny {
			continue
		}
		if count == 0 {
			b.WriteString("<ssh_hosts>\n")
			b.WriteString("Configured SSH hosts (managed server-side; NEVER ask the user for SSH passwords or private keys—call ssh_exec / ssh_sftp_* directly by host name or id):\n")
		}
		count++
		if count > 40 {
			fmt.Fprintf(&b, "- ... (%d more hosts; call ssh_list_hosts to inspect all)\n", len(hosts)-40)
			break
		}
		fmt.Fprintf(&b, "- %s (id=%s, %s@%s:%d, aiPolicy=%s", h.Name, h.ID, h.Username, h.Host, h.Port, h.AIPolicy)
		if h.Note != "" {
			note := strings.Join(strings.Fields(h.Note), " ")
			if len([]rune(note)) > 80 {
				note = string([]rune(note)[:80]) + "..."
			}
			fmt.Fprintf(&b, ", note=%q", note)
		}
		b.WriteString(")\n")
	}
	if count == 0 {
		return ""
	}
	b.WriteString("</ssh_hosts>")
	return b.String()
}

// ListHostsTool builds `ssh_list_hosts`.
func ListHostsTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "ssh_list_hosts",
			Description: "List all configured SSH hosts managed by PineCode (names, addresses, notes, AI policies). Credentials are stored server-side and never returned; use the host name or ID with ssh_exec or ssh_sftp_* tools without asking the user for passwords.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		Execute: func(ctx context.Context, _ string, env *tooling.Env) (string, error) {
			if env == nil || env.SSH == nil {
				return "", errors.New("ssh workspace is not enabled")
			}
			hosts, err := env.SSH.ListHosts(ctx)
			if err != nil {
				return "", err
			}
			folders, _ := env.SSH.ListFolders(ctx)
			folderNames := make(map[string]string, len(folders))
			for _, f := range folders {
				folderNames[f.ID] = f.Name
			}
			if len(hosts) == 0 {
				return "No SSH hosts configured yet. Ask the user to add one on the /ssh page.", nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Configured SSH hosts (%d):\n", len(hosts))
			for _, h := range hosts {
				folder := folderNames[h.FolderID]
				if folder != "" {
					folder = "[" + folder + "] "
				}
				status := "idle"
				if h.Connected {
					status = "connected"
				}
				fmt.Fprintf(&b, "- %s%s (id=%s) | %s@%s:%d | proxy=%s | aiPolicy=%s | status=%s",
					folder, h.Name, h.ID, h.Username, h.Host, h.Port, h.ProxyType, h.AIPolicy, status)
				if h.Note != "" {
					fmt.Fprintf(&b, " | note=%s", strings.Join(strings.Fields(h.Note), " "))
				}
				b.WriteByte('\n')
			}
			return strings.TrimRight(b.String(), "\n"), nil
		},
	}
}

// ExecTool builds `ssh_exec`.
func ExecTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "ssh_exec",
			Description: "Execute a non-interactive shell command on a configured SSH host using server-stored credentials (never ask the user for passwords or keys). Respects the host's AI security policy.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"host": map[string]any{
						"type":        "string",
						"description": "Target SSH host ID, display name, or user@host from ssh_list_hosts.",
					},
					"command": map[string]any{
						"type":        "string",
						"description": "Shell command to execute on the remote host.",
					},
					"cwd": map[string]any{
						"type":        "string",
						"description": "Optional remote working directory to cd into before running command.",
					},
					"timeout_seconds": map[string]any{
						"type":        "integer",
						"description": "Optional timeout in seconds (default 45, max 300).",
					},
				},
				"required": []string{"host", "command"},
			},
		},
		Execute: func(ctx context.Context, rawArgs string, env *tooling.Env) (string, error) {
			if env == nil || env.SSH == nil {
				return "", errors.New("ssh workspace is not enabled")
			}
			var args struct {
				Host           string `json:"host"`
				Command        string `json:"command"`
				CWD            string `json:"cwd"`
				TimeoutSeconds int    `json:"timeout_seconds"`
			}
			if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			host, err := env.SSH.ResolveHost(ctx, args.Host)
			if err != nil {
				return "", err
			}
			if err := EnforceExecPolicy(host, args.Command); err != nil {
				return "", err
			}
			timeoutSec := args.TimeoutSeconds
			if timeoutSec <= 0 {
				timeoutSec = defaultAIExecTimeout
			}
			if timeoutSec > maxAIExecTimeoutSec {
				timeoutSec = maxAIExecTimeoutSec
			}
			res, err := env.SSH.Exec(ctx, host.ID, args.Command, args.CWD, time.Duration(timeoutSec)*time.Second)
			if err != nil {
				if res.Stdout != "" || res.Stderr != "" {
					return formatExecResult(host, res) + "\nError: " + err.Error(), err
				}
				return "", err
			}
			env.SetDetail("host", host.Name)
			env.SetDetail("exitCode", res.ExitCode)
			env.SetDetail("durationMs", res.DurationMS)
			return formatExecResult(host, res), nil
		},
	}
}

// SFTPListTool builds `ssh_sftp_list`.
func SFTPListTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "ssh_sftp_list",
			Description: "List files and directories on a configured SSH host via SFTP, returning Unix permissions, owner, group, size, and modified time.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"host": map[string]any{
						"type":        "string",
						"description": "Target SSH host ID, display name, or user@host.",
					},
					"path": map[string]any{
						"type":        "string",
						"description": "Remote directory path (empty or '~' for home directory).",
					},
				},
				"required": []string{"host"},
			},
		},
		Execute: func(ctx context.Context, rawArgs string, env *tooling.Env) (string, error) {
			if env == nil || env.SSH == nil {
				return "", errors.New("ssh workspace is not enabled")
			}
			var args struct {
				Host string `json:"host"`
				Path string `json:"path"`
			}
			if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			host, err := env.SSH.ResolveHost(ctx, args.Host)
			if err != nil {
				return "", err
			}
			if host.EffectiveAIPolicy() == sshbox.AIPolicyDeny {
				return "", fmt.Errorf("AI access is denied on SSH host %q (aiPolicy=deny)", host.Name)
			}
			listing, err := env.SSH.ListDir(ctx, host.ID, args.Path)
			if err != nil {
				return "", err
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Host: %s | Path: %s (%d entries)\n", host.Name, listing.Path, len(listing.Entries))
			for _, e := range listing.Entries {
				t := time.UnixMilli(e.ModTime).Format("2006-01-02 15:04")
				fmt.Fprintf(&b, "%s  %-8s %-8s %10d  %s  %s\n", e.Mode, e.Owner, e.Group, e.Size, t, e.Name)
			}
			return strings.TrimRight(b.String(), "\n"), nil
		},
	}
}

// SFTPReadTool builds `ssh_sftp_read`.
func SFTPReadTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "ssh_sftp_read",
			Description: "Read a remote text file from a configured SSH host via SFTP.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"host": map[string]any{
						"type":        "string",
						"description": "Target SSH host ID, display name, or user@host.",
					},
					"path": map[string]any{
						"type":        "string",
						"description": "Absolute or relative remote file path.",
					},
					"max_bytes": map[string]any{
						"type":        "integer",
						"description": "Optional maximum bytes to read (default 262144).",
					},
				},
				"required": []string{"host", "path"},
			},
		},
		Execute: func(ctx context.Context, rawArgs string, env *tooling.Env) (string, error) {
			if env == nil || env.SSH == nil {
				return "", errors.New("ssh workspace is not enabled")
			}
			var args struct {
				Host     string `json:"host"`
				Path     string `json:"path"`
				MaxBytes int64  `json:"max_bytes"`
			}
			if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			host, err := env.SSH.ResolveHost(ctx, args.Host)
			if err != nil {
				return "", err
			}
			if host.EffectiveAIPolicy() == sshbox.AIPolicyDeny {
				return "", fmt.Errorf("AI access is denied on SSH host %q (aiPolicy=deny)", host.Name)
			}
			limit := args.MaxBytes
			if limit <= 0 || limit > defaultAIReadMaxBytes {
				limit = defaultAIReadMaxBytes
			}
			data, truncated, err := env.SSH.ReadFile(ctx, host.ID, args.Path, limit)
			if err != nil {
				return "", err
			}
			out := string(data)
			if truncated {
				out += fmt.Sprintf("\n...[truncated at %d bytes]", limit)
			}
			return out, nil
		},
	}
}

// SFTPWriteTool builds `ssh_sftp_write`.
func SFTPWriteTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: tooling.Definition{
			Name:        "ssh_sftp_write",
			Description: "Write text content to a remote file on a configured SSH host via SFTP. Blocked on readonly/deny hosts.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"host": map[string]any{
						"type":        "string",
						"description": "Target SSH host ID, display name, or user@host.",
					},
					"path": map[string]any{
						"type":        "string",
						"description": "Remote file path to create or overwrite.",
					},
					"content": map[string]any{
						"type":        "string",
						"description": "UTF-8 file content to write.",
					},
				},
				"required": []string{"host", "path", "content"},
			},
		},
		Execute: func(ctx context.Context, rawArgs string, env *tooling.Env) (string, error) {
			if env == nil || env.SSH == nil {
				return "", errors.New("ssh workspace is not enabled")
			}
			var args struct {
				Host    string `json:"host"`
				Path    string `json:"path"`
				Content string `json:"content"`
			}
			if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
				return "", fmt.Errorf("invalid arguments: %w", err)
			}
			host, err := env.SSH.ResolveHost(ctx, args.Host)
			if err != nil {
				return "", err
			}
			switch host.EffectiveAIPolicy() {
			case sshbox.AIPolicyDeny:
				return "", fmt.Errorf("AI access is denied on SSH host %q (aiPolicy=deny)", host.Name)
			case sshbox.AIPolicyReadOnly:
				return "", fmt.Errorf("SSH host %q is configured as readonly for AI; refusing SFTP write to %s", host.Name, args.Path)
			case sshbox.AIPolicyAskWrite, sshbox.AIPolicyAllowAll:
			}
			n, err := env.SSH.WriteFile(ctx, host.ID, args.Path, strings.NewReader(args.Content))
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("Wrote %d bytes to %s:%s", n, host.Name, path.Clean(args.Path)), nil
		},
	}
}

// EnforceExecPolicy validates command against host.AIPolicy using shellpolicy's
// AST analyzer.
func EnforceExecPolicy(host sshbox.Host, command string) error {
	switch host.EffectiveAIPolicy() {
	case sshbox.AIPolicyDeny:
		return fmt.Errorf("AI access is denied on SSH host %q (aiPolicy=deny)", host.Name)
	case sshbox.AIPolicyReadOnly:
		if !IsReadOnlyCommand(command) {
			return fmt.Errorf("SSH host %q is configured as readonly for AI; command %q is not a strictly read-only inspection command", host.Name, command)
		}
	case sshbox.AIPolicyAskWrite, sshbox.AIPolicyAllowAll:
		// Allowed to proceed (turn-level permission gate handles interactive approval for ask-write).
	}
	return nil
}

// IsReadOnlyCommand returns true only when shellpolicy decomposes command
// strictly (no redirects/subshells/control-flow), marks it non-dangerous, and
// every sub-command belongs to a conservative read-only inspection allowlist.
func IsReadOnlyCommand(command string) bool {
	analysis := shellpolicy.Analyze(command)
	if !analysis.Strict || analysis.Dangerous || len(analysis.StrictCommands) == 0 {
		return false
	}
	for _, cmd := range analysis.StrictCommands {
		if !isReadOnlyInvocation(cmd.Args) {
			return false
		}
	}
	return true
}

func isReadOnlyInvocation(args []string) bool {
	if len(args) == 0 {
		return false
	}
	bin := strings.ToLower(filepath.Base(strings.ReplaceAll(args[0], "\\", "/")))
	switch bin {
	case "ls", "ll", "dir", "pwd", "cat", "head", "tail", "nl", "wc", "stat", "file",
		"grep", "egrep", "fgrep", "rg", "awk", "cut", "sort", "uniq", "tr", "less",
		"df", "du", "free", "uptime", "uname", "hostname", "whoami", "id", "w", "who",
		"ps", "pgrep", "lscpu", "lsblk", "lsusb", "lspci", "nproc", "date", "cal",
		"ss", "netstat", "ping", "dig", "nslookup", "host", "env", "printenv", "which",
		"whereis", "type", "readlink", "realpath", "basename", "dirname", "md5sum", "sha256sum",
		"journalctl", "dmesg":
		return true
	case "find":
		// Disallow mutating flags on find.
		for _, a := range args[1:] {
			switch a {
			case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fls", "-fprint", "-fprint0", "-fprintf":
				return false
			}
		}
		return true
	case "systemctl":
		if len(args) < 2 {
			return false
		}
		switch args[1] {
		case "status", "is-active", "is-enabled", "is-failed", "list-units", "list-unit-files", "list-timers", "show":
			return true
		}
		return false
	case "docker", "podman":
		if len(args) < 2 {
			return false
		}
		switch args[1] {
		case "ps", "images", "logs", "inspect", "stats", "info", "version", "network", "volume":
			if (args[1] == "network" || args[1] == "volume") && (len(args) < 3 || (args[2] != "ls" && args[2] != "inspect")) {
				return false
			}
			return true
		}
		return false
	case "kubectl":
		if len(args) < 2 {
			return false
		}
		switch args[1] {
		case "get", "describe", "logs", "top", "version", "cluster-info":
			return true
		}
		return false
	case "git":
		if len(args) < 2 {
			return false
		}
		switch args[1] {
		case "status", "log", "diff", "show", "branch", "tag", "rev-parse", "remote":
			return true
		}
		return false
	case "ip":
		if len(args) >= 2 {
			switch args[1] {
			case "addr", "a", "route", "r", "link", "l", "neigh":
				for _, a := range args[2:] {
					if a == "add" || a == "del" || a == "delete" || a == "set" || a == "flush" || a == "replace" {
						return false
					}
				}
				return true
			}
		}
		return false
	}
	return false
}

func formatExecResult(host sshbox.Host, res sshbox.ExecResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s (%s@%s:%d) | exit=%d | %dms]\n", host.Name, host.Username, host.Host, host.EffectivePort(), res.ExitCode, res.DurationMS)
	if res.Stdout != "" {
		b.WriteString(res.Stdout)
		if !strings.HasSuffix(res.Stdout, "\n") {
			b.WriteByte('\n')
		}
	}
	if res.Stderr != "" {
		b.WriteString("--- stderr ---\n")
		b.WriteString(res.Stderr)
		if !strings.HasSuffix(res.Stderr, "\n") {
			b.WriteByte('\n')
		}
	}
	if res.Truncated {
		b.WriteString("...[output truncated at 256 KiB]\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
