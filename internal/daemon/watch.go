// Package daemon — watch.go runs a filesystem watcher that triggers
// site.Reload(name) whenever a metadata.yml is rewritten. Reloads are
// debounced per-site so editor save patterns (rename + chmod + write) do
// not produce multiple back-to-back reloads.
package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/stubbedev/fsd"

	"github.com/stubbedev/srv/internal/constants"
	"github.com/stubbedev/srv/internal/site"
)

// watchDebounce is the quiet period after the last metadata.yml event
// before a reload fires for that site. Editors typically write through
// 2–5 syscalls; 300ms is enough to coalesce them without delaying the
// user perceptibly.
const watchDebounce = 300 * time.Millisecond

// watchState holds the per-site debounce timer table guarded by mu.
type watchState struct {
	mu     sync.Mutex
	timers map[string]*time.Timer
	// reloadMu serialises Reload(name) calls for a given site so two close
	// edits cannot race against each other inside Reload.
	reloadMu sync.Map // map[string]*sync.Mutex
	count    int      // sites known to be watched (informational)
}

// startMetadataWatcher launches a goroutine that watches the sites directory
// for metadata.yml writes and dispatches site.Reload for each change. Returns
// the underlying watcher so the caller can close it on shutdown.
func (d *Daemon) startMetadataWatcher() (*fsd.Watcher, error) {
	// The base-dir stat keeps a missing sites directory a startup error, while
	// the two patterns cover site directories (created/removed) and metadata.yml
	// one level below them. fsd recurses as new directories appear, so site
	// additions and removals need no dynamic watch management.
	w, err := fsd.New(
		fsd.WithBaseDir(d.cfg.SitesDir),
		fsd.WithPaths("*", "**/"+constants.MetadataFile),
	)
	if err != nil {
		return nil, err
	}

	state := &watchState{timers: make(map[string]*time.Timer)}
	if err := state.addExistingSites(d.cfg.SitesDir); err != nil {
		d.log("Warning: failed to seed metadata watcher: %v", err)
	}
	d.log("Metadata watcher started (watching %d site dirs)", state.count)
	d.watching.Store(true)

	d.background.Go(func() {
		defer func() { _ = w.Close() }()
		d.watchLoop(state, w.Events(), w.Errors())
	})
	return w, nil
}

// addExistingSites counts each existing site config dir so the watcher's log
// and forgetSite bookkeeping reflect the starting set. New sites added later
// are counted when their Create event lands under SitesDir.
func (s *watchState) addExistingSites(sitesDir string) error {
	names, err := siteDirNames(sitesDir)
	if err != nil {
		return err
	}
	s.count += len(names)
	return nil
}

func siteDirNames(sitesDir string) ([]string, error) {
	entries, err := readDirSafe(sitesDir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), "_") {
			continue
		}
		names = append(names, entry.Name())
	}
	return names, nil
}

// watchLoop drains fsd events and dispatches debounced reloads.
func (d *Daemon) watchLoop(state *watchState, events <-chan fsd.Event, errs <-chan error) {
	for {
		select {
		case <-d.ctx.Done():
			// Cancel armed debounce timers: their callbacks would run a site
			// reload (and a compose up) after shutdown has unwound the daemon.
			state.stopAllTimers()
			return
		case err, ok := <-errs:
			if !ok {
				return
			}
			d.log("Watcher error: %v", err)
			if errors.Is(err, fsd.ErrOverflow) {
				d.rescanSites(state)
			}
		case event, ok := <-events:
			if !ok {
				return
			}
			d.handleWatchEvent(state, event)
		}
	}
}

func (d *Daemon) rescanSites(state *watchState) {
	names, err := siteDirNames(d.cfg.SitesDir)
	if err != nil {
		d.log("Site rescan: %v", err)
		return
	}
	live := make(map[string]bool, len(names))
	for _, name := range names {
		live[name] = true
	}
	state.mu.Lock()
	state.count = len(names)
	for name, t := range state.timers {
		if !live[name] {
			t.Stop()
			delete(state.timers, name)
		}
	}
	state.mu.Unlock()
	state.reloadMu.Range(func(key, _ any) bool {
		if name, ok := key.(string); ok && !live[name] {
			state.reloadMu.Delete(key)
		}
		return true
	})
	for _, name := range names {
		state.scheduleReload(name, watchDebounce, func() {
			d.reloadSite(state, name)
		})
	}
	d.refreshAfterMetadataChange()
}

// handleWatchEvent processes a single fsd event.
func (d *Daemon) handleWatchEvent(state *watchState, event fsd.Event) {
	// A new site directory was created under SitesDir: count it and refresh
	// derived state. fsd already watches newly created directories
	// recursively, so no Add is needed.
	if event.Kind == fsd.Create && event.IsDir && isDirectChild(d.cfg.SitesDir, event.Path) {
		if !strings.HasPrefix(filepath.Base(event.Path), "_") {
			state.mu.Lock()
			state.count++
			state.mu.Unlock()
			// A metadata.yml written before the watch above existed produced
			// no event; apply the new site to every derived table now so its
			// containers are known AND its daemon-served static host entry is
			// live — previously only the container mapping was refreshed and a
			// daemon-served site stayed unresponsive until an unrelated reload.
			if err := d.refreshContainerMapping(); err != nil {
				d.log("New site scan: %v", err)
			}
			d.refreshStaticSites()
		}
		return
	}

	// A site directory was removed: drop its per-site debounce/reload state so
	// the reloadMu map does not grow without bound as sites churn. The static
	// server's host table is refreshed too so a removed site stops being served
	// immediately.
	if event.Kind == fsd.Delete && event.IsDir && isDirectChild(d.cfg.SitesDir, event.Path) {
		if !strings.HasPrefix(filepath.Base(event.Path), "_") {
			state.forgetSite(filepath.Base(event.Path))
			d.refreshAfterMetadataChange()
		}
		return
	}

	// Only act on metadata.yml events.
	if filepath.Base(event.Path) != constants.MetadataFile {
		return
	}
	siteName := filepath.Base(filepath.Dir(event.Path))
	if siteName == "" || strings.HasPrefix(siteName, "_") {
		return
	}
	state.scheduleReload(siteName, watchDebounce, func() {
		d.reloadSite(state, siteName)
	})
}

// scheduleReload sets (or resets) a debounce timer for the named site. The
// fire callback runs once per quiet period.
func (s *watchState) scheduleReload(siteName string, delay time.Duration, fire func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.timers[siteName]; ok {
		t.Stop()
	}
	s.timers[siteName] = time.AfterFunc(delay, func() {
		s.mu.Lock()
		delete(s.timers, siteName)
		s.mu.Unlock()
		fire()
	})
}

// forgetSite drops all per-site state for a removed site: its pending debounce
// timer, the watched-count, and its reload mutex. Bounds the growth of timers
// and reloadMu as sites are added and removed over a long-lived daemon.
func (s *watchState) forgetSite(siteName string) {
	s.mu.Lock()
	if t, ok := s.timers[siteName]; ok {
		t.Stop()
		delete(s.timers, siteName)
	}
	if s.count > 0 {
		s.count--
	}
	s.mu.Unlock()
	s.reloadMu.Delete(siteName)
}

// stopAllTimers cancels every pending debounce timer. Called on daemon
// shutdown so an armed timer cannot fire a site reload (and a compose up)
// after Run has returned.
func (s *watchState) stopAllTimers() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, t := range s.timers {
		t.Stop()
		delete(s.timers, name)
	}
}

// reloadSite acquires the per-site mutex and dispatches site.Reload.
// Failures are logged but do not crash the daemon — the previously running
// site stays up.
func (d *Daemon) reloadSite(state *watchState, siteName string) {
	// A timer armed before shutdown must not run a full reload (and a
	// compose up) once Run has returned and the log file is closed.
	if d.ctx.Err() != nil {
		return
	}
	muAny, _ := state.reloadMu.LoadOrStore(siteName, &sync.Mutex{})
	mu, ok := muAny.(*sync.Mutex)
	if !ok {
		d.log("Reload %s: unexpected mutex type", siteName)
		return
	}
	mu.Lock()
	defer mu.Unlock()

	// Refresh the derived tables no matter how Reload fares: a CLI reload
	// can short-circuit on an unchanged metadata hash while the table is
	// still missing a just-added site, and a deleted site must stop being
	// served even though its Reload now errors.
	defer d.refreshAfterMetadataChange()

	res, err := site.Reload(siteName)
	if err != nil {
		d.log("Reload %s: %v", siteName, err)
		return
	}
	if res.Skipped {
		// metadata.yml content hash matched last apply → nothing changed.
		return
	}
	for _, w := range res.Warnings {
		d.log("Reload %s warning: %s", siteName, w)
	}

	// Auto-restart on label/compose changes. `docker compose up -d` is
	// idempotent: only services whose compose-derived hash actually changed
	// get recreated, so this is safe to call after every reload.
	if res.NeedsRestart {
		s, err := site.Require(siteName)
		if err != nil {
			d.log("Reload %s: container restart skipped: %v", siteName, err)
			return
		}
		if err := new(site.Runner).Apply(s); err != nil {
			d.log("Reload %s: docker compose up failed: %v", siteName, err)
			return
		}
		d.log("Reload %s: artifacts regenerated and applied via compose up", siteName)
	} else {
		d.log("Reload %s: routing refreshed", siteName)
	}
}

// isDirectChild reports whether child is exactly one level below parent.
func isDirectChild(parent, child string) bool {
	return filepath.Dir(child) == parent
}

// readDirSafe returns the directory entries, swallowing the "does not exist"
// error so the daemon can start before any sites are registered.
func readDirSafe(dir string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return entries, nil
}
