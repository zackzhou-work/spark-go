package monitor

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	// After a file event, wait this long to fold a burst of writes into one scan
	debounce    = 300 * time.Millisecond
	maxDebounce = time.Second
	// Changes like a process exiting or a pending tool timing out produce no file event,
	// so a timer catches them
	fallbackWatching = 5 * time.Second
	fallbackPolling  = 2 * time.Second
)

type watchRoot struct {
	dir     string
	source  sourceMask
	shallow bool
}

// Watch follows the session, transcript and hook directories in the background and rescans
// only the sources whose files changed, handing results to publish. Returning false stops it.
func Watch(s *Scanner, publish func([]ProjectGroup) bool) {
	go func() {
		events, closeWatcher := watchSources(s)
		defer closeWatcher()
		fallback := fallbackPolling
		if events != nil {
			fallback = fallbackWatching
		}

		dirty := sourceAll
		for {
			if !publish(s.scanSources(dirty, time.Now())) {
				return
			}
			select {
			case mask, ok := <-events:
				if ok {
					dirty = drainSources(mask, events)
				} else {
					events = nil
					fallback = fallbackPolling
					dirty = sourceAll
				}
			case <-time.After(fallback):
				dirty = sourceAll
			}
		}
	}()
}

// Wait for a quiet period, but keep scanning during a continuous stream of events
func drain(events <-chan struct{}) {
	quiet := time.NewTimer(debounce)
	defer quiet.Stop()
	limit := time.NewTimer(maxDebounce)
	defer limit.Stop()
	for {
		select {
		case _, ok := <-events:
			if !ok {
				return
			}
			if !quiet.Stop() {
				select {
				case <-quiet.C:
				default:
				}
			}
			quiet.Reset(debounce)
		case <-quiet.C:
			return
		case <-limit.C:
			return
		}
	}
}

func drainSources(initial sourceMask, events <-chan sourceMask) sourceMask {
	dirty := initial
	quiet := time.NewTimer(debounce)
	defer quiet.Stop()
	limit := time.NewTimer(maxDebounce)
	defer limit.Stop()
	for {
		select {
		case mask, ok := <-events:
			if !ok {
				return dirty | sourceAll
			}
			dirty |= mask
			if !quiet.Stop() {
				select {
				case <-quiet.C:
				default:
				}
			}
			quiet.Reset(debounce)
		case <-quiet.C:
			return dirty
		case <-limit.C:
			return dirty
		}
	}
}

func (s *Scanner) watchRoots() []watchRoot {
	_ = os.MkdirAll(s.HooksDir, 0o755)
	var roots []watchRoot
	for _, d := range []string{s.SessionsDir, s.ProjectsRoot, s.HooksDir} {
		if d != "" {
			roots = append(roots, watchRoot{dir: d, source: sourceClaude})
		}
	}
	for _, d := range s.codexWatchDirs() {
		roots = append(roots, watchRoot{dir: d, source: sourceCodex})
	}
	for _, d := range s.cursorWatchDirs() {
		roots = append(roots, watchRoot{dir: d, source: sourceCursor})
	}
	for _, d := range s.antigravityShallowWatchDirs() {
		roots = append(roots, watchRoot{dir: d, source: sourceAntigravity, shallow: true})
	}
	return roots
}

func watchSources(s *Scanner) (<-chan sourceMask, func()) {
	return watchSourceRoots(s.watchRoots(), s.CursorDB+"-shm")
}

// fsnotify uses kqueue on macOS, which can't watch recursively, so every subdirectory under
// recursiveRoots is added individually and newly created ones are picked up too. shallowRoots
// are added non-recursively so large media trees (such as Antigravity's browser recordings) do
// not exhaust file descriptors. With nothing watched it returns a nil channel and the caller
// falls back to polling
func watchRecursive(roots []string, ignoredPath string) (<-chan struct{}, func()) {
	return watchDirectories(roots, nil, ignoredPath)
}

func watchDirectories(recursiveRoots, shallowRoots []string, ignoredPath string) (<-chan struct{}, func()) {
	var roots []watchRoot
	for _, d := range recursiveRoots {
		roots = append(roots, watchRoot{dir: d, source: sourceAll})
	}
	for _, d := range shallowRoots {
		roots = append(roots, watchRoot{dir: d, source: sourceAll, shallow: true})
	}
	srcEvents, closeFn := watchSourceRoots(roots, ignoredPath)
	if srcEvents == nil {
		return nil, closeFn
	}
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		for range srcEvents {
			select {
			case out <- struct{}{}:
			default:
			}
		}
	}()
	return out, closeFn
}

func watchSourceRoots(roots []watchRoot, ignoredPath string) (<-chan sourceMask, func()) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, func() {}
	}
	watching := false
	dirSources := map[string]sourceMask{}
	shallowSet := map[string]struct{}{}

	addDir := func(dir string, src sourceMask) {
		clean := filepath.Clean(dir)
		if w.Add(clean) == nil {
			watching = true
			dirSources[clean] |= src
		}
	}
	addTree := func(root string, src sourceMask) {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				addDir(path, src)
			}
			return nil
		})
	}
	for _, r := range roots {
		if r.dir == "" {
			continue
		}
		if r.shallow {
			clean := filepath.Clean(r.dir)
			addDir(clean, r.source)
			shallowSet[clean] = struct{}{}
		} else {
			addTree(r.dir, r.source)
		}
	}
	if !watching {
		w.Close()
		return nil, func() {}
	}

	ignoredPath = filepath.Clean(ignoredPath)
	out := make(chan sourceMask, 1)

	emit := func(mask sourceMask) {
		if mask == 0 {
			mask = sourceAll
		}
		for {
			select {
			case out <- mask:
				return
			default:
				select {
				case prev := <-out:
					mask |= prev
				default:
				}
			}
		}
	}

	sourceForPath := func(cleanName string) sourceMask {
		if m, ok := dirSources[cleanName]; ok {
			return m
		}
		if m, ok := dirSources[filepath.Dir(cleanName)]; ok {
			return m
		}
		return sourceAll
	}

	go func() {
		defer close(out)
		for {
			select {
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				cleanName := filepath.Clean(ev.Name)
				// SQLite readers update the shared-memory file without changing the data
				if cleanName == ignoredPath || strings.HasSuffix(cleanName, "-shm") {
					continue
				}
				src := sourceForPath(cleanName)
				if ev.Has(fsnotify.Create) {
					if _, shallow := shallowSet[filepath.Dir(cleanName)]; !shallow {
						addTree(cleanName, src)
					}
				}
				emit(src)
			case _, ok := <-w.Errors:
				if !ok {
					return
				}
			}
		}
	}()
	return out, func() { w.Close() }
}
