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
	var done <-chan struct{}
	if d.Lifetime != nil {
		done = d.Lifetime.Done()
	}
	type watchCheck struct {
		key   watchedPath
		lease watchLease
	}
	type watchUpdate struct {
		key     watchedPath
		remove  bool
		changed bool
		info    fs.FileInfo
		action  string
	}
	for {
		var now time.Time
		select {
		case <-done:
			w.mu.Lock()
			w.running = false
			w.mu.Unlock()
			return
		case now = <-ticker.C:
		}

		w.mu.Lock()
		checks := make([]watchCheck, 0, len(w.leases))
		for key, lease := range w.leases {
			if !now.Before(lease.expires) {
				delete(w.leases, key)
				continue
			}
			checks = append(checks, watchCheck{key: key, lease: lease})
		}
		if len(w.leases) == 0 {
			w.running = false
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()

		updates := make([]watchUpdate, 0, len(checks))
		for _, item := range checks {
			root, err := d.fileRoot(item.key.directory)
			if err != nil {
				updates = append(updates, watchUpdate{key: item.key, remove: true})
				continue
			}
			info, err := root.Stat(item.key.path)
			_ = root.Close()
			action := "change"
			if err != nil {
				if !errors.Is(err, os.ErrNotExist) {
					updates = append(updates, watchUpdate{key: item.key, remove: true})
					continue
				}
				if item.lease.info == nil {
					continue
				}
				info = nil
				action = "unlink"
			} else if !info.Mode().IsRegular() {
				updates = append(updates, watchUpdate{key: item.key, remove: true})
				continue
			} else if item.lease.info == nil {
				action = "add"
			} else if os.SameFile(item.lease.info, info) && item.lease.info.ModTime().Equal(info.ModTime()) && item.lease.info.Size() == info.Size() {
				continue
			}
			updates = append(updates, watchUpdate{key: item.key, changed: true, info: info, action: action})
		}

		type pendingEvent struct {
			dir    string
			file   string
			action string
		}
		var events []pendingEvent
		w.mu.Lock()
		for _, u := range updates {
			current, ok := w.leases[u.key]
			if !ok {
				continue
			}
			if u.remove {
				delete(w.leases, u.key)
				continue
			}
			if u.changed {
				current.info = u.info
				w.leases[u.key] = current
				events = append(events, pendingEvent{
					dir:    u.key.directory,
					file:   filepath.Join(u.key.directory, u.key.path),
					action: u.action,
				})
			}
		}
		if len(w.leases) == 0 {
			w.running = false
			w.mu.Unlock()
			for _, ev := range events {
				contract.PublishLocatedEvent("filesystem.changed", ev.dir, map[string]any{"file": ev.file, "event": ev.action})
			}
			return
		}
		w.mu.Unlock()

		for _, ev := range events {
			contract.PublishLocatedEvent("filesystem.changed", ev.dir, map[string]any{"file": ev.file, "event": ev.action})
		}
	}
}
