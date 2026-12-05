// Package watch reports changes inside a set of directories through inotify.
package watch

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

/*
Change lists what changed on disk since the last Change. Each path is an entry
inside a watched directory (its directory joined with its name), or a watched
directory itself when that directory was deleted, moved or changed.
*/
type Change struct {
	Paths []string
}

/*
Watcher watches directories rather than single files. Editors usually save by
writing a temporary file and renaming it over the original, which replaces the
inode a file watch would hold; a directory watch still sees the new file under
the same name.
*/
type Watcher struct {
	file     *os.File
	fd       int // the inotify descriptor; file owns it, so it is never passed to Fd
	debounce time.Duration
	maxDelay time.Duration
	changes  chan Change
	want     chan []string

	mu   sync.Mutex
	dirs map[int32]string // watch descriptor to directory

	done       chan struct{}
	loopDone   chan struct{}
	readerDone chan struct{}
	closeOnce  sync.Once
}

// mask covers entries being created, written, removed, renamed or having
// their metadata changed, and the watched directory itself going away.
const mask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MODIFY | unix.IN_CLOSE_WRITE | unix.IN_ATTRIB |
	unix.IN_MOVED_FROM | unix.IN_MOVED_TO | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF | unix.IN_ONLYDIR

/*
New starts a watcher that reports a Change once the watched directories have
been quiet for debounce. A save is several events (create, write, rename) and a
copy can be thousands of writes, so they arrive as one Change. A file that is
written without pause, such as a growing log, is still reported at least every
ten debounce periods.
*/
func New(debounce time.Duration) (*Watcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("start inotify: %w", err)
	}
	w := &Watcher{
		// A non-blocking descriptor joins Go's poller, so Close can interrupt a
		// pending Read.
		file:       os.NewFile(uintptr(fd), "inotify"),
		fd:         fd,
		debounce:   debounce,
		maxDelay:   10 * debounce,
		changes:    make(chan Change),
		want:       make(chan []string, 1),
		dirs:       make(map[int32]string),
		done:       make(chan struct{}),
		loopDone:   make(chan struct{}),
		readerDone: make(chan struct{}),
	}
	raw := make(chan []string, 64)
	go w.read(raw)
	go w.loop(raw)
	return w, nil
}

// Changes delivers the debounced changes. It is closed when the watcher closes.
func (w *Watcher) Changes() <-chan Change {
	return w.changes
}

/*
Watch replaces the watched directories with dirs. It doesn't wait for the
watches to be added, so it is safe to call from the UI loop even when a
directory sits on a slow mount. A set that a newer call replaced before it was
applied is dropped.
*/
func (w *Watcher) Watch(dirs ...string) {
	select {
	case <-w.want:
	default:
	}
	select {
	case w.want <- slices.Clone(dirs):
	case <-w.done:
	}
}

// Close removes every watch and stops the watcher.
func (w *Watcher) Close() error {
	var err error
	w.closeOnce.Do(func() {
		close(w.done)
		// The loop is the only user of the raw descriptor, so once it has stopped
		// the descriptor can be closed without its number being reused under it.
		<-w.loopDone
		err = w.file.Close()
		<-w.readerDone
	})
	return err
}

// loop applies watch sets and debounces the events the reader passes on.
func (w *Watcher) loop(raw <-chan []string) {
	defer close(w.loopDone)
	defer close(w.changes)
	timer := time.NewTimer(0)
	<-timer.C
	pending := map[string]bool{}
	var first time.Time
	for {
		select {
		case <-w.done:
			timer.Stop()
			return
		case dirs := <-w.want:
			w.apply(dirs)
		case paths := <-raw:
			if len(pending) == 0 {
				first = time.Now()
			}
			for _, path := range paths {
				pending[path] = true
			}
			timer.Stop()
			select {
			case <-timer.C:
			default:
			}
			timer.Reset(max(0, min(w.debounce, w.maxDelay-time.Since(first))))
		case <-timer.C:
			if len(pending) == 0 {
				continue
			}
			paths := make([]string, 0, len(pending))
			for path := range pending {
				paths = append(paths, path)
			}
			slices.Sort(paths)
			pending = map[string]bool{}
			select {
			case w.changes <- Change{Paths: paths}:
			case <-w.done:
				return
			}
		}
	}
}

// apply adds watches for the directories in dirs that aren't watched yet and
// removes the ones no longer wanted.
func (w *Watcher) apply(dirs []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	wanted := make(map[string]bool, len(dirs))
	for _, dir := range dirs {
		wanted[dir] = true
	}
	for wd, dir := range w.dirs {
		if wanted[dir] {
			delete(wanted, dir)
			continue
		}
		_, _ = unix.InotifyRmWatch(w.fd, uint32(wd))
		delete(w.dirs, wd)
	}
	for dir := range wanted {
		// A directory that can't be watched, such as one without read access,
		// just isn't refreshed live.
		if wd, err := unix.InotifyAddWatch(w.fd, dir, mask); err == nil {
			w.dirs[int32(wd)] = dir
		}
	}
}

// read decodes inotify events into changed paths and passes them to the loop,
// one batch per read.
func (w *Watcher) read(raw chan<- []string) {
	defer close(w.readerDone)
	buffer := make([]byte, 64*(unix.SizeofInotifyEvent+unix.NAME_MAX+1))
	for {
		n, err := w.file.Read(buffer)
		if err != nil {
			return
		}
		paths := w.decode(buffer[:n])
		if len(paths) == 0 {
			continue
		}
		select {
		case raw <- paths:
		case <-w.done:
			return
		}
	}
}

func (w *Watcher) decode(buffer []byte) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var paths []string
	for offset := 0; offset+unix.SizeofInotifyEvent <= len(buffer); {
		event := (*unix.InotifyEvent)(unsafe.Pointer(&buffer[offset]))
		start := offset + unix.SizeofInotifyEvent
		offset = start + int(event.Len)
		if offset > len(buffer) {
			break
		}
		name := string(bytes.TrimRight(buffer[start:offset], "\x00"))
		switch {
		case event.Mask&unix.IN_Q_OVERFLOW != 0:
			// Events were lost, so report every directory as changed.
			for _, dir := range w.dirs {
				paths = append(paths, dir)
			}
			continue
		case event.Mask&unix.IN_IGNORED != 0:
			// The kernel dropped the watch: the directory is gone or was unmounted.
			delete(w.dirs, event.Wd)
			continue
		}
		dir, ok := w.dirs[event.Wd]
		if !ok {
			continue
		}
		if name == "" {
			paths = append(paths, dir)
		} else {
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	return paths
}
