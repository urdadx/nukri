package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

// Settings is the user's config.toml.
type Settings struct {
	Theme string `toml:"theme"`
	// Preview is whether the preview pane is shown; nil when never set.
	Preview *bool `toml:"preview"`
	// Pinned are folders added to Places after the built-in ones; ~ is the
	// home folder.
	Pinned []string `toml:"pinned"`
	// HiddenPlaces names built-in places to leave out, such as "Music".
	HiddenPlaces []string `toml:"hidden_places"`
}

// PreviewShown reports whether the preview pane starts shown: yes unless the
// user turned it off.
func (s Settings) PreviewShown() bool { return s.Preview == nil || *s.Preview }

// LoadSettings reads config.toml at path. A missing file gives empty settings.
func LoadSettings(path string) (Settings, error) {
	var settings Settings
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return settings, fmt.Errorf("read config: %w", err)
	}
	if _, err := toml.Decode(string(data), &settings); err != nil {
		return settings, fmt.Errorf("parse %s: %w", path, err)
	}
	return settings, nil
}

// SaveTheme records name as the theme in config.toml at path.
func SaveTheme(path, name string) error {
	return saveSetting(path, "theme", fmt.Sprintf("%q", name))
}

// SavePreview records whether the preview pane is shown in config.toml at path.
func SavePreview(path string, shown bool) error {
	return saveSetting(path, "preview", fmt.Sprint(shown))
}

// SavePinned records the folders pinned to Places in config.toml at path.
func SavePinned(path string, pinned []string) error {
	quoted := make([]string, len(pinned))
	for i, pin := range pinned {
		quoted[i] = tomlString(pin)
	}
	return saveSetting(path, "pinned", "["+strings.Join(quoted, ", ")+"]")
}

// tomlString quotes s as a TOML basic string. Go's %q isn't used because its
// \x escapes aren't valid TOML, and folder names can hold odd characters.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

/*
saveSetting sets key to value, a TOML value, in config.toml at path. Only that
key's line is rewritten, so the rest of the file (comments included) is left
alone; an array the user spread over several lines is replaced whole. A new key
goes first, ahead of any table. The file and its folder are created when
missing.
*/
func saveSetting(path, key, value string) error {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read config: %w", err)
	}
	text := string(data)
	keyStart := regexp.MustCompile(`(?m)^[ \t]*` + regexp.QuoteMeta(key) + `[ \t]*=`)
	line := key + " = " + value
	var updated string
	if found := keyStart.FindStringIndex(text); found != nil {
		updated = text[:found[0]] + line + text[valueEnd(text, found[1]):]
	} else {
		updated = line + "\n" + text
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".config.toml.tmp-*")
	if err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	_, err = file.WriteString(updated)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return fmt.Errorf("save config: %w", err)
	}
	return nil
}

/*
valueEnd returns where the value starting at start ends in text: the end of its
line, or for an array written over several lines, the end of the line that
closes it. Brackets inside strings and comments don't count.
*/
func valueEnd(text string, start int) int {
	depth := 0
	for i := start; i < len(text); i++ {
		switch text[i] {
		case '[':
			depth++
		case ']':
			depth--
		case '"', '\'':
			// Skip to the closing quote; a backslash escapes in "..." only.
			quote := text[i]
			for i++; i < len(text) && text[i] != quote && text[i] != '\n'; i++ {
				if quote == '"' && text[i] == '\\' && i+1 < len(text) && text[i+1] != '\n' {
					i++
				}
			}
			if i < len(text) && text[i] == '\n' {
				i--
			}
		case '#':
			for i+1 < len(text) && text[i+1] != '\n' {
				i++
			}
		case '\n':
			if depth <= 0 {
				return i
			}
		}
	}
	return len(text)
}
