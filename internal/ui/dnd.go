package ui

import (
	"errors"
	"io"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/urdadx/nukri/internal/core"
	"github.com/urdadx/nukri/internal/fs/fileops"
	"github.com/urdadx/nukri/internal/kittydnd"
	"github.com/urdadx/nukri/internal/ui/browser"
)

// remoteFiles moves file contents through the terminal when nukri runs on
// another machine than the terminal, as over SSH (kittydnd.Input).
type remoteFiles interface {
	FetchRemoteDrop(kittydnd.RemoteDrop) error
	SendDragEntry(index int, path string)
}

// dragState tracks Kitty drag-and-drop: files dragged out of nukri and drops
// offered to it.
type dragState struct {
	output io.Writer   // terminal the DnD protocol is written to; nil disables DnD
	remote remoteFiles // nil: only files local to the terminal can be moved

	candidate string // entry under the last left press, dragged if a drag starts
	payload   []byte
	active    bool     // a drag out of nukri is in progress
	paths     []string // of the last drag; the terminal may ask for their contents

	dropOperation kittydnd.Operation // negotiated for the drop being offered
	dropMIME      int
	dropTarget    string // directory under the pointer, where the drop lands
	dropPin       bool   // the drop is over the sidebar's empty space: it pins
	dropping      bool   // a drop's files are being transferred; see finishDrop

	// The last drag out of nukri and when it started. A drop back onto
	// nukri's own window brings no data, as terminals refuse it, so a pin
	// dropped there takes these paths instead.
	ownPaths []string
	ownAt    time.Time

	// A drop from another machine being received: where, and the operation
	// to report when it is done.
	remoteTarget    string
	remoteOperation fileops.Operation
}

// end forgets the outgoing drag.
func (d *dragState) end() {
	d.candidate = ""
	d.payload, d.active = nil, false
}

// ownDragWindow is how long after a drag out of nukri starts a pin drop with
// no data is taken to be that drag coming back: long enough for a slow drag,
// short enough that an unrelated drop later can't pick up stale paths.
const ownDragWindow = 30 * time.Second

// recentOwnPaths returns the paths of nukri's own last drag if it started
// within ownDragWindow, once: they are forgotten as they are used.
func (d *dragState) recentOwnPaths() []string {
	paths := d.ownPaths
	if len(paths) == 0 || time.Since(d.ownAt) > ownDragWindow {
		return nil
	}
	d.ownPaths = nil
	return paths
}

// resetDrop forgets the incoming drop negotiation.
func (d *dragState) resetDrop() {
	d.dropOperation, d.dropMIME, d.dropTarget, d.dropPin = 0, 0, "", false
}

func (m Model) handleDndEvent(event kittydnd.Event) (tea.Model, tea.Cmd) {
	if m.drag.output == nil {
		return m, nil
	}
	switch event.Kind {
	case kittydnd.DropOffer:
		// nukri's own drag held over the sidebar's empty space pins what is
		// being dragged; it needs no data, as nukri knows the paths.
		if m.drag.active && m.overSidebarSpace(event.X, event.Y) {
			if !event.Final {
				_, _ = io.WriteString(m.drag.output, kittydnd.AcceptDropSequence(kittydnd.Copy))
				return m, nil
			}
			paths := m.drag.paths
			_, _ = io.WriteString(m.drag.output, kittydnd.FinishDropSequence(0)+kittydnd.CancelSequence())
			m.drag.end()
			m.drag.resetDrop()
			m.drag.ownPaths = nil
			return m.pinDropped(paths)
		}
		if m.drag.active {
			m.drag.resetDrop()
			if event.Final {
				_, _ = io.WriteString(m.drag.output, kittydnd.FinishDropSequence(0)+kittydnd.CancelSequence())
				m.drag.end()
			} else {
				_, _ = io.WriteString(m.drag.output, kittydnd.RejectDropSequence())
			}
			return m, nil
		}
		// When the source allows either, copy: a move would take the files out of
		// the app they were dragged from.
		if m.drag.dropping {
			// The terminal has one drop in progress at a time, and the last one
			// is not finished until its files are.
			_, _ = io.WriteString(m.drag.output, kittydnd.RejectDropSequence())
			return m, nil
		}
		operation := event.Operation
		if operation == kittydnd.Either {
			operation = kittydnd.Copy
		}
		// Empty space below the places pins what is dropped there, as file
		// managers add a bookmark. It is offered as a copy, never a move, so
		// the app the folders came from never removes them.
		if m.overSidebarSpace(event.X, event.Y) {
			m.drag.dropOperation, m.drag.dropMIME, m.drag.dropTarget, m.drag.dropPin = kittydnd.Copy, event.MIME, "", true
			if event.Final {
				_, _ = io.WriteString(m.drag.output, kittydnd.RequestDropDataSequence(event.MIME))
			} else {
				_, _ = io.WriteString(m.drag.output, kittydnd.AcceptDropSequence(kittydnd.Copy))
			}
			return m, nil
		}
		target, ok := m.dropTarget(event.X, event.Y)
		if !ok {
			m.drag.resetDrop()
			sequence := kittydnd.RejectDropSequence()
			if event.Final {
				sequence = kittydnd.FinishDropSequence(0)
			}
			_, _ = io.WriteString(m.drag.output, sequence)
			return m, nil
		}
		m.drag.dropOperation, m.drag.dropMIME, m.drag.dropTarget = operation, event.MIME, target
		if event.Final {
			_, _ = io.WriteString(m.drag.output, kittydnd.RequestDropDataSequence(event.MIME))
		} else {
			_, _ = io.WriteString(m.drag.output, kittydnd.AcceptDropSequence(operation))
		}
	case kittydnd.DropLeave:
		m.drag.resetDrop()
	case kittydnd.DropUnsupported:
		sequence := kittydnd.RejectDropSequence()
		if event.Final {
			sequence = kittydnd.FinishDropSequence(0)
			if m.drag.active {
				sequence += kittydnd.CancelSequence()
				m.drag.end()
			}
		}
		_, _ = io.WriteString(m.drag.output, sequence)
	case kittydnd.DropData:
		if m.drag.active {
			_, _ = io.WriteString(m.drag.output, kittydnd.FinishDropSequence(0)+kittydnd.CancelSequence())
			m.drag.end()
			m.drag.resetDrop()
			return m, nil
		}
		if m.drag.dropOperation == 0 || event.MIME != m.drag.dropMIME {
			// Nothing is being dropped: this is the end-of-data marker or a
			// repeat of a drop already finished, so the status is left alone.
			_, _ = io.WriteString(m.drag.output, kittydnd.FinishDropSequence(0))
			return m, nil
		}
		// A folder dragged from nukri's own list onto its sidebar arrives with
		// no data; pin what nukri itself was dragging.
		if m.drag.dropPin && len(event.Paths) == 0 && len(event.UnsupportedSchemes) == 0 {
			if paths := m.drag.recentOwnPaths(); len(paths) > 0 {
				m.drag.resetDrop()
				_, _ = io.WriteString(m.drag.output, kittydnd.FinishDropSequence(0))
				return m.pinDropped(paths)
			}
		}
		if len(event.UnsupportedSchemes) > 0 || len(event.Paths) == 0 {
			_, _ = io.WriteString(m.drag.output, kittydnd.FinishDropSequence(0))
			if len(event.UnsupportedSchemes) > 0 {
				m.status = "Unsupported drop URI scheme: " + event.UnsupportedSchemes[0]
			} else {
				m.status = "Drop contains no local files"
			}
			m.drag.resetDrop()
			return m, nil
		}
		operation, target, pin := m.drag.dropOperation, m.drag.dropTarget, m.drag.dropPin
		m.drag.resetDrop()
		if pin {
			// Nothing was transferred, so the drop finishes as cancelled and
			// the source keeps its files whatever it asked for.
			_, _ = io.WriteString(m.drag.output, kittydnd.FinishDropSequence(0))
			if event.Remote {
				m.status = "Folders on another machine can't be pinned"
				return m, nil
			}
			return m.pinDropped(event.Paths)
		}
		if event.Remote {
			return m.fetchRemoteDrop(event, target, operation)
		}
		// The terminal is told what was done once the transfer ends.
		m.drag.dropping = true
		m.status = "Dropping files..."
		return m, applyDrop(target, event.Paths, operation)
	case kittydnd.DropDataError:
		_, _ = io.WriteString(m.drag.output, kittydnd.FinishDropSequence(0))
		// The terminal refuses a drop's data when the drag came from this
		// window; a pin can still use what nukri was dragging.
		if m.drag.dropPin {
			if paths := m.drag.recentOwnPaths(); len(paths) > 0 {
				m.drag.resetDrop()
				return m.pinDropped(paths)
			}
		}
		m.drag.resetDrop()
		m.status = "Drop failed: " + event.Error
	case kittydnd.DragOffer:
		if m.drag.active {
			return m, nil
		}
		path := m.drag.candidate
		if path == "" {
			if index := m.entryIndexAt(event.X, event.Y); index >= 0 {
				path = m.data.Entries[index].Entry.Path
			}
		}
		paths, label := []string{path}, m.dragLabel(path)
		// Dragging a marked entry drags every marked entry.
		if m.data.Marked[path] {
			if paths = m.targets(); len(paths) > 1 {
				label = "" // StartSequence labels it "N selected files"
			}
		}
		payload, sequence := kittydnd.StartSequence(paths, label)
		_, _ = io.WriteString(m.drag.output, sequence)
		if len(payload) > 0 {
			m.drag.payload, m.drag.paths = payload, paths
			m.drag.active = true
			m.drag.ownPaths, m.drag.ownAt = paths, time.Now()
		}
	case kittydnd.DragEntryRequested:
		// The drop target is on another machine and needs the contents.
		if m.drag.remote != nil && event.Index >= 1 && event.Index <= len(m.drag.paths) {
			m.drag.remote.SendDragEntry(event.Index, m.drag.paths[event.Index-1])
		}
	case kittydnd.RemoteDropDone:
		message := transferMsg{
			destination: m.drag.remoteTarget, operation: m.drag.remoteOperation,
			origin: transferDrop, completed: event.Completed,
		}
		if len(event.Paths) > 0 {
			message.selectedPath = event.Paths[0]
		}
		if event.Error != "" {
			message.err = errors.New(event.Error)
		}
		m.drag.remoteTarget = ""
		return m.Update(message)
	case kittydnd.DragDataRequested:
		_, _ = io.WriteString(m.drag.output, kittydnd.DataSequence(event.MIME, m.drag.payload))
	case kittydnd.DragEnded, kittydnd.DragError:
		m.drag.end()
	}
	return m, nil
}

/*
fetchRemoteDrop starts receiving a drop from another machine: its paths name
files there, so their contents come through the terminal. The drop finishes
when the RemoteDropDone event arrives.
*/
func (m Model) fetchRemoteDrop(event kittydnd.Event, target string, operation kittydnd.Operation) (tea.Model, tea.Cmd) {
	err := errors.New("can't receive files from another machine")
	if m.drag.remote != nil {
		err = m.drag.remote.FetchRemoteDrop(kittydnd.RemoteDrop{MIME: event.MIME, Entries: event.Entries, Destination: target})
	}
	if err != nil {
		_, _ = io.WriteString(m.drag.output, kittydnd.FinishDropSequence(0))
		m.status = "Drop failed: " + err.Error()
		return m, nil
	}
	m.drag.dropping = true
	m.drag.remoteTarget, m.drag.remoteOperation = target, fileops.Copy
	if operation == kittydnd.Move {
		m.drag.remoteOperation = fileops.Move
	}
	m.status = "Receiving files..."
	return m, nil
}

/*
finishDrop tells the terminal what a drop's transfer did: the operation if any
file arrived, else that the drop was canceled, so the source never treats
files that failed to move as moved.
*/
func (m *Model) finishDrop(message transferMsg) {
	if !m.drag.dropping || m.drag.output == nil {
		return
	}
	m.drag.dropping = false
	var operation kittydnd.Operation
	if message.completed > 0 {
		operation = kittydnd.Copy
		if message.operation == fileops.Move {
			operation = kittydnd.Move
		}
	}
	_, _ = io.WriteString(m.drag.output, kittydnd.FinishDropSequence(operation))
}

/*
dropTarget returns the directory a drop over cell (x, y) lands in: the folder
under the pointer in the list or the sidebar, else the folder being viewed. ok
is false over the Trash and Recent places, which take no drops.
*/
func (m Model) dropTarget(x, y int) (string, bool) {
	if item := m.sidebarItemAt(x, y); item != nil {
		return item.Path, item.Kind != core.Trash && item.Kind != core.Recent
	}
	if index := m.entryIndexAt(x, y); index >= 0 && m.data.Entries[index].Entry.IsDirectory() {
		return m.data.Entries[index].Entry.Path, true
	}
	return m.data.CWD, !m.inRecent()
}

/*
overSidebarSpace reports whether cell (x, y) is in the sidebar's list below or
between the places, where no place would take the drop. A drop there pins.
*/
func (m Model) overSidebarSpace(x, y int) bool {
	layout := m.layout()
	if layout.SidebarWidth == 0 || x < 0 || x >= layout.SidebarWidth || y < browser.PanelContentTop || y >= m.height-1 {
		return false
	}
	return m.sidebarItemAt(x, y) == nil
}

func (m Model) dragLabel(path string) string {
	for _, item := range m.data.Entries {
		if item.Entry.Path == path {
			return item.Icon + " " + item.Entry.Name
		}
	}
	return ""
}
