package unilog

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewOptionsDefaults(t *testing.T) {
	o := NewOptions()

	if o.Name != "app" {
		t.Fatalf("Name = %q, want %q", o.Name, "app")
	}
	if !o.EnablePrefix {
		t.Fatal("EnablePrefix = false, want true")
	}
	if !o.LogInConsole {
		t.Fatal("LogInConsole = false, want true")
	}
	if o.Level != "info" {
		t.Fatalf("Level = %q, want %q", o.Level, "info")
	}
	if o.Format != "console" {
		t.Fatalf("Format = %q, want %q", o.Format, "console")
	}
}

func TestValidateRejectsBadLevelAndFormat(t *testing.T) {
	o := NewOptions()
	o.Level = "nope"
	o.Format = "xml"

	errs := o.Validate()
	if len(errs) < 2 {
		t.Fatalf("Validate() returned %d errors, want at least 2", len(errs))
	}
}

func TestNewAppliesDefaultsToZeroValueOptions(t *testing.T) {
	dir := t.TempDir()
	o := &Options{
		Director: dir,
	}

	logger, err := New(o)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.Info("defaulted")
	_ = logger.Sync()

	gotPath := filepath.Join(dir, time.Now().Format("2006-01-02"), "app-info.log")
	data, err := os.ReadFile(gotPath)
	if err != nil {
		t.Fatalf("read log file %q: %v", gotPath, err)
	}
	text := string(data)
	if !strings.Contains(text, "[app]") {
		t.Fatalf("log output %q does not contain default prefix", text)
	}
}

func TestNewRejectsInvalidConfiguration(t *testing.T) {
	_, err := New(&Options{
		Level:  "bad-level",
		Format: "bad-format",
	})
	if err == nil {
		t.Fatal("New() error = nil, want validation error")
	}
}

func TestNewWritesToDailyLevelFile(t *testing.T) {
	dir := t.TempDir()
	o := NewOptions()
	o.Director = dir
	o.Name = "platform"
	o.EnablePrefix = true
	o.Level = "debug"
	o.Format = "console"
	o.LogInConsole = false

	logger, err := New(o)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.Info("hello unilog")
	_ = logger.Sync()

	gotPath := filepath.Join(dir, time.Now().Format("2006-01-02"), "platform-info.log")
	data, err := os.ReadFile(gotPath)
	if err != nil {
		t.Fatalf("read log file %q: %v", gotPath, err)
	}
	text := string(data)
	if !strings.Contains(text, "[platform]") {
		t.Fatalf("log output %q does not contain prefix", text)
	}
	if !strings.Contains(text, "hello unilog") {
		t.Fatalf("log output %q does not contain message", text)
	}
	if !strings.Contains(text, time.Now().Format("2006/01/02 - ")) {
		t.Fatalf("log output %q does not contain internal-style time format", text)
	}
}

func TestNewWritesToStdoutWhenEnabled(t *testing.T) {
	dir := t.TempDir()
	o := NewOptions()
	o.Director = dir
	o.LogInConsole = true
	o.EnablePrefix = false
	o.Format = "console"
	o.Level = "info"

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error = %v", err)
	}
	os.Stdout = w //nolint:reassign // test captures stdout pipe
	defer func() {
		os.Stdout = oldStdout //nolint:reassign // restore captured stdout
	}()

	logger, err := New(o)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.Info("stdout check")
	_ = logger.Sync()
	_ = w.Close()

	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if !bytes.Contains(out, []byte("stdout check")) {
		t.Fatalf("stdout output %q does not contain message", string(out))
	}
}

func TestNewUsesJSONEncoderAndShortCaller(t *testing.T) {
	dir := t.TempDir()
	o := NewOptions()
	o.Director = dir
	o.LogInConsole = false
	o.Format = "json"
	o.Level = "info"
	o.EnablePrefix = false

	logger, err := New(o)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	logger.Info("json check")
	_ = logger.Sync()

	gotPath := filepath.Join(dir, time.Now().Format("2006-01-02"), "app-info.log")
	data, err := os.ReadFile(gotPath)
	if err != nil {
		t.Fatalf("read log file %q: %v", gotPath, err)
	}

	var payload map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(data), &payload); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, raw=%q", err, string(data))
	}
	if _, ok := payload["time"].(string); !ok {
		t.Fatalf("payload time field missing or not string: %#v", payload["time"])
	}
	caller, _ := payload["caller"].(string)
	if !strings.Contains(caller, "unilog_test.go:") {
		t.Fatalf("caller = %q, want short test file path", caller)
	}
}
