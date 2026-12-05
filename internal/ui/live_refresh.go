package ui

import (
	"path/filepath"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/urdadx/nukri/internal/fs/watch"
	"github.com/urdadx/nukri/internal/ui/browser"
)

// refreshedMsg is a listing of the current directory reloaded because
// something in it changed on disk.
type refreshedMsg struct {
	loadedMsg
}

/*
WithWatcher refreshes the file list and the preview when the files they show
change on disk. The caller owns the watcher: it forwards the watcher's changes
to the program and closes it on exit.
*/
func (m Model) WithWatcher(watcher *watch.Watcher) Model {
	m.watcher = watcher
	return m
}

/*
syncWatches points the watcher at the current directory, and at the selected
folder while its contents are previewed. A selected file needs no watch of its
own: it is an entry of the current directory, and that watch also sees a file
replaced by a rename, as editors save.
*/
func (m Model) syncWatches() Model {
	if m.watcher == nil {
		return m
	}
	var dirs []string
	if m.data.CWD != "" {
		dirs = append(dirs, m.data.CWD)
	}
	if !m.data.HidePreview && m.data.Selected >= 0 && m.data.Selected < len(m.data.Entries) {
		if entry := m.data.Entries[m.data.Selected].Entry; entry.IsDirectory() {
			dirs = append(dirs, entry.Path)
		}
	}
	if slices.Equal(dirs, m.watching) {
		return m
	}
	m.watching = dirs
	m.watcher.Watch(dirs...)
	return m
}

/*
handleFileChange reloads the listing when an entry of the current directory
changed; the reload re-renders the preview if the selected entry was one of
them. A change inside the selected folder re-renders its preview directly.
*/
func (m Model) handleFileChange(change watch.Change) (tea.Model, tea.Cmd) {
	selected := m.selectedPath()
	listing, preview := false, false
	for _, path := range change.Paths {
		if m.data.CWD != "" && (path == m.data.CWD || filepath.Dir(path) == m.data.CWD) {
			listing = true
		}
		if selected != "" && filepath.Dir(path) == selected {
			preview = true
		}
	}
	var commands []tea.Cmd
	if listing {
		commands = append(commands, reloadDirectory(m.data.CWD))
	}
	if preview {
		var refresh tea.Cmd
		m, refresh = m.refreshPreview()
		commands = append(commands, refresh)
	}
	return m, tea.Batch(commands...)
}

func reloadDirectory(cwd string) tea.Cmd {
	return func() tea.Msg {
		return refreshedMsg{loadDirectoryMessage(cwd).(loadedMsg)}
	}
}

/*
applyRefresh swaps in a reloaded listing without disturbing the user: the
selection stays on the same entry (or its old position when the entry is gone),
marks and folder item counts carry over, and the preview is only re-rendered
when the selected entry changed.
*/
func (m Model) applyRefresh(message refreshedMsg) (tea.Model, tea.Cmd) {
	if message.cwd != m.data.CWD {
		return m, nil // the user has moved on since the reload started
	}
	if message.err != nil {
		m.data.Entries, m.data.Selected = nil, -1
		m.data.LoadError = message.err.Error()
		m.resetPreview(false)
		return m, nil
	}
	var before browser.Entry
	hadSelection := m.data.Selected >= 0 && m.data.Selected < len(m.data.Entries)
	if hadSelection {
		before = m.data.Entries[m.data.Selected]
	}
	entries := carryItemCounts(m.data.Entries, message.entries)
	m.keepMarks(entries)
	m.data.Entries, m.data.LoadError = entries, ""
	if len(entries) == 0 {
		m.data.Selected = -1
		m.resetPreview(false)
		return m, nil
	}
	index := slices.IndexFunc(entries, func(entry browser.Entry) bool { return entry.Entry.Path == before.Entry.Path })
	if index < 0 {
		index = min(max(m.data.Selected, 0), len(entries)-1)
	}
	m.data.Selected = index
	counts := loadItemCounts(message.cwd, entries, false)
	after := entries[index].Entry
	switch {
	case !hadSelection || after.Path != before.Entry.Path:
		m.resetPreview(true)
		m, load := m.requestPreview()
		return m, tea.Batch(load, counts)
	case after.Size != before.Entry.Size || !after.Modified.Equal(before.Entry.Modified):
		m, refresh := m.refreshPreview()
		return m, tea.Batch(refresh, counts)
	}
	return m, counts
}

// carryItemCounts copies folder item counts from the old listing to the
// reloaded one, so the counts don't blink out until they are recounted.
func carryItemCounts(old, reloaded []browser.Entry) []browser.Entry {
	counts := make(map[string]*int, len(old))
	for _, entry := range old {
		if entry.ItemCount != nil {
			counts[entry.Entry.Path] = entry.ItemCount
		}
	}
	for i := range reloaded {
		if count, ok := counts[reloaded[i].Entry.Path]; ok {
			reloaded[i].ItemCount = count
		}
	}
	return reloaded
}

/*
refreshPreview re-renders the selected entry's preview in place. Unlike a new
selection, the pane keeps the old preview and its scroll position until the new
one arrives, and a code preview keeps as many lines as were already loaded.
*/
func (m Model) refreshPreview() (Model, tea.Cmd) {
	if m.data.HidePreview || m.data.Selected < 0 || m.data.Selected >= len(m.data.Entries) {
		return m, nil
	}
	window := max(m.initialCodeWindow(), len(m.data.Preview.Lines))
	return m, loadPreview(m.previewPool, m.data.Entries[m.data.Selected], m.previewWidth(), window, m.styles.Theme.CodeSyntaxHighlight)
}
