package test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/urdadx/nukri/internal/fs/places"
	"github.com/urdadx/nukri/internal/kittydnd"
	"github.com/urdadx/nukri/internal/ui"
	"github.com/urdadx/nukri/internal/ui/browser"
)

// pinDropModel is a drag-and-drop model whose pins are saved to the returned
// slice. It also returns a row of the sidebar's empty space below the places.
func pinDropModel(t *testing.T) (ui.Model, string, *bytes.Buffer, *[][]string, int) {
	t.Helper()
	model, directory, output := dndModel(t, "a.txt")
	saved := &[][]string{}
	model = model.WithPlaces(nil, nil, func(pinned []string) error {
		*saved = append(*saved, pinned)
		return nil
	})
	// One blank row past the last place, heading or not.
	empty := browser.PanelContentTop + len(places.BuildSidebarRows()) + 1
	if empty >= 27 {
		t.Skip("this machine lists too many places to leave empty sidebar space")
	}
	return model, directory, output, saved, empty
}

func droppedFolder(t *testing.T) string {
	t.Helper()
	folder := filepath.Join(t.TempDir(), "work-folder")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	return folder
}

// A folder dropped below the places is pinned, and stays where it was even
// when the source asked for a move.
func TestDropOnSidebarSpacePinsFolder(t *testing.T) {
	model, directory, output, saved, empty := pinDropModel(t)
	folder := droppedFolder(t)

	model = drop(t, model, 1, empty, kittydnd.Move, folder)
	if len(*saved) != 1 || len((*saved)[0]) != 1 || (*saved)[0][0] != folder {
		t.Fatalf("saved = %q, want the dropped folder pinned", *saved)
	}
	if !strings.Contains(model.View(), "Pinned work-folder") {
		t.Fatal("pinning by drop should say so")
	}
	if !exists(folder) {
		t.Fatal("the pinned folder was moved away")
	}
	if exists(filepath.Join(directory, "work-folder")) {
		t.Fatal("the folder was copied into the folder being viewed")
	}
	if !strings.HasSuffix(output.String(), kittydnd.FinishDropSequence(0)) {
		t.Fatalf("a pin should finish the drop as cancelled, so the source keeps its files; got %q", output.String())
	}
}

// Hovering a move over the empty space is accepted as a copy.
func TestSidebarSpaceAcceptsDropAsCopy(t *testing.T) {
	model, _, output, _, empty := pinDropModel(t)
	model.Update(kittydnd.Event{Kind: kittydnd.DropOffer, X: 1, Y: empty, MIME: 1, Operation: kittydnd.Move})
	if output.String() != kittydnd.AcceptDropSequence(kittydnd.Copy) {
		t.Fatalf("hover = %q, want the drop accepted as a copy", output.String())
	}
}

// Files can't be places, so dropping one there pins nothing.
func TestDropOnSidebarSpaceSkipsFiles(t *testing.T) {
	model, _, _, saved, empty := pinDropModel(t)
	model = drop(t, model, 1, empty, kittydnd.Copy, droppedFile(t))
	if len(*saved) != 0 {
		t.Fatalf("saved = %q, want nothing pinned", *saved)
	}
	if !strings.Contains(model.View(), "Only folders can be pinned") {
		t.Fatal("dropping a file should say only folders can be pinned")
	}
}

// Folders dragged from the machine running the terminal, over SSH, aren't on
// this machine, so they can't be pinned here.
func TestRemoteDropOnSidebarSpaceIsNotPinned(t *testing.T) {
	model, _, _, saved, empty := pinDropModel(t)
	model = model.WithDragOutput(&bytes.Buffer{}, &fakeRemote{})
	updated, _ := model.Update(kittydnd.Event{Kind: kittydnd.DropOffer, X: 1, Y: empty, MIME: 1, Operation: kittydnd.Copy, Final: true})
	updated, _ = updated.(ui.Model).Update(kittydnd.Event{Kind: kittydnd.DropData, MIME: 1, Remote: true, Paths: []string{"/home/other/work"}})
	if len(*saved) != 0 {
		t.Fatalf("saved = %q, want nothing pinned", *saved)
	}
	if !strings.Contains(updated.(ui.Model).View(), "can't be pinned") {
		t.Fatal("a remote drop on the empty space should say it can't be pinned")
	}
}
