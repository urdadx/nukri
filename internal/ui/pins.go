package ui

import (
	"fmt"
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/urdadx/nukri/internal/config"
	"github.com/urdadx/nukri/internal/core"
	"github.com/urdadx/nukri/internal/ui/browser"
)

// pinState is the user's own Places: the folders they pinned and the built-in
// places they hid, as written in config.toml.
type pinState struct {
	pinned []string
	hidden []string
	save   func(pinned []string) error // remembers the pins; may be nil
}

// WithPlaces adds the pinned folders to the sidebar and leaves out the hidden
// built-in places. Each pin or unpin is remembered with save.
func (m Model) WithPlaces(pinned, hidden []string, save func(pinned []string) error) Model {
	m.pins = pinState{pinned: pinned, hidden: hidden, save: save}
	return m
}

func (m Model) placesConfig() config.PlacesConfig {
	return config.UserPlacesConfig(m.pins.pinned, m.pins.hidden)
}

/*
togglePin pins the folder under the cursor to Places, or unpins it if it's
already pinned. With a file under the cursor, or nothing, it's the current
folder. The sidebar is rebuilt at once rather than on the next refresh.
*/
func (m Model) togglePin() (tea.Model, tea.Cmd) {
	dir := m.data.CWD
	if m.data.Selected >= 0 && m.data.Selected < len(m.data.Entries) && m.data.Entries[m.data.Selected].Entry.IsDirectory() {
		dir = m.data.Entries[m.data.Selected].Entry.Path
	}
	if dir == "" {
		return m, nil
	}
	name := browser.SafeName(filepath.Base(dir))
	pinned, nowPinned := config.TogglePin(m.pins.pinned, dir)
	// Pinning a built-in place would add nothing, as the sidebar lists each
	// folder once.
	if nowPinned && m.isBuiltinPlace(dir) {
		m.status = name + " is already in Places"
		return m, nil
	}
	if m.pins.save != nil {
		if err := m.pins.save(pinned); err != nil {
			m.status = "Couldn't save the pin: " + err.Error()
			return m, nil
		}
	}
	m.pins.pinned = pinned
	m.placesVersion++
	m.status = "Unpinned " + name
	if nowPinned {
		m.status = "Pinned " + name
	}
	return m, m.loadPlaces(false)
}

/*
pinDropped pins the folders dropped onto the sidebar's empty space. Files are
skipped, as only folders can be places, and so are folders already in Places.
The pins are saved once, together.
*/
func (m Model) pinDropped(paths []string) (tea.Model, tea.Cmd) {
	pinned := m.pins.pinned
	var added []string
	present := false
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			continue
		}
		if m.isBuiltinPlace(path) || isPinned(pinned, path) {
			present = true
			continue
		}
		pinned, _ = config.TogglePin(pinned, path)
		added = append(added, path)
	}
	switch {
	case len(added) == 0 && present:
		m.status = "Already in Places"
		return m, nil
	case len(added) == 0:
		m.status = "Only folders can be pinned"
		return m, nil
	}
	if m.pins.save != nil {
		if err := m.pins.save(pinned); err != nil {
			m.status = "Couldn't save the pin: " + err.Error()
			return m, nil
		}
	}
	m.pins.pinned = pinned
	m.placesVersion++
	m.status = "Pinned " + browser.SafeName(filepath.Base(added[0]))
	if len(added) > 1 {
		m.status = fmt.Sprintf("Pinned %d folders", len(added))
	}
	return m, m.loadPlaces(false)
}

// isPinned reports whether dir is one of the pinned folders.
func isPinned(pinned []string, dir string) bool {
	dir = filepath.Clean(dir)
	for _, pin := range pinned {
		if path, ok := config.ExpandPath(pin); ok && path == dir {
			return true
		}
	}
	return false
}

// isBuiltinPlace reports whether dir is shown in the sidebar as one of the
// standard places. Devices don't count: pinning one is allowed.
func (m Model) isBuiltinPlace(dir string) bool {
	identity := filepath.Clean(dir)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		identity = filepath.Clean(resolved)
	}
	for _, row := range m.data.Places {
		if item := row.Item; item != nil && item.Kind != core.Custom && item.Kind != core.Device && item.IdentityPath == identity {
			return true
		}
	}
	return false
}
