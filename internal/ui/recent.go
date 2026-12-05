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
*/
type recentScanner struct {
	mu     sync.Mutex
	cancel context.CancelFunc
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

// loadRecent scans the home folder for recent files off the UI loop. A scan
// cancelled because the user moved on reports nothing.
func (m Model) loadRecent(selectedPath string) tea.Cmd {
	ctx := m.recent.start()
	return func() tea.Msg {
		home, err := os.UserHomeDir()
		if err != nil {
			return loadedMsg{cwd: core.RecentPath, selectedPath: selectedPath, err: fmt.Errorf("find home folder: %w", err)}
		}
		result, err := recent.Find(ctx, home, recent.Options{})
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return loadedMsg{cwd: core.RecentPath, selectedPath: selectedPath, err: fmt.Errorf("scan for recent files: %w", err)}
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
		return loadedMsg{cwd: core.RecentPath, selectedPath: selectedPath, entries: entries, status: status}
	}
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
