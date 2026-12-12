package platform

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func TestRevealArgv(t *testing.T) {
	t.Parallel()

	stubLook := func(avail ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			if slices.Contains(avail, name) {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		}
	}

	if got := revealArgv("windows", stubLook(), `C:\work\proj`, true); !slices.Equal(got, []string{"explorer.exe", `C:\work\proj`}) {
		t.Fatalf("windows dir = %v", got)
	}
	if got := revealArgv("windows", stubLook(), `C:\work\proj\main.go`, false); !slices.Equal(got, []string{"explorer.exe", `/select,C:\work\proj\main.go`}) {
		t.Fatalf("windows file = %v", got)
	}
	if got := revealArgv("darwin", stubLook(), "/tmp/proj", true); !slices.Equal(got, []string{"open", "/tmp/proj"}) {
		t.Fatalf("darwin dir = %v", got)
	}
	if got := revealArgv("darwin", stubLook(), "/tmp/proj/a.go", false); !slices.Equal(got, []string{"open", "-R", "/tmp/proj/a.go"}) {
		t.Fatalf("darwin file = %v", got)
	}
	if got := revealArgv("linux", stubLook("xdg-open"), "/tmp/proj/a.go", false); !slices.Equal(got, []string{"xdg-open", "/tmp/proj"}) {
		t.Fatalf("linux file = %v", got)
	}
	if got := revealArgv("linux", stubLook("gio"), "/tmp/proj", true); !slices.Equal(got, []string{"gio", "open", "/tmp/proj"}) {
		t.Fatalf("linux gio dir = %v", got)
	}
	if got := revealArgv("linux", stubLook(), "/tmp/proj", true); got != nil {
		t.Fatalf("linux no opener = %v, want nil", got)
	}
}

func TestRevealPathMissingReturnsFalseWithoutError(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "does-not-exist")
	revealed, err := RevealPath(missing)
	if err != nil {
		t.Fatalf("RevealPath(missing) unexpected error: %v", err)
	}
	if revealed {
		t.Fatal("RevealPath(missing) = true, want false")
	}
}

func TestOpenPathArgv(t *testing.T) {
	t.Parallel()

	stubLook := func(avail ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			if slices.Contains(avail, name) {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		}
	}

	if got := openPathArgv("windows", stubLook(), `C:\work\proj`, ""); !slices.Equal(got, []string{"explorer.exe", `C:\work\proj`}) {
		t.Fatalf("windows default = %v", got)
	}
	if got := openPathArgv("windows", stubLook(), `C:\work\proj`, "code"); !slices.Equal(got, []string{"code", `C:\work\proj`}) {
		t.Fatalf("windows app = %v", got)
	}
	if got := openPathArgv("darwin", stubLook(), "/tmp/proj", "Visual Studio Code"); !slices.Equal(got, []string{"open", "-a", "Visual Studio Code", "/tmp/proj"}) {
		t.Fatalf("darwin app = %v", got)
	}
	if got := openPathArgv("linux", stubLook("xdg-open"), "/tmp/proj", ""); !slices.Equal(got, []string{"xdg-open", "/tmp/proj"}) {
		t.Fatalf("linux default = %v", got)
	}
}
