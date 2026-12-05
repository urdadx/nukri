package test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/urdadx/nukri/internal/fs/recent"
)

// now is a fixed clock so ages don't depend on when the test runs.
var now = time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

// write creates root/relative, with its folders, modified age before now.
func write(t *testing.T, root, relative string, age time.Duration) string {
	t.Helper()
	path := filepath.Join(root, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(relative), 0o644); err != nil {
		t.Fatal(err)
	}
	modified := now.Add(-age)
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	return path
}

func find(t *testing.T, root string, options recent.Options) recent.Result {
	t.Helper()
	options.Now = now
	result, err := recent.Find(context.Background(), root, options)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// names lists the found files relative to root, in order.
func names(t *testing.T, root string, result recent.Result) []string {
	t.Helper()
	var relatives []string
	for _, file := range result.Files {
		relative, err := filepath.Rel(root, file.Path)
		if err != nil {
			t.Fatal(err)
		}
		relatives = append(relatives, relative)
	}
	return relatives
}

func TestListsFilesChangedWithinTheWeekNewestFirst(t *testing.T) {
	root := t.TempDir()
	write(t, root, "notes.txt", 3*24*time.Hour)
	write(t, root, "Documents/report.pdf", time.Hour)
	write(t, root, "Documents/drafts/idea.md", 2*24*time.Hour)
	write(t, root, "old.txt", 8*24*time.Hour)
	write(t, root, "Documents/ancient.doc", 400*24*time.Hour)

	result := find(t, root, recent.Options{})
	want := []string{"Documents/report.pdf", "Documents/drafts/idea.md", "notes.txt"}
	if got := names(t, root, result); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if result.Truncated {
		t.Fatal("a small tree should not be truncated")
	}
	first := result.Files[0]
	if first.Name != "report.pdf" || first.IsDirectory() || !first.Modified.Equal(now.Add(-time.Hour)) {
		t.Fatalf("unexpected entry %#v", first)
	}
}

func TestLeavesOutFolders(t *testing.T) {
	root := t.TempDir()
	write(t, root, "project/main.go", time.Hour)
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range names(t, root, find(t, root, recent.Options{})) {
		if path != "project/main.go" {
			t.Fatalf("only the file should be listed, got %q", path)
		}
	}
}

func TestSkipsHiddenAndGeneratedFolders(t *testing.T) {
	root := t.TempDir()
	write(t, root, "app/index.js", time.Hour)
	for _, skipped := range []string{
		".cache/thumb.png",
		".config/app/settings.json",
		"app/.git/index",
		".hidden.txt",
		"app/node_modules/left-pad/index.js",
		"py/__pycache__/mod.pyc",
		"py/venv/lib/site.py",
		"go/pkg/mod/cache/download.zip",
		"snap/firefox/common/cache.db",
		"crate/target/debug/crate",
	} {
		write(t, root, skipped, time.Hour)
	}
	write(t, root, "crate/Cargo.toml", 30*24*time.Hour)
	// The same names are kept where they aren't the generated kind.
	write(t, root, "go/src/hello/main.go", time.Hour)
	write(t, root, "photos/snap/beach.jpg", time.Hour)
	write(t, root, "plans/target/q3.md", time.Hour)

	got := names(t, root, find(t, root, recent.Options{}))
	slices.Sort(got)
	want := []string{"app/index.js", "go/src/hello/main.go", "photos/snap/beach.jpg", "plans/target/q3.md"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestKeepsOnlyTheNewestUpToTheLimit(t *testing.T) {
	root := t.TempDir()
	for index := range 25 {
		write(t, root, fmt.Sprintf("file%02d.txt", index), time.Duration(index+1)*time.Minute)
	}
	got := names(t, root, find(t, root, recent.Options{Limit: 3}))
	want := []string{"file00.txt", "file01.txt", "file02.txt"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestDefaultLimitCapsTheList(t *testing.T) {
	root := t.TempDir()
	for index := range recent.DefaultLimit + 20 {
		write(t, root, fmt.Sprintf("many/file%03d.txt", index), time.Duration(index+1)*time.Second)
	}
	result := find(t, root, recent.Options{})
	if len(result.Files) != recent.DefaultLimit {
		t.Fatalf("got %d files, want the default limit %d", len(result.Files), recent.DefaultLimit)
	}
	if result.Files[0].Name != "file000.txt" {
		t.Fatalf("newest file should come first, got %q", result.Files[0].Name)
	}
}

func TestDoesNotFollowSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	target := write(t, outside, "elsewhere/secret.txt", time.Hour)
	write(t, root, "real.txt", time.Hour)
	if err := os.Symlink(filepath.Join(outside, "elsewhere"), filepath.Join(root, "linked-folder")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "linked-file.txt")); err != nil {
		t.Fatal(err)
	}
	// A link back up would loop forever if it were followed.
	if err := os.Symlink(root, filepath.Join(root, "loop")); err != nil {
		t.Fatal(err)
	}
	got := names(t, root, find(t, root, recent.Options{}))
	if !slices.Equal(got, []string{"real.txt"}) {
		t.Fatalf("got %v, want only the real file", got)
	}
}

func TestStopsAtTheScanLimit(t *testing.T) {
	root := t.TempDir()
	for index := range 10 {
		write(t, root, fmt.Sprintf("file%d.txt", index), time.Hour)
	}
	result := find(t, root, recent.Options{ScanLimit: 4})
	if !result.Truncated {
		t.Fatal("a walk past the scan limit should report it was truncated")
	}
	if len(result.Files) != 4 {
		t.Fatalf("got %d files, want the 4 the walk reached", len(result.Files))
	}
}

func TestUnreadableRootIsAnError(t *testing.T) {
	_, err := recent.Find(context.Background(), filepath.Join(t.TempDir(), "missing"), recent.Options{})
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("got %v, want a not-exist error", err)
	}
}

func TestCancelledScanStops(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := recent.Find(ctx, root, recent.Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}
