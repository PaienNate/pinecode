package desktop

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"auth/internal/host/platform"
)

// EditorCandidate describes a locally installed IDE/editor that can open a
// workspace directory or file.
type EditorCandidate struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

type editorSpec struct {
	id         string
	name       string
	commands   []string
	macApps    []string
	winPaths   []string
	linuxPaths []string
}

var knownEditors = []editorSpec{
	{
		id:       "vscode",
		name:     "VS Code",
		commands: []string{"code", "code-insiders"},
		macApps:  []string{"/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code"},
		winPaths: []string{
			`%LOCALAPPDATA%\Programs\Microsoft VS Code\bin\code.cmd`,
			`%PROGRAMFILES%\Microsoft VS Code\bin\code.cmd`,
		},
		linuxPaths: []string{"/usr/bin/code", "/usr/local/bin/code", "/snap/bin/code"},
	},
	{
		id:       "cursor",
		name:     "Cursor",
		commands: []string{"cursor"},
		macApps:  []string{"/Applications/Cursor.app/Contents/Resources/app/bin/cursor"},
		winPaths: []string{
			`%LOCALAPPDATA%\Programs\cursor\resources\app\bin\cursor.cmd`,
			`%LOCALAPPDATA%\Programs\Cursor\Cursor.exe`,
		},
		linuxPaths: []string{"/usr/bin/cursor", "/usr/local/bin/cursor"},
	},
	{
		id:       "trae",
		name:     "Trae",
		commands: []string{"trae"},
		macApps:  []string{"/Applications/Trae.app/Contents/Resources/app/bin/trae"},
		winPaths: []string{
			`%LOCALAPPDATA%\Programs\Trae\bin\trae.cmd`,
			`%LOCALAPPDATA%\Programs\Trae\Trae.exe`,
		},
		linuxPaths: []string{"/usr/bin/trae", "/usr/local/bin/trae"},
	},
	{
		id:       "windsurf",
		name:     "Windsurf",
		commands: []string{"windsurf"},
		macApps:  []string{"/Applications/Windsurf.app/Contents/Resources/app/bin/windsurf"},
		winPaths: []string{
			`%LOCALAPPDATA%\Programs\Windsurf\bin\windsurf.cmd`,
		},
		linuxPaths: []string{"/usr/bin/windsurf", "/usr/local/bin/windsurf"},
	},
	{
		id:       "zed",
		name:     "Zed",
		commands: []string{"zed", "zeditor"},
		macApps:  []string{"/Applications/Zed.app/Contents/MacOS/cli"},
		winPaths: []string{
			`%LOCALAPPDATA%\Programs\Zed\Zed.exe`,
		},
		linuxPaths: []string{"/usr/bin/zed", "/usr/local/bin/zed", "/usr/bin/zeditor"},
	},
	{
		id:       "goland",
		name:     "GoLand",
		commands: []string{"goland"},
		macApps:  []string{"/Applications/GoLand.app/Contents/MacOS/goland"},
		winPaths: []string{
			`%LOCALAPPDATA%\Programs\GoLand\bin\goland64.exe`,
		},
		linuxPaths: []string{"/usr/local/bin/goland", "/snap/bin/goland"},
	},
	{
		id:       "idea",
		name:     "IntelliJ IDEA",
		commands: []string{"idea"},
		macApps:  []string{"/Applications/IntelliJ IDEA.app/Contents/MacOS/idea"},
		winPaths: []string{
			`%LOCALAPPDATA%\Programs\IntelliJ IDEA Ultimate\bin\idea64.exe`,
			`%LOCALAPPDATA%\Programs\IntelliJ IDEA Community Edition\bin\idea64.exe`,
		},
		linuxPaths: []string{"/usr/local/bin/idea", "/snap/bin/intellij-idea-ultimate"},
	},
	{
		id:         "sublime",
		name:       "Sublime Text",
		commands:   []string{"subl"},
		macApps:    []string{"/Applications/Sublime Text.app/Contents/SharedSupport/bin/subl"},
		winPaths:   []string{`%PROGRAMFILES%\Sublime Text\subl.exe`},
		linuxPaths: []string{"/usr/bin/subl", "/usr/local/bin/subl"},
	},
}

// DetectEditors discovers installed local IDEs and editors in priority order.
func DetectEditors() []EditorCandidate {
	out := make([]EditorCandidate, 0, len(knownEditors))
	for _, spec := range knownEditors {
		if bin := resolveEditorBinary(spec); bin != "" {
			out = append(out, EditorCandidate{
				ID:   spec.id,
				Name: spec.name,
				Path: bin,
			})
		}
	}
	return out
}

func resolveEditorBinary(spec editorSpec) string {
	for _, cmd := range spec.commands {
		if p, err := exec.LookPath(cmd); err == nil && p != "" {
			return p
		}
	}
	var paths []string
	switch runtime.GOOS {
	case "darwin":
		paths = spec.macApps
	case "windows":
		paths = spec.winPaths
	default:
		paths = spec.linuxPaths
	}
	for _, raw := range paths {
		expanded := expandWinPercentEnv(raw)
		if info, err := os.Stat(expanded); err == nil && !info.IsDir() {
			return expanded
		}
	}
	return ""
}

func expandWinPercentEnv(p string) string {
	if !strings.Contains(p, "%") {
		return p
	}
	out := p
	for _, key := range []string{"LOCALAPPDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "USERPROFILE"} {
		if val := os.Getenv(key); val != "" {
			out = strings.ReplaceAll(out, "%"+key+"%", val)
		}
	}
	return out
}

// OpenInEditor launches the requested local IDE (or custom command template
// containing `${path}`) on targetPath without invoking a shell.
func OpenInEditor(editorID, customCommand, targetPath string) error {
	targetPath = filepath.Clean(strings.TrimSpace(targetPath))
	if targetPath == "" || targetPath == "." {
		return errors.New("target path is required")
	}
	if _, err := os.Stat(targetPath); err != nil {
		return fmt.Errorf("target path unavailable: %w", err)
	}

	if tpl := strings.TrimSpace(customCommand); tpl != "" {
		argv, err := parseEditorTemplate(tpl, targetPath)
		if err != nil {
			return err
		}
		return startDetachedEditor(argv[0], argv[1:]...)
	}

	id := strings.ToLower(strings.TrimSpace(editorID))
	candidates := DetectEditors()
	var selected *EditorCandidate
	if id == "" {
		if len(candidates) == 0 {
			return errors.New("no supported local IDE detected")
		}
		selected = &candidates[0]
	} else {
		for i := range candidates {
			if candidates[i].ID == id {
				selected = &candidates[i]
				break
			}
		}
		if selected == nil {
			return fmt.Errorf("editor %q is not installed or could not be located", editorID)
		}
	}

	return startDetachedEditor(selected.Path, targetPath)
}

func parseEditorTemplate(tpl, targetPath string) ([]string, error) {
	tokens := splitCommandTokens(tpl)
	if len(tokens) == 0 {
		return nil, errors.New("custom editor command is empty")
	}
	substituted := false
	for i, tok := range tokens {
		if strings.Contains(tok, "${path}") {
			tokens[i] = strings.ReplaceAll(tok, "${path}", targetPath)
			substituted = true
		}
	}
	if !substituted {
		tokens = append(tokens, targetPath)
	}
	return tokens, nil
}

func splitCommandTokens(input string) []string {
	var tokens []string
	var cur strings.Builder
	var quote rune
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	for _, r := range input {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return tokens
}

func startDetachedEditor(bin string, args ...string) error {
	cmd := exec.Command(bin, args...) // #nosec G204 -- explicit loopback-only local IDE launcher with argv separation (no shell)
	platform.HideWindow(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch editor %q: %w", filepath.Base(bin), err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
