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

// ownDragModel is a pin-drop model listing the folder own-folder first, with a
// drag of it started from nukri's own list. It returns the model, the folder,
// the saved pins, and a row of the sidebar's empty space.
func ownDragModel(t *testing.T) (ui.Model, string, *bytes.Buffer, *[][]string, int) {
	t.Helper()
	model, directory, output := dndModel(t, "own-folder/", "z.txt")
	saved := &[][]string{}
	model = model.WithPlaces(nil, nil, func(pinned []string) error {
		*saved = append(*saved, pinned)
		return nil
	})
	empty := browser.PanelContentTop + len(places.BuildSidebarRows()) + 1
	if empty >= 27 {
		t.Skip("this machine lists too many places to leave empty sidebar space")
	}
	for x := 0; x < 100; x++ {
		output.Reset()
		updated, _ := model.Update(kittydnd.Event{Kind: kittydnd.DragOffer, X: x, Y: 3})
		if strings.Contains(output.String(), "t=p:x=0") {
			return updated.(ui.Model), filepath.Join(directory, "own-folder"), output, saved, empty
		}
	}
	t.Fatal("no column over the file list started a drag")
	return model, "", output, saved, empty
}

// update applies events in order and returns the model.
func update(model ui.Model, events ...kittydnd.Event) ui.Model {
	for _, event := range events {
		updated, _ := model.Update(event)
		model = updated.(ui.Model)
	}
	return model
}

// The case from kitty 0.48: a drag from nukri's own list is ended by the
// terminal straight away, and dropping it on the sidebar's empty space brings
// no data, as terminals refuse same-window drops. The folder is still pinned.
func TestOwnDragDroppedOnSidebarSpacePinsIt(t *testing.T) {
	model, folder, _, saved, empty := ownDragModel(t)
	model = update(model,
		kittydnd.Event{Kind: kittydnd.DragOther},
		kittydnd.Event{Kind: kittydnd.DragEnded},
		kittydnd.Event{Kind: kittydnd.DropOffer, X: 1, Y: empty, MIME: 1, Operation: kittydnd.Either},
		kittydnd.Event{Kind: kittydnd.DropOffer, X: 1, Y: empty, MIME: 1, Operation: kittydnd.Either, Final: true},
		kittydnd.Event{Kind: kittydnd.DropData, MIME: 1},
	)
	if len(*saved) != 1 || (*saved)[0][0] != folder {
		t.Fatalf("saved = %q, want own-folder pinned", *saved)
	}
	if !strings.Contains(model.View(), "Pinned own-folder") {
		t.Fatal("pinning nukri's own drag should say so")
	}
}

// The terminal may refuse the data with an error instead; that pins too.
func TestOwnDragRefusedDataStillPins(t *testing.T) {
	model, folder, _, saved, empty := ownDragModel(t)
	update(model,
		kittydnd.Event{Kind: kittydnd.DragEnded},
		kittydnd.Event{Kind: kittydnd.DropOffer, X: 1, Y: empty, MIME: 1, Operation: kittydnd.Copy, Final: true},
		kittydnd.Event{Kind: kittydnd.DropDataError, MIME: 1, Error: "EPERM"},
	)
	if len(*saved) != 1 || (*saved)[0][0] != folder {
		t.Fatalf("saved = %q, want own-folder pinned", *saved)
	}
}

// While nukri's own drag is still going, dropping it on the empty space pins
// it at once, without asking the terminal for data.
func TestActiveOwnDragDroppedOnSidebarSpacePinsIt(t *testing.T) {
	model, folder, output, saved, empty := ownDragModel(t)
	output.Reset()
	model = update(model, kittydnd.Event{Kind: kittydnd.DropOffer, X: 1, Y: empty, MIME: 1, Operation: kittydnd.Copy})
	if output.String() != kittydnd.AcceptDropSequence(kittydnd.Copy) {
		t.Fatalf("hover = %q, want the own drag accepted over the empty space", output.String())
	}
	update(model, kittydnd.Event{Kind: kittydnd.DropOffer, X: 1, Y: empty, MIME: 1, Operation: kittydnd.Copy, Final: true})
	if len(*saved) != 1 || (*saved)[0][0] != folder {
		t.Fatalf("saved = %q, want own-folder pinned", *saved)
	}
}

// Data that arrives with no drop in progress, like the terminal's end-of-data
// marker, leaves the status alone.
func TestStrayDropDataKeepsStatus(t *testing.T) {
	model, _, _, _, empty := pinDropModel(t)
	model = drop(t, model, 1, empty, kittydnd.Copy, droppedFolder(t))
	model = update(model, kittydnd.Event{Kind: kittydnd.DropData, MIME: 1})
	if !strings.Contains(model.View(), "Pinned work-folder") {
		t.Fatalf("a stray data event should not replace the status:\n%s", model.View())
	}
}

// A drop from another app pins its own folders, even just after a drag out of
// nukri: real paths always win over nukri's remembered ones.
func TestExternalDropAfterOwnDragPinsDroppedFolder(t *testing.T) {
	model, _, _, saved, empty := ownDragModel(t)
	model = update(model, kittydnd.Event{Kind: kittydnd.DragEnded})
	external := droppedFolder(t)
	drop(t, model, 1, empty, kittydnd.Copy, external)
	if len(*saved) != 1 || (*saved)[0][0] != external {
		t.Fatalf("saved = %q, want the dropped folder pinned", *saved)
	}
}
