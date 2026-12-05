// Package config defines the places shown by the file browser.
package config

import (
	"os"
	"path/filepath"
	"strings"
)

type PlacesConfig struct {
	ShowDevices bool
	Entries     []PlaceEntrySpec
}

func DefaultPlacesConfig() PlacesConfig {
	return PlacesConfig{
		ShowDevices: true,
		Entries: []PlaceEntrySpec{
			builtinPlaceEntry(Home),
			builtinPlaceEntry(Recent),
			builtinPlaceEntry(Desktop),
			builtinPlaceEntry(Documents),
			builtinPlaceEntry(Downloads),
			builtinPlaceEntry(Pictures),
			builtinPlaceEntry(Music),
			builtinPlaceEntry(Videos),
			builtinPlaceEntry(Root),
			builtinPlaceEntry(Trash),
		},
	}
}

type BuiltinPlace int

const (
	Home BuiltinPlace = iota
	Desktop
	Documents
	Downloads
	Pictures
	Music
	Videos
	Root
	Trash
	Recent
)

type PlaceEntrySpec struct {
	Builtin *BuiltinPlace
	Title   string
	Path    string
	Icon    string
}

func builtinPlaceEntry(place BuiltinPlace) PlaceEntrySpec {
	return PlaceEntrySpec{Builtin: &place}
}

// builtinNames are the names hidden_places uses for the built-in places. They
// stay in English even when a folder like Desktop has a localized name.
var builtinNames = map[BuiltinPlace]string{
	Home: "Home", Recent: "Recent", Desktop: "Desktop", Documents: "Documents", Downloads: "Downloads",
	Pictures: "Pictures", Music: "Music", Videos: "Videos", Root: "Root", Trash: "Trash",
}

/*
UserPlacesConfig is the default places without the built-ins named in hidden,
followed by the pinned folders in the order they were pinned. Pins that aren't
absolute paths, even after expanding ~, are ignored.
*/
func UserPlacesConfig(pinned, hidden []string) PlacesConfig {
	places := DefaultPlacesConfig()
	entries := make([]PlaceEntrySpec, 0, len(places.Entries)+len(pinned))
	for _, entry := range places.Entries {
		if entry.Builtin != nil && containsFold(hidden, builtinNames[*entry.Builtin]) {
			continue
		}
		entries = append(entries, entry)
	}
	for _, pin := range pinned {
		if path, ok := ExpandPath(pin); ok {
			entries = append(entries, PlaceEntrySpec{Title: filepath.Base(path), Path: path})
		}
	}
	places.Entries = entries
	return places
}

// ExpandPath turns a path from config.toml into a clean absolute path, with a
// leading ~ standing for the home folder. It reports false for anything else,
// since a relative path would depend on where nukri was started.
func ExpandPath(path string) (string, bool) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~"))
	}
	if !filepath.IsAbs(path) {
		return "", false
	}
	return filepath.Clean(path), true
}

/*
TogglePin unpins dir when one of pinned already points at it, and pins it
otherwise. It returns the new list and whether dir is now pinned; pinned itself
is left untouched. A new pin inside the home folder is written with ~, so the
config file stays readable and works under another home.
*/
func TogglePin(pinned []string, dir string) ([]string, bool) {
	dir = filepath.Clean(dir)
	kept := make([]string, 0, len(pinned)+1)
	for _, pin := range pinned {
		if path, ok := ExpandPath(pin); !ok || path != dir {
			kept = append(kept, pin)
		}
	}
	if len(kept) < len(pinned) {
		return kept, false
	}
	pin := dir
	if home, err := os.UserHomeDir(); err == nil {
		if rel, err := filepath.Rel(home, dir); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, "../") {
			pin = "~/" + rel
		}
	}
	return append(kept, pin), true
}

func containsFold(names []string, name string) bool {
	for _, candidate := range names {
		if strings.EqualFold(strings.TrimSpace(candidate), name) {
			return true
		}
	}
	return false
}
