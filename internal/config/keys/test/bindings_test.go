package keys_test

import (
	"testing"

	"github.com/urdadx/nukri/internal/config/keys"
)

func TestCreateArchiveKey(t *testing.T) {
	for _, key := range []string{"C"} {
		action, ok := keys.Resolve(key)
		if !ok || action != keys.ActionCreateArchive {
			t.Fatalf("Resolve(%q) = %v, %v", key, action, ok)
		}
	}
}

func TestNavigationKeys(t *testing.T) {
	for key, want := range map[string]keys.Action{
		"j": keys.ActionDown, "down": keys.ActionDown,
		"k": keys.ActionUp, "enter": keys.ActionOpen,
		"h": keys.ActionParent, "backspace": keys.ActionParent,
		"q": keys.ActionQuit, "ctrl+c": keys.ActionQuit,
		"f": keys.ActionSearch, "shift+tab": keys.ActionPreviousPlace,
		"ctrl+d": keys.ActionPreviewPageDown, "pgup": keys.ActionPreviewPageUp,
	} {
		if action, ok := keys.Resolve(key); !ok || action != want {
			t.Errorf("Resolve(%q) = %v, %v; want %v", key, action, ok, want)
		}
	}
	if _, ok := keys.Resolve("z"); ok {
		t.Error("unbound key resolved to an action")
	}
}

func TestFileActionKeys(t *testing.T) {
	for key, want := range map[string]keys.Action{
		"d": keys.ActionTrash, "delete": keys.ActionTrash,
		"D": keys.ActionDelete, "alt+insert": keys.ActionDelete,
		"a": keys.ActionCreate, "r": keys.ActionRename, "f2": keys.ActionRename,
		"R": keys.ActionEditorRename, "f14": keys.ActionEditorRename,
		"c": keys.ActionCopyPath, "o": keys.ActionOpenDefault, "O": keys.ActionOpenWith,
		"alt+d": keys.ActionFindDuplicates, " ": keys.ActionToggleMark,
	} {
		if action, ok := keys.Resolve(key); !ok || action != want {
			t.Errorf("Resolve(%q) = %v, %v; want %v", key, action, ok, want)
		}
	}
}

func TestTogglePreviewKey(t *testing.T) {
	if action, ok := keys.Resolve("P"); !ok || action != keys.ActionTogglePreview {
		t.Fatalf("Resolve(\"P\") = %v, %v", action, ok)
	}
}

func TestTogglePinKey(t *testing.T) {
	if action, ok := keys.Resolve("b"); !ok || action != keys.ActionTogglePin {
		t.Fatalf("Resolve(\"b\") = %v, %v", action, ok)
	}
}
