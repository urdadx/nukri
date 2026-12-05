package test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/urdadx/nukri/internal/config"
	"github.com/urdadx/nukri/internal/config/icons"
	"github.com/urdadx/nukri/internal/core"
	"github.com/urdadx/nukri/internal/fs/places"
)

// Pinned folders come after the built-in places and before the Devices
// section, in the order they were pinned. Missing pins and files are left out.
func TestPinnedFoldersFollowBuiltinPlaces(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, dir := range []string{"alpha", "beta"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "notes.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	pinned := []string{"~/beta", "~/gone", "~/notes.txt", filepath.Join(home, "alpha")}

	rows := places.BuildSidebarRowsFrom(config.UserPlacesConfig(pinned, []string{"Root"}))

	var custom []core.SidebarItem
	sawSection := false
	for _, row := range rows {
		if row.Item == nil {
			sawSection = true
			continue
		}
		item := *row.Item
		switch item.Kind {
		case core.Custom:
			if sawSection {
				t.Fatalf("pin %q came after a section", item.Title)
			}
			custom = append(custom, item)
		case core.Root:
			t.Fatal("hidden Root is still listed")
		case core.Device:
		default:
			if len(custom) > 0 {
				t.Fatalf("built-in %q came after a pin", item.Title)
			}
		}
	}
	if len(custom) != 2 || custom[0].Title != "beta" || custom[1].Title != "alpha" {
		t.Fatalf("pinned rows = %#v, want beta then alpha", custom)
	}
	if custom[0].Path != filepath.Join(home, "beta") || custom[0].Icon != icons.Current().CustomPlace {
		t.Fatalf("pinned row = %#v", custom[0])
	}
}

// Without pins or hidden places the sidebar is the default one.
func TestUserPlacesWithoutSettingsMatchDefaults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	got := places.BuildSidebarRowsFrom(config.UserPlacesConfig(nil, nil))
	want := places.BuildSidebarRows()
	if len(got) != len(want) {
		t.Fatalf("got %d rows, want %d", len(got), len(want))
	}
	for i := range got {
		if (got[i].Item == nil) != (want[i].Item == nil) || got[i].Item != nil && got[i].Item.Path != want[i].Item.Path {
			t.Fatalf("row %d = %#v, want %#v", i, got[i], want[i])
		}
	}
}
