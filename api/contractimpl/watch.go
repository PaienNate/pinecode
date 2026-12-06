package contractimpl

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"auth/api/contract"
)

type watchedPath struct{ directory, path string }
type watchLease struct {
	info    fs.FileInfo
	expires time.Time
}
type fileWatches struct {
	mu      sync.Mutex
	leases  map[watchedPath]watchLease
	running bool
}

func (d Deps) setWatch(directory, path string, enable bool) error {
	directory, err := d.resolve(directory)
	if err != nil {
		return err
	}
	path = filepath.Clean(path)
	if path == "." || !filepath.IsLocal(path) {
		return humaBadRequest("invalid watch path")
	}
	key := watchedPath{filepath.Clean(directory), path}
	w := d.Runs.watches
	w.mu.Lock()
	defer w.mu.Unlock()
	if !enable {
		delete(w.leases, key)
		return nil
	}
	root, err := d.fileRoot(key.directory)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(path)
	if err != nil {
		return fsError(path, err)
	}
	if !info.Mode().IsRegular() {
		return humaBadRequest("watch path is not a file")
	}
	if _, exists := w.leases[key]; !exists && len(w.leases) >= 512 {
		return humaBadRequest("too many watched files")
	}
	w.leases[key] = watchLease{info, time.Now().Add(24 * time.Hour)}
	if !w.running {
		w.running = true
		go d.pollWatches()
	}
	return nil
}

func (d Deps) pollWatches() {
	w := d.Runs.watches
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for now := range ticker.C {
		w.mu.Lock()
		for key, lease := range w.leases {
			if !now.Before(lease.expires) {
				delete(w.leases, key)
				continue
			}
			root, err := d.fileRoot(key.directory)
			if err != nil {
				delete(w.leases, key)
				continue
			}
			info, err := root.Stat(key.path)
			root.Close()
			action := "change"
			if err != nil {
				if !errors.Is(err, os.ErrNotExist) {
					delete(w.leases, key)
					continue
				}
				if lease.info == nil {
					continue
				}
				info = nil
				action = "unlink"
			} else if !info.Mode().IsRegular() {
				delete(w.leases, key)
				continue
			} else if lease.info == nil {
				action = "add"
			} else if os.SameFile(lease.info, info) && lease.info.ModTime().Equal(info.ModTime()) && lease.info.Size() == info.Size() {
				continue
			}
			lease.info = info
			w.leases[key] = lease
			contract.PublishLocatedEvent("filesystem.changed", key.directory, map[string]any{"file": filepath.Join(key.directory, key.path), "event": action})
		}
		if len(w.leases) == 0 {
			w.running = false
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()
	}
}
