package contractimpl

import (
	"io/fs"
	"os"
	"testing"
	"time"
)

type fakeDirInfo struct{}

func (fakeDirInfo) Name() string       { return "drive" }
func (fakeDirInfo) Size() int64        { return 0 }
func (fakeDirInfo) Mode() fs.FileMode  { return fs.ModeDir | 0755 }
func (fakeDirInfo) ModTime() time.Time { return time.Time{} }
func (fakeDirInfo) IsDir() bool        { return true }
func (fakeDirInfo) Sys() any           { return nil }

func TestPersonalQuickRootsWindowsDrives(t *testing.T) {
	existing := map[string]bool{
		`C:\`: true,
		`D:\`: true,
		`E:\`: true,
		`F:\`: true,
	}
	roots := personalQuickRoots("windows", `C:\Users\pinenut`, func(path string) (os.FileInfo, error) {
		if existing[path] {
			return fakeDirInfo{}, nil
		}
		return nil, os.ErrNotExist
	})
	if len(roots) != 5 {
		t.Fatalf("got %d roots, want 5 (home + C/D/E/F): %+v", len(roots), roots)
	}
	if roots[1].Label != "C:" || roots[2].Label != "D:" || roots[3].Label != "E:" || roots[4].Label != "F:" {
		t.Fatalf("unexpected drive roots: %+v", roots[1:])
	}
}

func TestPersonalParentDir(t *testing.T) {
	cases := [][2]string{
		{"/home/pinenut", "/home"},
		{"/home", "/"},
		{"/", ""},
		{"C:/Users/pinenut", "C:/Users"},
		{"C:/Users", "C:/"},
		{"C:/", ""},
		{"docs/sub", "docs"},
		{"docs", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := personalParentDir(tc[0]); got != tc[1] {
			t.Errorf("personalParentDir(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}
