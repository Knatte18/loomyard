// broadtouches.go finds the touches that name a directory while the entry's body names files inside it.
// Such an entry overlaps every task that changes a file of the directory.

package boardengine

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// fileExtension matches the extension of a path read as a file.
// It is lower-case, so a package-qualified name such as `internal/board.Open` reads as no file.
var fileExtension = regexp.MustCompile(`^\.[a-z0-9]+$`)

// bodyPath captures a relative slash-separated path in a body.
// The character before the path keeps out URLs, absolute paths and paths under a home directory.
var bodyPath = regexp.MustCompile(`(?:^|[^\w./:~@-])((?:[\w.@+-]+/)+[\w.@+-]+)`)

// namesFile reports whether the slash-separated path p reads as a file, by the extension of its last element.
func namesFile(p string) bool {
	extension := path.Ext(p)
	return extension != path.Base(p) && fileExtension.MatchString(extension)
}

// BroadTouch is one directory in an entry's touches whose files the entry's body names.
type BroadTouch struct {
	// Task is the entry's slug.
	Task      string
	Directory string
	// Files are the files under Directory the body names and the touches lack, in the body's order.
	Files []string
}

// addedBroadTouches returns the broad touches one write leaves on the entries it made or changed the body or touches of.
// before holds the entries as loaded and after the entries as the write left them.
// A done entry has none.
func addedBroadTouches(before, after []Task) []BroadTouch {
	loaded := tasksBySlug(before)
	var broad []BroadTouch
	for _, task := range after {
		former, existed := loaded[task.Slug]
		if len(task.Touches) == 0 || isDone(task) ||
			(existed && former.Body == task.Body && slices.Equal(former.Touches, task.Touches)) {
			continue
		}
		named := filesNamedIn(task.Body)
		for _, directory := range task.Touches {
			if namesFile(directory) {
				continue
			}
			var inside []string
			for _, file := range named {
				if pathUnder(file, directory) && !slices.Contains(task.Touches, file) {
					inside = append(inside, file)
				}
			}
			if len(inside) > 0 {
				broad = append(broad, BroadTouch{Task: task.Slug, Directory: directory, Files: inside})
			}
		}
	}
	return broad
}

// filesNamedIn returns the relative file paths body names, cleaned, each once in the body's order.
func filesNamedIn(body string) []string {
	var files []string
	for _, match := range bodyPath.FindAllStringSubmatch(body, -1) {
		file := path.Clean(strings.TrimRight(match[1], "."))
		if namesFile(file) && !slices.Contains(files, file) {
			files = append(files, file)
		}
	}
	return files
}
