package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/urdadx/nukri/internal/fs/watch"
	"github.com/urdadx/nukri/internal/preview"
	"github.com/urdadx/nukri/internal/ui"
)

// overwrite replaces path's contents and moves its modification time forward,
// so the change shows even on filesystems with coarse timestamps.
func overwrite(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

// refreshModel lists a temporary directory holding files and previews the
// first one.
func refreshModel(t *testing.T, files map[string]string) (tea.Model, string) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	directory := t.TempDir()
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(directory)
	model := ui.New(searchTheme())
	resized, _ := model.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	loaded, load := resized.Update(model.Init()())
	return runWithin(loaded, load, 2), directory
}

// The pool caches a preview, but a file overwritten since must not get it back:
// the listing still holds the old size and time, so the pool checks the disk.
func TestPreviewPoolRendersAnOverwrittenFileAgain(t *testing.T) {
	pool := ui.NewPreviewPool(preview.NewService(), 2)
	defer pool.Close()

	entry := poolTestEntry(t, "old contents\n")
	expectMessage(t, pool.Submit(entry, 60, "", 0, true))
	before := ui.PreviewKey(entry, 60, "", 0)

	overwrite(t, entry.Entry.Path, "new and longer contents\n")
	expectMessage(t, pool.Submit(entry, 60, "", 0, true)) // entry is the stale listing value
	info, err := os.Stat(entry.Entry.Path)
	if err != nil {
		t.Fatal(err)
	}
	current := entry
	current.Entry.Size, current.Entry.Modified = info.Size(), info.ModTime()
	if after := ui.PreviewKey(current, 60, "", 0); after == before || !pool.Cached(after) {
		t.Fatal("the overwritten file was not rendered again")
	}
}

// The issue's report: select a file, overwrite it, leave it and come back.
func TestReselectingAnOverwrittenFileShowsItsNewContents(t *testing.T) {
	model, directory := refreshModel(t, map[string]string{"a.txt": "old-contents", "b.txt": "other-file"})
	if !strings.Contains(model.View(), "old-contents") {
		t.Fatal("the first file's preview did not load")
	}
	overwrite(t, filepath.Join(directory, "a.txt"), "new-contents")

	away, load := model.Update(tea.KeyMsg{Type: tea.KeyDown})
	away = runWithin(away, load, 2)
	back, load := away.Update(tea.KeyMsg{Type: tea.KeyUp})
	back = runWithin(back, load, 2)
	if view := back.View(); !strings.Contains(view, "new-contents") {
		t.Fatal("coming back to the file still shows its old contents")
	}
}

// A change to the selected file re-renders its preview and keeps it selected.
func TestFileChangeRefreshesTheSelectedPreview(t *testing.T) {
	model, directory := refreshModel(t, map[string]string{"a.txt": "old-contents", "b.txt": "other-file"})
	path := filepath.Join(directory, "a.txt")
	// Editors save through a temporary file renamed over the original.
	temporary := filepath.Join(directory, ".a.txt.tmp")
	overwrite(t, temporary, "saved-contents")
	if err := os.Rename(temporary, path); err != nil {
		t.Fatal(err)
	}

	changed, cmd := model.Update(watch.Change{Paths: []string{temporary, path}})
	changed = runWithin(changed, cmd, 3)
	view := changed.View()
	if !strings.Contains(view, "saved-contents") {
		t.Fatal("the preview did not refresh after the file changed")
	}
	if !strings.Contains(view, "1/2") {
		t.Fatal("the selection moved off the changed file")
	}
}

// Files added to or removed from the current directory show in the list, and
// the selection stays on the same file.
func TestFileChangeReloadsTheListing(t *testing.T) {
	model, directory := refreshModel(t, map[string]string{"b.txt": "b-file", "c.txt": "c-file"})
	moved, load := model.Update(tea.KeyMsg{Type: tea.KeyDown})
	moved = runWithin(moved, load, 2)
	if !strings.Contains(moved.View(), "c-file") {
		t.Fatal("c.txt was not selected")
	}

	added := filepath.Join(directory, "a.txt")
	if err := os.WriteFile(added, []byte("a-file"), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, cmd := moved.Update(watch.Change{Paths: []string{added}})
	changed = runWithin(changed, cmd, 3)
	view := changed.View()
	if !strings.Contains(view, "a.txt") {
		t.Fatal("the new file is not listed")
	}
	if !strings.Contains(view, "3/3") || !strings.Contains(view, "c-file") {
		t.Fatal("the selection did not stay on c.txt")
	}

	removed := filepath.Join(directory, "c.txt")
	if err := os.Remove(removed); err != nil {
		t.Fatal(err)
	}
	changed, cmd = changed.Update(watch.Change{Paths: []string{removed}})
	changed = runWithin(changed, cmd, 3)
	if view := changed.View(); !strings.Contains(view, "2/2") || !strings.Contains(view, "b-file") {
		t.Fatal("removing the selected file should select its neighbour")
	}
}

// A change somewhere else is ignored.
func TestFileChangeElsewhereIsIgnored(t *testing.T) {
	model, _ := refreshModel(t, map[string]string{"a.txt": "a-file"})
	elsewhere := filepath.Join(t.TempDir(), "other.txt")
	if _, cmd := model.Update(watch.Change{Paths: []string{elsewhere}}); cmd != nil {
		t.Fatal("a change outside the shown directories should do nothing")
	}
}
