package unilog

import (
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestSetupRoutesZapStdLogAndSlog(t *testing.T) {
	dir := t.TempDir()
	opts := &Options{
		Name:         "pinecode",
		EnablePrefix: true,
		Level:        "info",
		Format:       "console",
		Director:     dir,
		LogInConsole: false,
	}

	_, cleanup, err := Setup(opts)
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}

	zap.L().Info("zap-entry")
	log.Print("stdlog-entry")
	slog.Default().Info("slog-entry", "k", "v")
	cleanup()

	gotPath := filepath.Join(dir, time.Now().Format("2006-01-02"), "pinecode-info.log")
	data, err := os.ReadFile(gotPath)
	if err != nil {
		t.Fatalf("read log file %q: %v", gotPath, err)
	}
	text := string(data)
	for _, want := range []string{"[pinecode]", "zap-entry", "stdlog-entry", "slog-entry"} {
		if !strings.Contains(text, want) {
			t.Fatalf("log output %q missing %q", text, want)
		}
	}
}
