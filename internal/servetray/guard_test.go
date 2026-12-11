package servetray

import (
	"net"
	"path/filepath"
	"testing"
)

func TestIsTempDirPath(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	nested := filepath.Join(tmp, "Rar$EXa1234")
	exeInTemp := filepath.Join(nested, "pinecode.exe")
	goRunExe := filepath.Join(tmp, "go-build12345", "b001", "exe", "pinecode.exe")

	if !isTempDirPath(exeInTemp, "/home/user", tmp) {
		t.Fatal("expected executable inside temp dir to be flagged")
	}
	if !isTempDirPath("/opt/pinecode/pinecode", nested, tmp) {
		t.Fatal("expected cwd inside temp dir to be flagged")
	}
	if isTempDirPath(goRunExe, "/home/user/project", tmp) {
		t.Fatal("expected go run ephemeral binary not to be flagged")
	}
	if isTempDirPath("/opt/pinecode/bin/pinecode", "/opt/pinecode", tmp) {
		t.Fatal("expected normal install path not to be flagged")
	}
}

func TestPickAvailableAddress(t *testing.T) {
	t.Parallel()

	addr, err := PickAvailableAddress("127.0.0.1:4007")
	if err != nil {
		t.Fatalf("PickAvailableAddress: %v", err)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", addr, err)
	}
	if host != "127.0.0.1" {
		t.Fatalf("host = %q, want 127.0.0.1", host)
	}
	if port == "" || port == "0" {
		t.Fatalf("invalid port %q", port)
	}
}
