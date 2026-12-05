package test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/urdadx/nukri/internal/fs/watch"
)

const debounce = 50 * time.Millisecond

// newWatcher starts a watcher on dirs and waits until the watches are in
// place, which Watch doesn't wait for.
func newWatcher(t *testing.T, dirs ...string) *watch.Watcher {
	t.Helper()
	return newWatcherWithin(t, debounce, dirs...)
}

func newWatcherWithin(t *testing.T, debounce time.Duration, dirs ...string) *watch.Watcher {
	t.Helper()
	watcher, err := watch.New(debounce)
	if err != nil {
		t.Skipf("inotify is unavailable: %v", err)
	}
	t.Cleanup(func() { _ = watcher.Close() })
	watcher.Watch(dirs...)
	// Touch a probe in each directory until its change comes through.
	for _, dir := range dirs {
		probe := filepath.Join(dir, ".probe")
		deadline := time.Now().Add(5 * time.Second)
		for {
			if err := os.WriteFile(probe, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if change, ok := next(watcher, 200*time.Millisecond); ok && slices.Contains(change.Paths, probe) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the watch on %s never started", dir)
			}
		}
		if err := os.Remove(probe); err != nil {
			t.Fatal(err)
		}
	}
	drain(watcher, debounce)
	return watcher
}

// next returns the next change, if one arrives within wait.
func next(watcher *watch.Watcher, wait time.Duration) (watch.Change, bool) {
	select {
	case change, ok := <-watcher.Changes():
		return change, ok
	case <-time.After(wait):
		return watch.Change{}, false
	}
}

// drain discards changes until the watcher has been quiet for a while.
func drain(watcher *watch.Watcher, debounce time.Duration) {
	for {
		if _, ok := next(watcher, 4*debounce); !ok {
			return
		}
	}
}

// expectChange waits for a change naming path. Steps of one save that are
// further apart than the debounce, as on a loaded machine, come as separate
// changes, so earlier changes that don't name it are skipped.
func expectChange(t *testing.T, watcher *watch.Watcher, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		change, ok := next(watcher, time.Until(deadline))
		if !ok {
			t.Fatalf("no change reported for %s", path)
		}
		if slices.Contains(change.Paths, path) {
			return
		}
	}
}

func TestWatcherReportsAWriteInPlace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	watcher := newWatcher(t, dir)

	if err := os.WriteFile(path, []byte("new contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	expectChange(t, watcher, path)
}

// Editors save by writing a temporary file and renaming it over the original.
// The new file has a new inode, so it is matched by name in the directory.
func TestWatcherReportsARenameReplace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	watcher := newWatcher(t, dir)

	for _, contents := range []string{"first save", "second save"} {
		temporary := filepath.Join(dir, ".notes.txt.swp")
		if err := os.WriteFile(temporary, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(temporary, path); err != nil {
			t.Fatal(err)
		}
		expectChange(t, watcher, path)
		drain(watcher, debounce)
	}
}

func TestWatcherReportsCreateAndRemove(t *testing.T) {
	dir := t.TempDir()
	watcher := newWatcher(t, dir)

	path := filepath.Join(dir, "new.txt")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	expectChange(t, watcher, path)
	drain(watcher, debounce)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	expectChange(t, watcher, path)
}

// A burst of writes is reported as one change once the directory goes quiet.
// The debounce is long here so a loaded machine can't split the burst.
func TestWatcherCoalescesABurst(t *testing.T) {
	const debounce = 250 * time.Millisecond
	dir := t.TempDir()
	watcher := newWatcherWithin(t, debounce, dir)

	paths := make([]string, 0, 20)
	for i := range 20 {
		path := filepath.Join(dir, "file-"+string(rune('a'+i))+".txt")
		paths = append(paths, path)
		if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	change, ok := next(watcher, 5*time.Second)
	if !ok {
		t.Fatal("no change reported for the burst")
	}
	for _, path := range paths {
		if !slices.Contains(change.Paths, path) {
			t.Fatalf("the burst came as more than one change: %s missing from the first", path)
		}
	}
	if extra, ok := next(watcher, 4*debounce); ok {
		t.Fatalf("a second change followed the burst: %v", extra.Paths)
	}
}

// A file written without pause is still reported, not held back until the
// writes stop.
func TestWatcherReportsDuringEndlessWrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "growing.log")
	watcher := newWatcher(t, dir)

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		file, err := os.Create(path)
		if err != nil {
			return
		}
		defer file.Close()
		for {
			select {
			case <-stop:
				return
			case <-time.After(debounce / 5):
				_, _ = file.WriteString("line\n")
			}
		}
	}()
	expectChange(t, watcher, path)
}

func TestWatcherStopsReportingADirectoryNoLongerWatched(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	watcher := newWatcher(t, first)
	watcher.Watch(second)
	// Changes in second show the new set is in place.
	probe := filepath.Join(second, "probe")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := os.WriteFile(probe, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if change, ok := next(watcher, 200*time.Millisecond); ok && slices.Contains(change.Paths, probe) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the new watch never started")
		}
	}
	drain(watcher, debounce)

	if err := os.WriteFile(filepath.Join(first, "ignored.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if change, ok := next(watcher, 4*debounce); ok {
		t.Fatalf("a directory no longer watched was reported: %v", change.Paths)
	}
}

func TestWatcherCloseEndsChanges(t *testing.T) {
	watcher := newWatcher(t, t.TempDir())
	if err := watcher.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case _, ok := <-watcher.Changes():
		if ok {
			t.Fatal("a change arrived after Close")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Changes was not closed")
	}
	// Close and Watch after Close are harmless.
	_ = watcher.Close()
	watcher.Watch(t.TempDir())
}
