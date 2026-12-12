package terminal

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"auth/internal/host/platform"
)

// parseOSCWorkingDir extracts the latest working directory reported via OSC 633
// (`ESC ] 633 ; P ; Cwd=<path> BEL/ST`) or OSC 7 (`ESC ] 7 ; file://host/path BEL/ST`).
func parseOSCWorkingDir(chunk []byte) (string, bool) {
	if len(chunk) == 0 || !bytes.Contains(chunk, []byte("\x1b]")) {
		return "", false
	}
	var latest string
	data := chunk
	for len(data) > 0 {
		start := bytes.Index(data, []byte("\x1b]"))
		if start < 0 {
			break
		}
		rest := data[start+2:]
		end := -1
		step := 1
		for i := range rest {
			if rest[i] == '\x07' {
				end = i
				step = 1
				break
			}
			if rest[i] == '\x1b' && i+1 < len(rest) && rest[i+1] == '\\' {
				end = i
				step = 2
				break
			}
		}
		if end < 0 {
			break
		}
		payload := string(rest[:end])
		data = rest[end+step:]

		if cwd, ok := parseSingleOSCPayload(payload); ok {
			latest = cwd
		}
	}
	return latest, latest != ""
}

func parseSingleOSCPayload(payload string) (string, bool) {
	if val, ok := strings.CutPrefix(payload, "633;P;Cwd="); ok {
		val = unescapeOSC633Value(strings.TrimSpace(val))
		if val != "" {
			return filepath.Clean(val), true
		}
	}
	if val, ok := strings.CutPrefix(payload, "7;"); ok {
		if parsed, err := url.Parse(strings.TrimSpace(val)); err == nil && parsed.Scheme == "file" {
			if unescaped, err := url.PathUnescape(parsed.Path); err == nil && strings.TrimSpace(unescaped) != "" {
				p := unescaped
				// Windows file:///C:/foo -> C:/foo
				if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
					p = p[1:]
				}
				return filepath.Clean(p), true
			}
		}
	}
	return "", false
}

func unescapeOSC633Value(s string) string {
	// VS Code / OSC 633 encodes semicolons/backslashes with \xHH or \\.
	if !strings.Contains(s, "\\") {
		return s
	}
	s = strings.ReplaceAll(s, `\\`, `\`)
	s = strings.ReplaceAll(s, `\x3b`, `;`)
	return s
}

// prepareShellIntegration wraps interactive bash/zsh launches on Unix with a
// lightweight temporary rcfile/ZDOTDIR that sources the user's normal rc file
// and emits OSC 633 CWD sequences on every prompt.
func prepareShellIntegration(resolved platform.Shell, baseEnv []string) (exe string, argv []string, extraEnv []string, cleanup func()) {
	exe, argv = interactiveShellArgv(resolved)
	if runtime.GOOS == "windows" {
		return exe, argv, nil, nil
	}

	switch resolved.Kind {
	case platform.ShellBash:
		tmpDir, err := os.MkdirTemp("", "pinecode-bash-int-*")
		if err != nil {
			return exe, argv, nil, nil
		}
		rcPath := filepath.Join(tmpDir, "bashrc")
		script := `# PineCode OSC 633 shell integration
if [ -f "$HOME/.bashrc" ]; then
  . "$HOME/.bashrc"
fi
__pinecode_osc633_cwd() {
  printf '\033]633;P;Cwd=%s\007' "$PWD"
}
case "${PROMPT_COMMAND:-}" in
  *__pinecode_osc633_cwd*) ;;
  "") PROMPT_COMMAND="__pinecode_osc633_cwd" ;;
  *) PROMPT_COMMAND="__pinecode_osc633_cwd; ${PROMPT_COMMAND}" ;;
esac
`
		if err := os.WriteFile(rcPath, []byte(script), 0o600); err != nil {
			_ = os.RemoveAll(tmpDir)
			return exe, argv, nil, nil
		}
		return exe, []string{"--rcfile", rcPath, "-i"}, nil, func() { _ = os.RemoveAll(tmpDir) }

	case platform.ShellZsh:
		tmpDir, err := os.MkdirTemp("", "pinecode-zsh-int-*")
		if err != nil {
			return exe, argv, nil, nil
		}
		origZdot := ""
		for _, entry := range baseEnv {
			if k, v, ok := strings.Cut(entry, "="); ok && k == "ZDOTDIR" {
				origZdot = v
				break
			}
		}
		rcPath := filepath.Join(tmpDir, ".zshrc")
		script := `# PineCode OSC 633 shell integration
if [ -n "${PINECODE_ORIG_ZDOTDIR:-}" ]; then
  export ZDOTDIR="$PINECODE_ORIG_ZDOTDIR"
  [ -f "$ZDOTDIR/.zshrc" ] && . "$ZDOTDIR/.zshrc"
else
  unset ZDOTDIR
  [ -f "$HOME/.zshrc" ] && . "$HOME/.zshrc"
fi
unset PINECODE_ORIG_ZDOTDIR
__pinecode_osc633_cwd() {
  printf '\033]633;P;Cwd=%s\007' "$PWD"
}
precmd_functions+=(__pinecode_osc633_cwd)
`
		if err := os.WriteFile(rcPath, []byte(script), 0o600); err != nil {
			_ = os.RemoveAll(tmpDir)
			return exe, argv, nil, nil
		}
		extra := []string{"ZDOTDIR=" + tmpDir}
		if origZdot != "" {
			extra = append(extra, "PINECODE_ORIG_ZDOTDIR="+origZdot)
		}
		return exe, argv, extra, func() { _ = os.RemoveAll(tmpDir) }
	default:
		return exe, argv, nil, nil
	}
}
