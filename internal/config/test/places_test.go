package test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/urdadx/nukri/internal/config"
)

// Saving pins rewrites only the pinned array, even one spread over several
// lines with comments, and keeps everything else in the file.
func TestSavePinnedKeepsTheRestOfTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	original := "# my settings\ntheme = \"nord\"\npinned = [\n  \"~/old\", # [not a bracket]\n  \"/srv/x]\",\n]\npreview = false\nhidden_places = [\"Music\"]\n\n[later]\nkey = 1\n"
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.SavePinned(path, []string{"~/work", "/mnt/data/projects"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	want := "# my settings\ntheme = \"nord\"\npinned = [\"~/work\", \"/mnt/data/projects\"]\npreview = false\nhidden_places = [\"Music\"]\n\n[later]\nkey = 1\n"
	if string(data) != want {
		t.Fatalf("config = %q\nwant     %q", data, want)
	}
	settings, err := config.LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Theme != "nord" || settings.PreviewShown() || !reflect.DeepEqual(settings.HiddenPlaces, []string{"Music"}) {
		t.Fatalf("other settings changed: %#v", settings)
	}
	if !reflect.DeepEqual(settings.Pinned, []string{"~/work", "/mnt/data/projects"}) {
		t.Fatalf("pinned = %q", settings.Pinned)
	}
}

func TestSavePinnedAddsKeyAndRoundTripsOddNames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nukri", "config.toml")
	if err := config.SaveTheme(path, "nord"); err != nil {
		t.Fatal(err)
	}
	pins := []string{`/tmp/say "hi"`, `/tmp/back\slash`, "/tmp/tab\there", "/tmp/ünïcode"}
	if err := config.SavePinned(path, pins); err != nil {
		t.Fatal(err)
	}
	settings, err := config.LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Theme != "nord" || !reflect.DeepEqual(settings.Pinned, pins) {
		t.Fatalf("settings = %#v", settings)
	}
	if err := config.SavePinned(path, nil); err != nil {
		t.Fatal(err)
	}
	if settings, err := config.LoadSettings(path); err != nil || len(settings.Pinned) != 0 || settings.Theme != "nord" {
		t.Fatalf("settings = %#v, err = %v; want no pins", settings, err)
	}
}

func TestExpandPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	tests := map[string]string{
		"~":                   home,
		"~/work":              filepath.Join(home, "work"),
		"~/work/../play/":     filepath.Join(home, "play"),
		"/mnt/data/projects/": "/mnt/data/projects",
	}
	for input, want := range tests {
		if got, ok := config.ExpandPath(input); !ok || got != want {
			t.Errorf("ExpandPath(%q) = %q, %v; want %q", input, got, ok, want)
		}
	}
	for _, input := range []string{"", "work", "~other/work"} {
		if got, ok := config.ExpandPath(input); ok {
			t.Errorf("ExpandPath(%q) = %q; want it rejected", input, got)
		}
	}
}

// Hidden built-ins are dropped, matched by name in any case, and pins follow
// the remaining built-ins in order, titled by folder name.
func TestUserPlacesConfigHidesBuiltinsAndAppendsPins(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	places := config.UserPlacesConfig([]string{"~/work", "relative", "/mnt/data/projects"}, []string{"music", " Trash "})

	var builtins []config.BuiltinPlace
	var pins []config.PlaceEntrySpec
	for _, entry := range places.Entries {
		if entry.Builtin != nil {
			if len(pins) > 0 {
				t.Fatal("a pin came before a built-in place")
			}
			builtins = append(builtins, *entry.Builtin)
			continue
		}
		pins = append(pins, entry)
	}
	want := []config.BuiltinPlace{config.Home, config.Recent, config.Desktop, config.Documents, config.Downloads, config.Pictures, config.Videos, config.Root}
	if !reflect.DeepEqual(builtins, want) {
		t.Fatalf("built-ins = %v, want %v", builtins, want)
	}
	if len(pins) != 2 ||
		pins[0].Title != "work" || pins[0].Path != filepath.Join(home, "work") ||
		pins[1].Title != "projects" || pins[1].Path != "/mnt/data/projects" {
		t.Fatalf("pins = %#v", pins)
	}
	if !places.ShowDevices {
		t.Fatal("devices should still be shown")
	}
}

func TestTogglePinAddsThenRemoves(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := filepath.Join(home, "work")

	pinned, now := config.TogglePin([]string{"/srv"}, work)
	if !now || !reflect.DeepEqual(pinned, []string{"/srv", "~/work"}) {
		t.Fatalf("pin: %q, %v; want ~/work added", pinned, now)
	}
	pinned, now = config.TogglePin(pinned, work+"/")
	if now || !reflect.DeepEqual(pinned, []string{"/srv"}) {
		t.Fatalf("unpin: %q, %v; want ~/work removed", pinned, now)
	}
	// A pin written by hand as an absolute path is matched too.
	pinned, now = config.TogglePin([]string{work}, work)
	if now || len(pinned) != 0 {
		t.Fatalf("unpin absolute: %q, %v", pinned, now)
	}
	// Folders outside home are kept absolute.
	if pinned, _ := config.TogglePin(nil, "/mnt/data"); !reflect.DeepEqual(pinned, []string{"/mnt/data"}) {
		t.Fatalf("pinned = %q", pinned)
	}
	original := []string{"/a", "/b"}
	config.TogglePin(original, "/a")
	if strings.Join(original, ",") != "/a,/b" {
		t.Fatal("TogglePin changed its input")
	}
}

func TestUserPlacesConfigHidesRecent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, entry := range config.UserPlacesConfig(nil, []string{"recent"}).Entries {
		if entry.Builtin != nil && *entry.Builtin == config.Recent {
			t.Fatal("Recent should be hidden by name")
		}
	}
}
