package platform

import (
	"slices"
	"strings"
	"testing"
)

func TestResolveShell(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		input     string
		wantKind  ShellKind
		wantArg0  string
		checkFlag string
	}{
		{
			name:      "windows git bash",
			input:     `C:\Program Files\Git\bin\bash.exe`,
			wantKind:  ShellBash,
			wantArg0:  `C:\Program Files\Git\bin\bash.exe`,
			checkFlag: "-c",
		},
		{
			name:      "windows pwsh",
			input:     `C:\Program Files\PowerShell\7\pwsh.exe`,
			wantKind:  ShellPwsh,
			wantArg0:  `C:\Program Files\PowerShell\7\pwsh.exe`,
			checkFlag: "-NoProfile",
		},
		{
			name:      "windows powershell",
			input:     `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`,
			wantKind:  ShellPowerShell,
			wantArg0:  `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`,
			checkFlag: "-NoProfile",
		},
		{
			name:      "windows cmd",
			input:     `C:\Windows\System32\cmd.exe`,
			wantKind:  ShellCmd,
			wantArg0:  `C:\Windows\System32\cmd.exe`,
			checkFlag: "/c",
		},
		{
			name:      "unix zsh",
			input:     "/usr/bin/zsh",
			wantKind:  ShellZsh,
			wantArg0:  "/usr/bin/zsh",
			checkFlag: "nomatch",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sh := ResolveShell(tc.input)
			if sh.Kind != tc.wantKind {
				t.Fatalf("ResolveShell(%q).Kind = %q, want %q", tc.input, sh.Kind, tc.wantKind)
			}
			exe, args := sh.Command("echo hi")
			if exe != tc.wantArg0 {
				t.Fatalf("Command exe = %q, want %q", exe, tc.wantArg0)
			}
			if !slices.Contains(args, tc.checkFlag) {
				t.Fatalf("Command args = %v, missing %q", args, tc.checkFlag)
			}
			if tc.wantKind == ShellPwsh || tc.wantKind == ShellPowerShell {
				if !strings.Contains(args[len(args)-1], "echo hi") {
					t.Fatalf("PowerShell script missing command: %q", args[len(args)-1])
				}
			}
		})
	}
}

func TestResolveShellWithFriendlyOptions(t *testing.T) {
	t.Parallel()

	options := []ShellOption{
		{Name: "Git Bash", Path: `D:\Git\bin\bash.exe`, Acceptable: true},
		{Name: "PowerShell 7", Path: `C:\Program Files\PowerShell\7\pwsh.exe`, Acceptable: true},
		{Name: "WSL Bash", Path: `C:\Windows\System32\bash.exe`, Acceptable: false},
	}

	// Friendly label stored by settings UI resolves to the real executable path.
	gitBash := resolveShellWithOptions("Git Bash", options, "windows")
	if gitBash.Kind != ShellBash || gitBash.Path != `D:\Git\bin\bash.exe` {
		t.Fatalf("resolveShellWithOptions(Git Bash) = %+v", gitBash)
	}

	pwsh := resolveShellWithOptions("PowerShell 7", options, "windows")
	if pwsh.Kind != ShellPwsh || pwsh.Path != `C:\Program Files\PowerShell\7\pwsh.exe` {
		t.Fatalf("resolveShellWithOptions(PowerShell 7) = %+v", pwsh)
	}

	// Bare "bash" prefers acceptable Git Bash over non-acceptable WSL Bash.
	bareBash := resolveShellWithOptions("bash", options, "windows")
	if bareBash.Kind != ShellBash || bareBash.Path != `D:\Git\bin\bash.exe` {
		t.Fatalf("resolveShellWithOptions(bash) = %+v, want Git Bash", bareBash)
	}

	// MSYS/Git Bash POSIX path (/usr/bin/bash) on Windows maps to Git Bash.
	posixBash := resolveShellWithOptions("/usr/bin/bash", options, "windows")
	if posixBash.Kind != ShellBash || posixBash.Path != `D:\Git\bin\bash.exe` {
		t.Fatalf("resolveShellWithOptions(/usr/bin/bash) = %+v, want Git Bash", posixBash)
	}
}
