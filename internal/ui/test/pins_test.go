package test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/urdadx/nukri/internal/ui"
)

// pinModel is an action model whose pins are saved to the returned slice.
func pinModel(t *testing.T, files ...string) (ui.Model, string, *[][]string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	model, directory, cmd := loadActionModel(t, files...)
	saved := &[][]string{}
	model = model.WithPlaces(nil, nil, func(pinned []string) error {
		*saved = append(*saved, pinned)
		return nil
	})
	return settle(t, model, cmd), directory, saved
}

// b pins the folder under the cursor, which then shows in the sidebar, and
// pressing it again unpins it.
func TestPinKeyTogglesFolderUnderCursor(t *testing.T) {
	model, directory, saved := pinModel(t, "pinme-folder/", "a.txt")
	before := strings.Count(model.View(), "pinme-folder")

	model, cmd := press(t, model, "b")
	if !strings.Contains(model.View(), "Pinned pinme-folder") {
		t.Fatal("pinning should say so")
	}
	if len(*saved) != 1 || len((*saved)[0]) != 1 || (*saved)[0][0] != filepath.Join(directory, "pinme-folder") {
		t.Fatalf("saved = %q, want the folder pinned", *saved)
	}
	model = settle(t, model, cmd)
	// One more for the status message, one for the sidebar.
	if got := strings.Count(model.View(), "pinme-folder"); got != before+2 {
		t.Fatalf("folder shown %d times after pinning, want %d (in the sidebar too)", got, before+2)
	}

	model, cmd = press(t, model, "b")
	if !strings.Contains(model.View(), "Unpinned pinme-folder") {
		t.Fatal("unpinning should say so")
	}
	if len(*saved) != 2 || len((*saved)[1]) != 0 {
		t.Fatalf("saved = %q, want no pins left", *saved)
	}
	model = settle(t, model, cmd)
	// Only the status message adds one now.
	if got := strings.Count(model.View(), "pinme-folder"); got != before+1 {
		t.Fatalf("folder shown %d times after unpinning, want %d", got, before+1)
	}
}

// With a file under the cursor, b pins the current folder.
func TestPinKeyOnFilePinsCurrentFolder(t *testing.T) {
	model, directory, saved := pinModel(t, "a.txt")
	model, _ = press(t, model, "b")
	if len(*saved) != 1 || (*saved)[0][0] != directory {
		t.Fatalf("saved = %q, want %q", *saved, directory)
	}
	if !strings.Contains(model.View(), "Pinned "+filepath.Base(directory)) {
		t.Fatal("pinning should name the current folder")
	}
}

func TestPinKeyReportsSaveFailure(t *testing.T) {
	model, _ := actionModel(t, "work/")
	model = model.WithPlaces(nil, nil, func([]string) error { return errors.New("read-only file system") })
	model, cmd := press(t, model, "b")
	if !strings.Contains(model.View(), "read-only file system") {
		t.Fatal("a failed save should be reported")
	}
	if cmd != nil {
		t.Fatal("a pin that wasn't saved shouldn't rebuild the sidebar")
	}
}
