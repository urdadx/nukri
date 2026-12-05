/*
Package recent finds the files under a folder, normally the home folder, that
were added or changed lately, for the sidebar's Recent place. Linux has no
cheap system-wide record of recent files, so it walks the tree, and keeps that
walk small: it skips hidden and generated folders, never follows symlinks, and
stops after a fixed number of entries.
*/
package recent

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/urdadx/nukri/internal/core"
	"github.com/urdadx/nukri/internal/fs/walk"
)

const (
	// DefaultMaxAge is how far back Recent looks. A week covers what someone
	// was working on lately without filling the list with everything they own.
	DefaultMaxAge = 7 * 24 * time.Hour
	// DefaultLimit is the most files Recent lists; beyond a couple of hundred,
	// a list ordered by time stops being quicker than browsing.
	DefaultLimit = 200
	// DefaultScanLimit is the most entries one walk visits, the same budget
	// fuzzy find uses, so a huge home ends the walk in seconds instead of
	// keeping the disk busy.
	DefaultScanLimit = 200_000
)

/*
skippedFolders are visible folders full of files tools write, not people:
package caches and virtual environments that change all the time and would
crowd out what the user touched. Hidden folders, such as .git and .cache, are
already skipped by the walk.
*/
var skippedFolders = map[string]struct{}{
	"node_modules":     {},
	"bower_components": {},
	"__pycache__":      {},
	"site-packages":    {},
	"venv":             {},
}

// skippedRootFolders are the same kind of folders, but only where tools put
// them at the top of the home folder: Go's module cache and snap app data.
var skippedRootFolders = map[string]struct{}{
	filepath.Join("go", "pkg"): {},
	"snap":                     {},
}

// Options tunes a scan. Zero values take the defaults.
type Options struct {
	MaxAge    time.Duration
	Limit     int
	ScanLimit int
	// Now is the time the age is measured from; zero means time.Now.
	Now time.Time
}

// Result is what a scan found.
type Result struct {
	// Files are the recent files, newest first.
	Files []core.Entry
	// Truncated reports that the walk stopped at the scan limit, so older
	// parts of a big tree may hold recent files that weren't seen.
	Truncated bool
}

/*
Find lists the regular files under root changed within the max age, newest
first, at most the limit. Symlinks are left out, even to files, so a file shows
once, under its real folder. It stops early when ctx is cancelled.
*/
func Find(ctx context.Context, root string, options Options) (Result, error) {
	if options.MaxAge <= 0 {
		options.MaxAge = DefaultMaxAge
	}
	if options.Limit <= 0 {
		options.Limit = DefaultLimit
	}
	if options.ScanLimit <= 0 {
		options.ScanLimit = DefaultScanLimit
	}
	if options.Now.IsZero() {
		options.Now = time.Now()
	}
	cutoff := options.Now.Add(-options.MaxAge)

	var result Result
	scanned := 0
	err := walk.Tree(root, func(path string, entry fs.DirEntry) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if scanned >= options.ScanLimit {
			result.Truncated = true
			return fs.SkipAll
		}
		scanned++
		if entry.IsDir() {
			if skipFolder(root, path, entry.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil // symlinks, sockets, pipes and devices
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().Before(cutoff) {
			return nil
		}
		result.Files = append(result.Files, core.Entry{
			Name: entry.Name(), Path: path, Kind: core.File, Size: info.Size(),
			Modified: info.ModTime(), NameKey: strings.ToLower(entry.Name()),
		})
		// Trim now and then rather than per file, so a burst of recent files,
		// like a fresh build, can't grow the list without bound.
		if len(result.Files) >= options.Limit*4 {
			result.Files = newestFirst(result.Files, options.Limit)
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	result.Files = newestFirst(result.Files, options.Limit)
	return result, nil
}

// newestFirst sorts files by modified time, newest first, and keeps limit.
// Equal times fall back to the path so the order is stable between scans.
func newestFirst(files []core.Entry, limit int) []core.Entry {
	slices.SortFunc(files, func(left, right core.Entry) int {
		if order := right.Modified.Compare(left.Modified); order != 0 {
			return order
		}
		return strings.Compare(left.Path, right.Path)
	})
	if len(files) > limit {
		files = slices.Clip(files[:limit])
	}
	return files
}

/*
skipFolder reports whether a folder holds generated files Recent should leave
out. "target" is too common a name to skip everywhere, so it is skipped only
next to a Cargo.toml, where Rust builds into it.
*/
func skipFolder(root, path, name string) bool {
	if _, ok := skippedFolders[name]; ok {
		return true
	}
	if relative, err := filepath.Rel(root, path); err == nil {
		if _, ok := skippedRootFolders[relative]; ok {
			return true
		}
	}
	if name == "target" {
		_, err := os.Lstat(filepath.Join(filepath.Dir(path), "Cargo.toml"))
		return err == nil
	}
	return false
}
