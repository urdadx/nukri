package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/urdadx/nukri/internal/core"
	"github.com/urdadx/nukri/internal/ui"
)

// recentModel loads a model with HOME holding files changed ages ago, then
// opens the Recent place from the sidebar. It returns the model and HOME.
func recentModel(t *testing.T, ages map[string]time.Duration) (ui.Model, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	for relative, age := range ages {
		path := filepath.Join(home, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(relative), 0o644); err != nil {
			t.Fatal(err)
		}
		modified := time.Now().Add(-age)
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(home)
	model := ui.New(searchTheme())
	loaded, cmd := model.Update(model.Init()())
	model = settle(t, loaded.(ui.Model), cmd)
	resized, _ := model.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	model = resized.(ui.Model)
	opened, cmd := model.Update(tea.MouseMsg{X: 2, Y: sidebarY(t, core.Recent), Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	return settle(t, opened.(ui.Model), cmd), home
}

func TestRecentListsChangedFilesWithTheirFolders(t *testing.T) {
	model, _ := recentModel(t, map[string]time.Duration{
		"Documents/report.txt": time.Hour,
		"notes.txt":            2 * time.Hour,
		"Documents/old.txt":    30 * 24 * time.Hour,
	})
	view := model.View()
	if !strings.Contains(view, "Recent") {
		t.Fatal("the list should be titled Recent")
	}
	report := strings.Index(view, "report.txt  · ~/Documents/")
	notes := strings.Index(view, "notes.txt  · ~/")
	if report < 0 || notes < 0 {
		t.Fatalf("recent files should be listed with their folders:\n%s", view)
	}
	if report > notes {
		t.Fatal("the newest file should be listed first")
	}
	if strings.Contains(view, "old.txt") {
		t.Fatal("a file older than a week should not be listed")
	}
	if !strings.Contains(view, "1/2  report.txt") {
		t.Fatal("the newest file should be selected")
	}
}

func TestRecentLeftOpensTheFilesFolder(t *testing.T) {
	model, _ := recentModel(t, map[string]time.Duration{
		"Documents/report.txt": time.Hour,
		"Documents/other.txt":  40 * 24 * time.Hour,
	})
	updated, cmd := model.Update(tea.KeyMsg{Type: tea.KeyLeft})
	model = settle(t, updated.(ui.Model), cmd)
	view := model.View()
	// The real folder lists every file, recent or not, with the file selected.
	if !strings.Contains(view, "other.txt") || !strings.Contains(view, "2/2  report.txt") {
		t.Fatalf("left should open the file's folder with it selected:\n%s", view)
	}
}

func TestRecentRefusesFolderActions(t *testing.T) {
	model, home := recentModel(t, map[string]time.Duration{"notes.txt": time.Hour})
	for _, key := range []string{"p", "a", "C", "e", "r", "f"} {
		updated, cmd := press(t, model, key)
		if cmd != nil {
			t.Fatalf("%q should do nothing in Recent", key)
		}
		if view := updated.View(); !strings.Contains(view, "doesn't work in Recent") {
			t.Fatalf("%q should explain it doesn't work in Recent:\n%s", key, view)
		}
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("nothing should have been created in HOME, found %d entries", len(entries))
	}
}

func TestRecentRescansWhenEnteredAgain(t *testing.T) {
	model, home := recentModel(t, map[string]time.Duration{"first.txt": time.Hour})
	if err := os.WriteFile(filepath.Join(home, "second.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(model.View(), "second.txt") {
		t.Fatal("the new file should not show before a rescan")
	}
	opened, cmd := model.Update(tea.MouseMsg{X: 2, Y: sidebarY(t, core.Recent), Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	model = settle(t, opened.(ui.Model), cmd)
	if !strings.Contains(model.View(), "second.txt") {
		t.Fatal("choosing Recent again should rescan it")
	}
}

func TestRecentShowsTheLastListingWhileItRescans(t *testing.T) {
	model, home := recentModel(t, map[string]time.Duration{"first.txt": time.Hour})
	if err := os.WriteFile(filepath.Join(home, "second.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	opened, cmd := model.Update(tea.MouseMsg{X: 2, Y: sidebarY(t, core.Recent), Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	// The first message is the last scan's listing, ready before any walk.
	shown, rescan := opened.(ui.Model).Update(cmd())
	view := shown.(ui.Model).View()
	if !strings.Contains(view, "first.txt") || strings.Contains(view, "Looking for recent files") {
		t.Fatalf("the last listing should show at once:\n%s", view)
	}
	if strings.Contains(view, "second.txt") {
		t.Fatal("the new file should wait for the rescan")
	}
	model = settle(t, shown.(ui.Model), rescan)
	if !strings.Contains(model.View(), "second.txt") {
		t.Fatal("the rescan should add the new file")
	}
}

func TestRecentRescanKeepsTheSelection(t *testing.T) {
	model, _ := recentModel(t, map[string]time.Duration{"newer.txt": time.Hour, "older.txt": 2 * time.Hour})
	moved, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	model = moved.(ui.Model)
	if !strings.Contains(model.View(), "2/2") {
		t.Fatalf("j should select the second file:\n%s", model.View())
	}
	opened, cmd := model.Update(tea.MouseMsg{X: 2, Y: sidebarY(t, core.Recent), Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	model = settle(t, opened.(ui.Model), cmd)
	if !strings.Contains(model.View(), "2/2") {
		t.Fatalf("a rescan that found nothing new should keep the selection:\n%s", model.View())
	}
}
