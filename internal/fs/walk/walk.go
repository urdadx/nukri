/*
Package walk visits a folder tree the way nukri's background scans see it:
breadth first, so nearby entries come before deep ones, with hidden entries
skipped and symlinked folders listed but never entered, so a link loop or a
link out to a huge tree can't run a scan away.
*/
package walk

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

/*
Tree calls visit for every non-hidden entry under root. visit returns
fs.SkipDir to not enter a folder, fs.SkipAll to stop the walk, or nil to go on.
Folders that can't be read are skipped, except root itself, whose read error is
returned so the caller can say why nothing was found.
*/
func Tree(root string, visit func(path string, entry fs.DirEntry) error) error {
	queue := []string{root}
	// Walk the queue with a cursor rather than re-slicing, which would keep the
	// whole backing array alive. Entries come in directory order; callers that
	// care about order sort what they collect.
	for next := 0; next < len(queue); next++ {
		directory := queue[next]
		queue[next] = ""
		entries, err := os.ReadDir(directory)
		if err != nil {
			if next == 0 {
				return err
			}
			continue
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			path := filepath.Join(directory, entry.Name())
			switch err := visit(path, entry); err {
			case nil:
				if entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
					queue = append(queue, path)
				}
			case fs.SkipDir:
			case fs.SkipAll:
				return nil
			default:
				return err
			}
		}
	}
	return nil
}
