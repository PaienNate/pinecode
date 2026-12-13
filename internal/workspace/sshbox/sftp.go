package sshbox

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/pkg/sftp"
)

const (
	defaultReadFileMaxBytes = 2 * 1024 * 1024 // 2 MiB
)

// ListDir lists one remote directory via SFTP, resolving empty/"~" paths to the
// user's home directory and attaching Unix mode strings (-rw-rw-r--), owner,
// and group names resolved from /etc/passwd and /etc/group.
func (m *Manager) ListDir(ctx context.Context, hostID, remotePath string) (DirListing, error) {
	pc, _, err := m.acquireConn(ctx, hostID)
	if err != nil {
		return DirListing{}, err
	}
	cli, err := pc.getSFTP()
	if err != nil {
		return DirListing{}, fmt.Errorf("open sftp subsystem: %w", err)
	}
	home, err := cli.Getwd()
	if err != nil || strings.TrimSpace(home) == "" {
		home = "/"
	}

	target := strings.TrimSpace(remotePath)
	switch {
	case target == "" || target == "~":
		target = home
	case strings.HasPrefix(target, "~/"):
		target = path.Join(home, strings.TrimPrefix(target, "~/"))
	default:
		target = path.Clean(target)
	}

	infos, err := cli.ReadDir(target)
	if err != nil {
		return DirListing{}, fmt.Errorf("sftp readdir %s: %w", target, err)
	}

	uidMap, gidMap := pc.loadIDMaps(cli)

	entries := make([]FileEntry, 0, len(infos))
	for _, info := range infos {
		name := info.Name()
		fullPath := path.Join(target, name)
		mode := info.Mode()
		isSymlink := mode&fs.ModeSymlink != 0
		isDir := info.IsDir()
		if isSymlink {
			// Check symlink target so directory symlinks are navigable in the UI.
			if targetInfo, statErr := cli.Stat(fullPath); statErr == nil && targetInfo.IsDir() {
				isDir = true
			}
		}

		var uid, gid uint32
		if stat, ok := info.Sys().(*sftp.FileStat); ok && stat != nil {
			uid = stat.UID
			gid = stat.GID
		}
		owner := strconv.FormatUint(uint64(uid), 10)
		if resolved, ok := uidMap[uid]; ok && resolved != "" {
			owner = resolved
		}
		group := strconv.FormatUint(uint64(gid), 10)
		if resolved, ok := gidMap[gid]; ok && resolved != "" {
			group = resolved
		}

		entries = append(entries, FileEntry{
			Name:        name,
			Path:        fullPath,
			IsDir:       isDir,
			IsSymlink:   isSymlink,
			Size:        info.Size(),
			ModTime:     info.ModTime().UnixMilli(),
			Mode:        formatUnixMode(mode, isDir, isSymlink),
			Permissions: uint32(mode.Perm()),
			Owner:       owner,
			Group:       group,
			UID:         uid,
			GID:         gid,
		})
	}

	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	parent := ""
	if target != "/" {
		parent = path.Dir(target)
	}

	pc.touch()
	return DirListing{
		Path:    target,
		Parent:  parent,
		Home:    home,
		Entries: entries,
	}, nil
}

// ReadFile reads up to maxBytes of a remote file via SFTP.
func (m *Manager) ReadFile(ctx context.Context, hostID, remotePath string, maxBytes int64) ([]byte, bool, error) {
	remotePath = strings.TrimSpace(remotePath)
	if remotePath == "" {
		return nil, false, fmt.Errorf("%w: remote path is required", ErrInvalidInput)
	}
	if maxBytes <= 0 {
		maxBytes = defaultReadFileMaxBytes
	}
	pc, _, err := m.acquireConn(ctx, hostID)
	if err != nil {
		return nil, false, err
	}
	cli, err := pc.getSFTP()
	if err != nil {
		return nil, false, err
	}
	f, err := cli.Open(remotePath)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()

	var buf bytes.Buffer
	_, truncated, err := copyLimited(&buf, f, maxBytes)
	if err != nil {
		return nil, false, err
	}
	pc.touch()
	data := buf.Bytes()
	if truncated && int64(len(data)) > maxBytes {
		data = data[:maxBytes]
	}
	return data, truncated, nil
}

// WriteFile streams reader contents directly into a remote path over SFTP.
func (m *Manager) WriteFile(ctx context.Context, hostID, remotePath string, r io.Reader) (int64, error) {
	remotePath = strings.TrimSpace(remotePath)
	if remotePath == "" {
		return 0, fmt.Errorf("%w: remote path is required", ErrInvalidInput)
	}
	pc, _, err := m.acquireConn(ctx, hostID)
	if err != nil {
		return 0, err
	}
	cli, err := pc.getSFTP()
	if err != nil {
		return 0, err
	}
	f, err := cli.Create(remotePath)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(f, r)
	closeErr := f.Close()
	pc.touch()
	if copyErr != nil {
		return n, copyErr
	}
	if closeErr != nil {
		return n, closeErr
	}
	return n, nil
}

// OpenDownload opens a remote file for streaming HTTP download. The caller must
// close the returned io.ReadCloser.
func (m *Manager) OpenDownload(ctx context.Context, hostID, remotePath string) (io.ReadCloser, string, int64, error) {
	remotePath = strings.TrimSpace(remotePath)
	if remotePath == "" {
		return nil, "", 0, fmt.Errorf("%w: remote path is required", ErrInvalidInput)
	}
	pc, _, err := m.acquireConn(ctx, hostID)
	if err != nil {
		return nil, "", 0, err
	}
	cli, err := pc.getSFTP()
	if err != nil {
		return nil, "", 0, err
	}
	f, err := cli.Open(remotePath)
	if err != nil {
		return nil, "", 0, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, "", 0, err
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, "", 0, fmt.Errorf("%w: cannot download directory %s", ErrInvalidInput, remotePath)
	}
	pc.touch()
	return f, path.Base(remotePath), info.Size(), nil
}

// Mkdir creates a remote directory (including parents) via SFTP.
func (m *Manager) Mkdir(ctx context.Context, hostID, remotePath string) error {
	remotePath = strings.TrimSpace(remotePath)
	if remotePath == "" {
		return fmt.Errorf("%w: remote path is required", ErrInvalidInput)
	}
	pc, _, err := m.acquireConn(ctx, hostID)
	if err != nil {
		return err
	}
	cli, err := pc.getSFTP()
	if err != nil {
		return err
	}
	pc.touch()
	return cli.MkdirAll(remotePath)
}

// Rename moves or renames a remote file or directory via SFTP.
func (m *Manager) Rename(ctx context.Context, hostID, oldPath, newPath string) error {
	oldPath = strings.TrimSpace(oldPath)
	newPath = strings.TrimSpace(newPath)
	if oldPath == "" || newPath == "" {
		return fmt.Errorf("%w: oldPath and newPath are required", ErrInvalidInput)
	}
	pc, _, err := m.acquireConn(ctx, hostID)
	if err != nil {
		return err
	}
	cli, err := pc.getSFTP()
	if err != nil {
		return err
	}
	pc.touch()
	return cli.Rename(oldPath, newPath)
}

// Remove deletes a remote file or directory (recursively for non-empty dirs).
func (m *Manager) Remove(ctx context.Context, hostID, remotePath string) error {
	remotePath = strings.TrimSpace(remotePath)
	if remotePath == "" || remotePath == "/" {
		return fmt.Errorf("%w: refusing to remove empty or root path", ErrInvalidInput)
	}
	pc, _, err := m.acquireConn(ctx, hostID)
	if err != nil {
		return err
	}
	cli, err := pc.getSFTP()
	if err != nil {
		return err
	}
	info, err := cli.Lstat(remotePath)
	if err != nil {
		return err
	}
	pc.touch()
	if info.IsDir() && info.Mode()&fs.ModeSymlink == 0 {
		return cli.RemoveAll(remotePath)
	}
	return cli.Remove(remotePath)
}

// formatUnixMode produces the classic 10-character ls -l / MobaXterm permission
// string such as "-rw-rw-r--", "drwxr-xr-x", or "lrwxrwxrwx".
func formatUnixMode(mode fs.FileMode, isDir, isSymlink bool) string {
	var b [10]byte
	switch {
	case isSymlink:
		b[0] = 'l'
	case isDir:
		b[0] = 'd'
	case mode&fs.ModeNamedPipe != 0:
		b[0] = 'p'
	case mode&fs.ModeSocket != 0:
		b[0] = 's'
	case mode&fs.ModeCharDevice != 0:
		b[0] = 'c'
	case mode&fs.ModeDevice != 0:
		b[0] = 'b'
	default:
		b[0] = '-'
	}
	const rwx = "rwxrwxrwx"
	perm := mode.Perm()
	for i := range 9 {
		if perm&(1<<uint(8-i)) != 0 {
			b[1+i] = rwx[i]
		} else {
			b[1+i] = '-'
		}
	}
	if mode&fs.ModeSetuid != 0 {
		if b[3] == 'x' {
			b[3] = 's'
		} else {
			b[3] = 'S'
		}
	}
	if mode&fs.ModeSetgid != 0 {
		if b[6] == 'x' {
			b[6] = 's'
		} else {
			b[6] = 'S'
		}
	}
	if mode&fs.ModeSticky != 0 {
		if b[9] == 'x' {
			b[9] = 't'
		} else {
			b[9] = 'T'
		}
	}
	return string(b[:])
}

func (p *pooledConn) loadIDMaps(cli *sftp.Client) (map[uint32]string, map[uint32]string) {
	p.mu.Lock()
	if p.idLoaded {
		u, g := p.uidMap, p.gidMap
		p.mu.Unlock()
		return u, g
	}
	p.mu.Unlock()

	uidMap := parsePasswdStyle(readSmallSFTP(cli, "/etc/passwd", 256*1024))
	gidMap := parsePasswdStyle(readSmallSFTP(cli, "/etc/group", 256*1024))

	p.mu.Lock()
	p.uidMap = uidMap
	p.gidMap = gidMap
	p.idLoaded = true
	p.mu.Unlock()
	return uidMap, gidMap
}

func readSmallSFTP(cli *sftp.Client, filePath string, limit int64) string {
	f, err := cli.Open(filePath)
	if err != nil {
		return ""
	}
	defer f.Close()
	var buf bytes.Buffer
	_, _, _ = copyLimited(&buf, f, limit)
	return buf.String()
}

// parsePasswdStyle parses /etc/passwd or /etc/group lines (`name:x:id:...`)
// into an id -> name map.
func parsePasswdStyle(content string) map[uint32]string {
	out := make(map[uint32]string)
	if content == "" {
		return out
	}
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) < 3 {
			continue
		}
		id, err := strconv.ParseUint(strings.TrimSpace(parts[2]), 10, 32)
		if err != nil {
			continue
		}
		name := strings.TrimSpace(parts[0])
		if name != "" {
			out[uint32(id)] = name
		}
	}
	return out
}
