package contractimpl

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"auth/api/contract"
)

type watchedPath struct{ directory, path string }

type watchLease struct {
	info    fs.FileInfo
	expires time.Time
}

type dirWatchLease struct {
	absDir    string
	expires   time.Time
	useNotify bool
	entries   map[string]bool // fallback snapshot: entry name -> isDir
}

type fileWatches struct {
	mu        sync.Mutex
	leases    map[watchedPath]watchLease
	dirLeases map[watchedPath]dirWatchLease
	running   bool
	fsWatcher *fsnotify.Watcher
}

func readDirSnapshot(absDir string) map[string]bool {
	entries, err := os.ReadDir(absDir)
	if err != nil {
		return nil
	}
	snap := make(map[string]bool, len(entries))
	for _, e := range entries {
		if e.Name() == ".git" {
			continue
		}
		snap[e.Name()] = e.IsDir()
	}
	return snap
}

func (d Deps) setWatch(directory, path string, enable bool) error {
	directory, err := d.resolve(directory)
	if err != nil {
		return err
	}
	trimmed := filepath.Clean(path)
	if path == "" || trimmed == "." {
		trimmed = "."
	} else if !filepath.IsLocal(trimmed) {
		return humaBadRequest("invalid watch path")
	}
	key := watchedPath{filepath.Clean(directory), trimmed}
	w := d.Runs.watches
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.leases == nil {
		w.leases = make(map[watchedPath]watchLease)
	}
	if w.dirLeases == nil {
		w.dirLeases = make(map[watchedPath]dirWatchLease)
	}
	if !enable {
		delete(w.leases, key)
		if dl, ok := w.dirLeases[key]; ok {
			delete(w.dirLeases, key)
			w.maybeRemoveNotifyLocked(dl.absDir)
		}
		return nil
	}
	root, err := d.fileRoot(key.directory)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(trimmed)
	if err != nil {
		return fsError(trimmed, err)
	}
	if info.IsDir() {
		if _, exists := w.dirLeases[key]; !exists && len(w.dirLeases) >= 256 {
			return humaBadRequest("too many watched directories")
		}
		absDir := key.directory
		if trimmed != "." {
			absDir = filepath.Join(key.directory, trimmed)
		}
		absDir = filepath.Clean(absDir)
		useNotify := d.addNotifyDirLocked(w, absDir)
		lease := dirWatchLease{
			absDir:    absDir,
			expires:   time.Now().Add(24 * time.Hour),
			useNotify: useNotify,
		}
		if !useNotify {
			lease.entries = readDirSnapshot(absDir)
			if !w.running {
				w.running = true
				go d.pollWatches()
			}
		}
		w.dirLeases[key] = lease
		return nil
	}
	if !info.Mode().IsRegular() {
		return humaBadRequest("watch path is not a file or directory")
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

func (d Deps) addNotifyDirLocked(w *fileWatches, absDir string) bool {
	if w.fsWatcher == nil {
		watcher, err := fsnotify.NewWatcher()
		if err != nil {
			return false
		}
		w.fsWatcher = watcher
		go d.runDirWatcher(watcher)
	}
	return w.fsWatcher.Add(absDir) == nil
}

func (w *fileWatches) maybeRemoveNotifyLocked(absDir string) {
	if w.fsWatcher == nil {
		return
	}
	for _, dl := range w.dirLeases {
		if dl.useNotify && dl.absDir == absDir {
			return
		}
	}
	_ = w.fsWatcher.Remove(absDir)
	hasNotify := false
	for _, dl := range w.dirLeases {
		if dl.useNotify {
			hasNotify = true
			break
		}
	}
	if !hasNotify {
		_ = w.fsWatcher.Close()
		w.fsWatcher = nil
	}
}

func (d Deps) runDirWatcher(watcher *fsnotify.Watcher) {
	w := d.Runs.watches
	var done <-chan struct{}
	if d.Lifetime != nil {
		done = d.Lifetime.Done()
	}
	type pendingKey struct {
		dir  string
		file string
	}
	pending := make(map[pendingKey]string)
	flushTimer := time.NewTimer(time.Hour)
	if !flushTimer.Stop() {
		select {
		case <-flushTimer.C:
		default:
		}
	}
	defer flushTimer.Stop()
	flushScheduled := false

	sweepTicker := time.NewTicker(30 * time.Second)
	defer sweepTicker.Stop()

	flush := func() {
		flushScheduled = false
		if len(pending) == 0 {
			return
		}
		for k, action := range pending {
			contract.PublishLocatedEvent("filesystem.changed", k.dir, map[string]any{
				"file":  k.file,
				"event": action,
			})
		}
		clear(pending)
	}

	cleanup := func() {
		w.mu.Lock()
		if w.fsWatcher == watcher {
			w.fsWatcher = nil
		}
		w.mu.Unlock()
		_ = watcher.Close()
	}
	defer cleanup()

	for {
		select {
		case <-done:
			return
		case <-flushTimer.C:
			flush()
		case <-sweepTicker.C:
			now := time.Now()
			w.mu.Lock()
			expiredDirs := make([]string, 0)
			for key, dl := range w.dirLeases {
				if dl.useNotify && !now.Before(dl.expires) {
					delete(w.dirLeases, key)
					expiredDirs = append(expiredDirs, dl.absDir)
				}
			}
			for _, absDir := range expiredDirs {
				w.maybeRemoveNotifyLocked(absDir)
			}
			active := w.fsWatcher == watcher
			w.mu.Unlock()
			if !active {
				flush()
				return
			}
		case ev, ok := <-watcher.Events:
			if !ok {
				flush()
				return
			}
			base := filepath.Base(ev.Name)
			if base == ".git" || base == "" || base == "." {
				continue
			}
			var action string
			switch {
			case ev.Has(fsnotify.Create):
				action = "add"
			case ev.Has(fsnotify.Remove), ev.Has(fsnotify.Rename):
				action = "unlink"
			default:
				continue
			}
			parent := filepath.Clean(filepath.Dir(ev.Name))
			w.mu.Lock()
			var matchedDirs []string
			for key, dl := range w.dirLeases {
				if dl.useNotify && dl.absDir == parent {
					matchedDirs = append(matchedDirs, key.directory)
				}
			}
			w.mu.Unlock()
			if len(matchedDirs) == 0 {
				continue
			}
			for _, wsDir := range matchedDirs {
				pending[pendingKey{dir: wsDir, file: filepath.Clean(ev.Name)}] = action
			}
			if !flushScheduled {
				flushScheduled = true
				flushTimer.Reset(80 * time.Millisecond)
			}
		case _, ok := <-watcher.Errors:
			if !ok {
				flush()
				return
			}
		}
	}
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
	type dirPollCheck struct {
		key   watchedPath
		lease dirWatchLease
	}
	type watchUpdate struct {
		key     watchedPath
		remove  bool
		changed bool
		info    fs.FileInfo
		action  string
	}
	type pendingEvent struct {
		dir    string
		file   string
		action string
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
		dirChecks := make([]dirPollCheck, 0)
		for key, dl := range w.dirLeases {
			if dl.useNotify {
				continue
			}
			if !now.Before(dl.expires) {
				delete(w.dirLeases, key)
				continue
			}
			dirChecks = append(dirChecks, dirPollCheck{key: key, lease: dl})
		}
		if len(checks) == 0 && len(dirChecks) == 0 {
			w.running = false
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()

		// Skip disk polling when no SSE client is connected to receive events;
		// once a client subscribes, the next tick detects any accumulated changes.
		if contract.SubscriberCount() == 0 {
			continue
		}

		// Group watched files by workspace directory so each tick validates and
		// opens at most one os.Root per directory instead of one per file.
		checksByDir := make(map[string][]watchCheck)
		for _, item := range checks {
			checksByDir[item.key.directory] = append(checksByDir[item.key.directory], item)
		}

		updates := make([]watchUpdate, 0, len(checks))
		for dir, items := range checksByDir {
			root, err := d.fileRoot(dir)
			if err != nil {
				for _, item := range items {
					updates = append(updates, watchUpdate{key: item.key, remove: true})
				}
				continue
			}
			for _, item := range items {
				info, statErr := root.Stat(item.key.path)
				action := "change"
				if statErr != nil {
					if !errors.Is(statErr, os.ErrNotExist) {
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
			_ = root.Close()
		}

		var events []pendingEvent
		type dirUpdate struct {
			key     watchedPath
			entries map[string]bool
		}
		var dirUpdates []dirUpdate
		for _, dc := range dirChecks {
			nextSnap := readDirSnapshot(dc.lease.absDir)
			if nextSnap == nil {
				continue
			}
			changed := false
			for name := range nextSnap {
				if _, existed := dc.lease.entries[name]; !existed {
					changed = true
					events = append(events, pendingEvent{
						dir:    dc.key.directory,
						file:   filepath.Join(dc.lease.absDir, name),
						action: "add",
					})
				}
			}
			for name := range dc.lease.entries {
				if _, exists := nextSnap[name]; !exists {
					changed = true
					events = append(events, pendingEvent{
						dir:    dc.key.directory,
						file:   filepath.Join(dc.lease.absDir, name),
						action: "unlink",
					})
				}
			}
			if changed {
				dirUpdates = append(dirUpdates, dirUpdate{key: dc.key, entries: nextSnap})
			}
		}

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
		for _, du := range dirUpdates {
			if cur, ok := w.dirLeases[du.key]; ok && !cur.useNotify {
				cur.entries = du.entries
				w.dirLeases[du.key] = cur
			}
		}
		hasPolledDirs := false
		for _, dl := range w.dirLeases {
			if !dl.useNotify {
				hasPolledDirs = true
				break
			}
		}
		if len(w.leases) == 0 && !hasPolledDirs {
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

func publishToolFilesystemChange(dir, toolName string, rawArgs json.RawMessage) {
	if strings.TrimSpace(dir) == "" || len(rawArgs) == 0 {
		return
	}
	name := strings.ToLower(strings.TrimSpace(toolName))
	var action string
	switch name {
	case "write", "write_file", "create_file", "edit", "edit_file", "apply_patch", "patch", "mkdir", "canvas_create", "canvas_write":
		action = "add"
	case "delete", "delete_file", "remove", "remove_file", "rm":
		action = "unlink"
	case "move", "rename":
		action = "add"
	default:
		return
	}
	var fields map[string]any
	if err := json.Unmarshal(rawArgs, &fields); err != nil {
		return
	}
	for _, key := range []string{"path", "file_path", "filePath", "file", "target", "destination", "to", "from", "source"} {
		raw, ok := fields[key].(string)
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		target := filepath.Clean(filepath.FromSlash(strings.TrimSpace(raw)))
		if !filepath.IsAbs(target) {
			target = filepath.Join(dir, target)
		}
		evAction := action
		if key == "from" || key == "source" {
			evAction = "unlink"
		}
		contract.PublishLocatedEvent("filesystem.changed", filepath.Clean(dir), map[string]any{
			"file":  target,
			"event": evAction,
		})
	}
}
