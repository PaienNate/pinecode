package prompts

import (
	"strings"
	"testing"

	"auth/internal/host/platform"
)

func TestShellGuidanceMatchesDialect(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		shell   platform.Shell
		goos    string
		want    []string
		notWant []string
	}{
		{
			name:    "pwsh",
			shell:   platform.Shell{Kind: platform.ShellPwsh},
			goos:    "windows",
			want:    []string{"PowerShell 7+", "$env:NAME", "&&", "nul", "not bash/POSIX"},
			notWant: []string{"export NAME=value", "cmd.exe"},
		},
		{
			name:    "windows powershell 5.1",
			shell:   platform.Shell{Kind: platform.ShellPowerShell},
			goos:    "windows",
			want:    []string{"Windows PowerShell 5.1", "NOT supported", "if ($?)", "nul"},
			notWant: []string{"PowerShell 7+", "export NAME=value"},
		},
		{
			name:    "cmd",
			shell:   platform.Shell{Kind: platform.ShellCmd},
			goos:    "windows",
			want:    []string{"cmd.exe", "set NAME=value", "%NAME%", "nul"},
			notWant: []string{"Get-ChildItem", "export NAME=value"},
		},
		{
			name:    "git bash",
			shell:   platform.Shell{Kind: platform.ShellBash, Path: `C:\Program Files\Git\bin\bash.exe`},
			goos:    "windows",
			want:    []string{"Git Bash", "bash/POSIX", "/dev/null", "/c/...", "Do not choose PowerShell"},
			notWant: []string{"Cygwin Bash", "MSYS2 Bash", "WSL Bash", "set NAME=value"},
		},
		{
			name:    "msys2 bash",
			shell:   platform.Shell{Kind: platform.ShellBash, Path: `C:\msys64\usr\bin\bash.exe`},
			goos:    "windows",
			want:    []string{"MSYS2 Bash", "/dev/null", "/c/..."},
			notWant: []string{"Git Bash", "Cygwin Bash", "WSL Bash"},
		},
		{
			name:    "cygwin bash",
			shell:   platform.Shell{Kind: platform.ShellBash, Path: `C:\cygwin64\bin\bash.exe`},
			goos:    "windows",
			want:    []string{"Cygwin Bash", "/dev/null", "/cygdrive/c/..."},
			notWant: []string{"Git Bash", "MSYS2 Bash", "WSL Bash"},
		},
		{
			name:    "wsl bash",
			shell:   platform.Shell{Kind: platform.ShellBash, Path: `C:\Windows\System32\bash.exe`},
			goos:    "windows",
			want:    []string{"WSL Bash", "/dev/null", "/mnt/c/..."},
			notWant: []string{"Git Bash", "MSYS2 Bash", "Cygwin Bash"},
		},
		{
			name:    "unix bash",
			shell:   platform.Shell{Kind: platform.ShellBash, Path: "/bin/bash"},
			goos:    "linux",
			want:    []string{"bash", "/dev/null", "export NAME=value"},
			notWant: []string{"Git Bash", "/c/...", "use `nul`"},
		},
		{
			name:    "zsh",
			shell:   platform.Shell{Kind: platform.ShellZsh},
			goos:    "darwin",
			want:    []string{"zsh", "no_nomatch", "/dev/null"},
			notWant: []string{"Get-ChildItem", "Git Bash"},
		},
		{
			name:    "posix sh",
			shell:   platform.Shell{Kind: platform.ShellSh},
			goos:    "linux",
			want:    []string{"POSIX sh", "bashisms", "/dev/null"},
			notWant: []string{"Git Bash", "Get-ChildItem"},
		},
		{
			name:    "dash uses posix sh guidance",
			shell:   platform.Shell{Kind: platform.ShellKind("dash")},
			goos:    "linux",
			want:    []string{"POSIX sh", "bashisms"},
			notWant: []string{"Git Bash"},
		},
		{
			name:    "busybox",
			shell:   platform.Shell{Kind: platform.ShellBusyBox},
			goos:    "linux",
			want:    []string{"BusyBox sh", "POSIX/ash", "bashisms", "/dev/null"},
			notWant: []string{"Get-ChildItem", "Git Bash"},
		},
		{
			name:    "fish",
			shell:   platform.Shell{Kind: platform.ShellKind("fish")},
			goos:    "linux",
			want:    []string{"fish", "set -x NAME value", "and", "or"},
			notWant: []string{"export NAME=value"},
		},
		{
			name:    "nushell",
			shell:   platform.Shell{Kind: platform.ShellKind("nu")},
			goos:    "darwin",
			want:    []string{"Nushell", "$env.NAME", "pipeline commands"},
			notWant: []string{"export NAME=value"},
		},
		{
			name:    "unknown fallback",
			shell:   platform.Shell{Kind: platform.ShellKind("tcsh")},
			goos:    "linux",
			want:    []string{"tcsh", "native syntax"},
			notWant: []string{"Get-ChildItem", "/dev/null"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ShellGuidance(tc.shell, tc.goos)
			if got == "" {
				t.Fatal("ShellGuidance returned empty guidance")
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("ShellGuidance missing %q:\n%s", want, got)
				}
			}
			for _, unwanted := range tc.notWant {
				if strings.Contains(got, unwanted) {
					t.Errorf("ShellGuidance unexpectedly contains %q:\n%s", unwanted, got)
				}
			}
		})
	}
}

func TestDefaultTemplatesRenderShellGuidance(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		key  string
		src  string
	}{
		{name: "agent", key: "agent", src: Default("agent")},
		{name: "staff", key: RoleStaff, src: Default(RoleStaff)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(tc.src, "{{.ShellGuidance}}") {
				t.Fatalf("%s template does not render ShellGuidance", tc.name)
			}
			got, err := RenderSource(tc.key, tc.src, TemplateData{
				OS:            "Windows",
				Shell:         "bash",
				ShellGuidance: "USE GIT BASH SYNTAX",
				Language:      "zh-CN",
			})
			if err != nil {
				t.Fatalf("RenderSource: %v", err)
			}
			if !strings.Contains(got, "Shell: bash\nUSE GIT BASH SYNTAX") {
				t.Errorf("rendered %s prompt does not carry shell guidance:\n%s", tc.name, got)
			}
		})
	}
}
