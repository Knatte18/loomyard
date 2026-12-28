// editfiles.go runs a mechanical edit of a text over the files that paths and globs name.

package rewriteengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
)

// notUTF8 is the refusal of a text that is not UTF-8.
const notUTF8 = "the file is not UTF-8 text"

// globEscaper puts a backslash before each character a glob pattern reads as more than itself.
var globEscaper = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`)

// Place is a line of a file.
type Place struct {
	Path string `json:"path"`
	// Line counts from 1.
	Line int    `json:"line_number"`
	Text string `json:"text"`
}

// TextEdit is what a mechanical edit makes of one text.
type TextEdit struct {
	// Text is the new text, and empty when Refusal is set.
	Text string
	// Refusal says why the text must stay as it is, and is empty when it need not.
	Refusal string
	// Doubtful and Skipped hold the places the edit left as written, without a path:
	// those it could not judge, and those it was told to leave.
	Doubtful, Skipped []Place
}

// RefusedFile is a file an edit left untouched, and why.
type RefusedFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// FileEdits is what a mechanical edit did to a set of files.
type FileEdits struct {
	// Changed names each file whose text the edit changes.
	Changed []string
	// Unchanged is the number of files the edit had nothing to change in.
	Unchanged         int
	Refused           []RefusedFile
	Doubtful, Skipped []Place
}

// EditFiles runs edit on each file that patterns name.
// A pattern is a path or a glob, and a relative one starts from the absolute path dir.
// With dryRun set it writes nothing, and the result says what it would have changed.
// It edits a file that several patterns or links name once, and keeps each file's mode.
// A file it cannot read or write is refused, and the others are still edited.
func EditFiles(dir string, patterns []string, dryRun bool, edit func(content string) TextEdit) (FileEdits, error) {
	paths, err := expand(dir, patterns)
	if err != nil {
		return FileEdits{}, err
	}
	var edits FileEdits
	for _, path := range paths {
		name := path
		if relative, err := filepath.Rel(dir, path); err == nil {
			name = relative
		}
		changed, result, err := editFile(path, dryRun, edit)
		if err != nil {
			result = TextEdit{Refusal: err.Error()}
		}
		switch {
		case result.Refusal != "":
			edits.Refused = append(edits.Refused, RefusedFile{Path: name, Reason: result.Refusal})
		case changed:
			edits.Changed = append(edits.Changed, name)
		default:
			edits.Unchanged++
		}
		edits.Doubtful = append(edits.Doubtful, inFile(name, result.Doubtful)...)
		edits.Skipped = append(edits.Skipped, inFile(name, result.Skipped)...)
	}
	return edits, nil
}

// inFile returns places with path as the path of each.
func inFile(path string, places []Place) []Place {
	for i := range places {
		places[i].Path = path
	}
	return places
}

// expand returns the absolute path of each file that patterns name from dir, each file once.
// A directory that a glob matches is left out.
// A directory that a pattern names outright, and a path that leads to no file, are returned as named.
func expand(dir string, patterns []string) ([]string, error) {
	var paths []string
	taken := map[string]bool{}
	for _, pattern := range patterns {
		absolute, glob := pattern, pattern
		if !filepath.IsAbs(pattern) {
			absolute = filepath.Join(dir, pattern)
			glob = filepath.Join(globDirectory(dir), pattern)
		}
		matches := []string{absolute}
		_, err := os.Lstat(absolute)
		literal := err == nil
		if !literal {
			if matches, err = filepath.Glob(glob); err != nil {
				return nil, fmt.Errorf("read the glob %q: %w", pattern, err)
			}
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("%q names no file; no file was changed", pattern)
		}
		for _, match := range matches {
			target, err := filepath.EvalSymlinks(match)
			var info os.FileInfo
			if err == nil {
				info, err = os.Stat(target)
			}
			switch {
			case err != nil || info.IsDir() && literal:
				// Reading such a path fails, which refuses it alone and leaves the other files to be edited.
				target = match
			case info.IsDir():
				continue
			}
			if !taken[target] {
				taken[target] = true
				paths = append(paths, match)
			}
		}
	}
	return paths, nil
}

// globDirectory returns the glob pattern that matches the directory dir and no other.
func globDirectory(dir string) string {
	// A pattern has no escape where the backslash separates path elements.
	if filepath.Separator == '\\' {
		return dir
	}
	return globEscaper.Replace(dir)
}

// editFile runs edit on the file at path and reports whether the edit changes the text.
// It writes the new text unless dryRun is set.
func editFile(path string, dryRun bool, edit func(content string) TextEdit) (changed bool, result TextEdit, err error) {
	// The write replaces the file, which would turn a link into a file of its own.
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false, TextEdit{}, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return false, TextEdit{}, err
	}
	content, err := os.ReadFile(target)
	if err != nil {
		return false, TextEdit{}, err
	}
	result = edit(string(content))
	if result.Refusal != "" || result.Text == string(content) {
		return false, result, nil
	}
	if !dryRun {
		err = fsx.AtomicWriteInExistingDir(target, []byte(result.Text), info.Mode())
	}
	return true, result, err
}
