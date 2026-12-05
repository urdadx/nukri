package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/urdadx/nukri/internal/config/keys"
	"github.com/urdadx/nukri/internal/core"
	"github.com/urdadx/nukri/internal/fs/recent"
	"github.com/urdadx/nukri/internal/ui/browser"
)

/*
recentScanner owns the Recent place's background scan. Only one runs at a
time: starting another, or leaving Recent, cancels the one before so walks of
the home folder never pile up.

Walking a home folder full of projects takes a second or more, so the scanner
keeps the last listing it found and Recent shows that at once while a fresh
scan runs behind it. One scan also runs after start-up, so the first visit has
a listing to show too.
*/
type recentScanner struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	// last is the newest finished scan, or nil before one has finished.
	last *loadedMsg
	// warming is closed once the start-up scan ends; nil if none was started.
	warming chan struct{}
}

// snapshot returns the last finished scan, or nil.
func (s *recentScanner) snapshot() *loadedMsg {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// warmingDone returns the channel closed when the start-up scan ends, or nil.
func (s *recentScanner) warmingDone() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.warming
}

/*
warm scans for recent files in the background and keeps the result, so the
first visit to Recent is instant. It runs once, after the first listing is on
screen, so it never competes with start-up.
*/
func (s *recentScanner) warm() tea.Cmd {
	s.mu.Lock()
	if s.warming != nil {
		s.mu.Unlock()
		return nil
	}
	done := make(chan struct{})
	s.warming = done
	s.mu.Unlock()
	return func() tea.Msg {
		defer close(done)
		s.scan(context.Background())
		return nil
	}
}

/*
scan walks the home folder for recent files and keeps the listing it finds as
the scanner's last. It reports false when ctx was cancelled, as nobody wants
that listing any more.
*/
func (s *recentScanner) scan(ctx context.Context) (loadedMsg, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return loadedMsg{cwd: core.RecentPath, err: fmt.Errorf("find home folder: %w", err)}, true
	}
	result, err := recent.Find(ctx, home, recent.Options{})
	if ctx.Err() != nil {
		return loadedMsg{}, false
	}
	if err != nil {
		return loadedMsg{cwd: core.RecentPath, err: fmt.Errorf("scan for recent files: %w", err)}, true
	}
	entries := make([]browser.Entry, 0, len(result.Files))
	for _, file := range result.Files {
		entry := browserEntry(file)
		entry.Location = recentLocation(home, file.Path)
		entries = append(entries, entry)
	}
	status := recentHint
	if result.Truncated {
		status = fmt.Sprintf("Recent stopped after %d entries, so some files may be missing; %s", recent.DefaultScanLimit, recentHint)
	}
	message := loadedMsg{cwd: core.RecentPath, entries: entries, status: status}
	s.mu.Lock()
	s.last = &message
	s.mu.Unlock()
	return message, true
}

func (s *recentScanner) start() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.cancel = cancel
	s.mu.Unlock()
	return ctx
}

func (s *recentScanner) stop() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.mu.Unlock()
}

// recentHint tells how to leave a Recent file for its folder, which isn't
// obvious from a list that mixes folders.
const recentHint = "← opens the file's folder"

// inRecent reports whether the browser is showing the Recent place.
func (m Model) inRecent() bool {
	return m.data.CWD == core.RecentPath
}

// reloadCWD lists the current folder again, or rescans Recent, selecting
// selectedPath afterwards.
func (m Model) reloadCWD(selectedPath string) tea.Cmd {
	if m.inRecent() {
		return m.loadRecent(selectedPath)
	}
	return loadDirectory(m.data.CWD, selectedPath)
}

/*
loadRecent lists Recent. With an earlier scan to hand it shows that at once and
scans again behind it; the fresh listing then replaces it in place. A scan
cancelled because the user moved on reports nothing.
*/
func (m Model) loadRecent(selectedPath string) tea.Cmd {
	scanner := m.recent
	cached := scanner.snapshot()
	warming := scanner.warmingDone()
	ctx := scanner.start()
	refresh := func() tea.Msg {
		// The start-up scan may still be running: wait for it rather than walk
		// the home folder twice at once, and use what it found if nothing was
		// shown yet.
		if warming != nil {
			select {
			case <-warming:
			case <-ctx.Done():
				return nil
			}
			if fresh := scanner.snapshot(); cached == nil && fresh != nil {
				message := *fresh
				message.selectedPath = selectedPath
				return message
			}
		}
		message, ok := scanner.scan(ctx)
		if !ok {
			return nil
		}
		message.selectedPath = selectedPath
		message.refresh = cached != nil
		return message
	}
	if cached == nil {
		return refresh
	}
	shown := *cached
	shown.selectedPath = selectedPath
	// The rescan starts once the old listing is on screen, so the fresh one
	// can never land first and be overwritten by it.
	shown.then = refresh
	return func() tea.Msg { return shown }
}

// sameListing reports whether two listings hold the same files with the same
// sizes and times, so a refresh that found nothing new can be dropped.
func sameListing(left, right []browser.Entry) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		a, b := left[i].Entry, right[i].Entry
		if a.Path != b.Path || a.Size != b.Size || !a.Modified.Equal(b.Modified) {
			return false
		}
	}
	return true
}

// recentLocation is the folder holding path, written from home, such as
// "~/Documents/notes/", so files from different folders can be told apart.
func recentLocation(home, path string) string {
	relative, err := filepath.Rel(home, filepath.Dir(path))
	if err != nil {
		return filepath.Dir(path) + "/"
	}
	if relative == "." {
		return "~/"
	}
	return "~/" + relative + "/"
}

// goToRecentFile opens the selected Recent file's real folder with the file
// selected, like "go to file" in fuzzy find and the duplicate finder.
func (m Model) goToRecentFile() (tea.Model, tea.Cmd) {
	if m.data.Selected < 0 || m.data.Selected >= len(m.data.Entries) {
		return m, nil
	}
	path := m.data.Entries[m.data.Selected].Entry.Path
	return m.navigateTo(filepath.Dir(path), path, true)
}

/*
recentBlockedActions are the actions that work on the folder being viewed
rather than on the selected files. Recent is not a folder, so there is nowhere
to paste, create or extract into; the value names the action in the message.
*/
var recentBlockedActions = map[keys.Action]string{
	keys.ActionPaste:          "Paste",
	keys.ActionCreate:         "Create",
	keys.ActionCreateArchive:  "Compress",
	keys.ActionExtractArchive: "Extract",
	keys.ActionRename:         "Rename",
	keys.ActionEditorRename:   "Rename",
	keys.ActionSearch:         "Find",
	keys.ActionFindDuplicates: "Find duplicates",
}

// blockInRecent refuses action with a status message when it needs a real
// folder and Recent is open.
func (m Model) blockInRecent(action keys.Action) (Model, bool) {
	name, blocked := recentBlockedActions[action]
	if !blocked || !m.inRecent() {
		return m, false
	}
	m.status = name + " doesn't work in Recent; " + recentHint
	return m, true
}
