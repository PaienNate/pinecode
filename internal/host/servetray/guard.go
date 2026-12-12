package servetray

import (
	"crypto/rand"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// ErrTempDirRun is returned when PineCode is launched from a temporary
// directory (typically by double-clicking the executable inside an archive
// without extracting it first).
var ErrTempDirRun = errors.New("refusing to run PineCode from a temporary directory; please extract the archive first")

var hideUIFlag atomic.Bool

// SetHideUI controls whether interactive tray startup skips auto-opening the
// web UI (for example, when launched at Windows login with --hide-ui).
func SetHideUI(hide bool) { hideUIFlag.Store(hide) }

// HideUI reports whether startup auto-open is suppressed.
func HideUI() bool { return hideUIFlag.Load() }

// CheckTempDir refuses to run when the executable or working directory sits
// inside the OS temporary directory (ignoring `go run` ephemeral build paths).
// On Windows interactive sessions, it also displays a warning MessageBox.
func CheckTempDir() error {
	exe, _ := os.Executable()
	cwd, _ := os.Getwd()
	if !isTempDirPath(exe, cwd, os.TempDir()) {
		return nil
	}
	showTempDirWarning()
	return ErrTempDirRun
}

// CheckAlreadyRunning checks whether another PineCode instance already holds
// the single-instance mutex on Windows. Returns true when startup should abort
// (the operator chose not to launch a second instance). Always returns false on
// non-Windows platforms or non-interactive services.
func CheckAlreadyRunning() bool {
	return checkPlatformAlreadyRunning()
}

// PromptPortConflict asks the operator whether to switch to a random free port
// when addr is already in use. On non-Windows or non-interactive runs it always
// returns false without prompting.
func PromptPortConflict(addr string) bool {
	return promptPlatformPortConflict(addr)
}

// PickAvailableAddress picks a free TCP port in [3000, 7000) preserving the
// host portion of currentAddr (e.g. "127.0.0.1:4007" -> "127.0.0.1:5123",
// ":4007" -> ":5123"). Falls back to an OS-assigned ephemeral port if needed.
func PickAvailableAddress(currentAddr string) (string, error) {
	host, _, err := net.SplitHostPort(currentAddr)
	if err != nil {
		host = ""
	}
	for range 32 {
		n, randErr := rand.Int(rand.Reader, big.NewInt(4000))
		if randErr != nil {
			break
		}
		candidate := net.JoinHostPort(host, formatPort(3000+int(n.Int64())))
		ln, listenErr := net.Listen("tcp", candidate)
		if listenErr == nil {
			_ = ln.Close()
			return candidate, nil
		}
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return "", err
	}
	assigned := ln.Addr().String()
	_ = ln.Close()
	if _, port, splitErr := net.SplitHostPort(assigned); splitErr == nil {
		return net.JoinHostPort(host, port), nil
	}
	return assigned, nil
}

func formatPort(port int) string {
	if port <= 0 {
		return "0"
	}
	var digits [10]byte
	i := len(digits)
	for port > 0 {
		i--
		digits[i] = byte('0' + port%10)
		port /= 10
	}
	return string(digits[i:])
}

func isTempDirPath(exePath, cwd, tempDir string) bool {
	tempDir = strings.TrimSpace(tempDir)
	if tempDir == "" {
		return false
	}
	normTemp := normalizePathForTempCheck(tempDir)
	if normTemp == "" {
		return false
	}

	if exe := strings.TrimSpace(exePath); exe != "" {
		lowerExe := strings.ToLower(exe)
		// Allow `go run .` during development, which compiles into temp/go-build*.
		if strings.Contains(lowerExe, "go-build") {
			return false
		}
		if isInsideDir(filepath.Dir(exe), normTemp) {
			return true
		}
	}

	if dir := strings.TrimSpace(cwd); dir != "" && isInsideDir(dir, normTemp) {
		return true
	}
	return false
}

func normalizePathForTempCheck(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	p = filepath.Clean(p)
	p = strings.ReplaceAll(p, `\`, "/")
	p = strings.TrimRight(p, "/")
	return strings.ToLower(p)
}

func isInsideDir(candidate, normalizedRoot string) bool {
	norm := normalizePathForTempCheck(candidate)
	if norm == "" || normalizedRoot == "" {
		return false
	}
	return norm == normalizedRoot || strings.HasPrefix(norm, normalizedRoot+"/")
}
