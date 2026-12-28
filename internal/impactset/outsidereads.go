// outsidereads.go finds what the files of one folder of a worktree name outside that folder.

package impactset

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// maxReadBytes is the size above which a file is taken for data that names no path.
const maxReadBytes = 2 << 20

// parentSegment is the path segment that names the folder above.
const parentSegment = ".."

var (
	// pathWord matches one run of the characters a path is written with, with slashes of either kind.
	pathWord = regexp.MustCompile(`[\w.@+~/\\-]+`)
	// literalJoin matches what stands between two string literals that a call or an operator joins to one path.
	literalJoin = regexp.MustCompile("[\"'`]\\s*[,/+]\\s*[\"'`]")
)

// RunText is the text of a command and the worktree-relative slash directory it runs in.
type RunText struct {
	Dir  string
	Text string
}

// OutsideReads is what the files of a folder, and the commands run for it, name outside the folder.
// The zero value names nothing.
type OutsideReads struct {
	// everything means a path leads out of the worktree, so what it names is unknown.
	everything bool
	folders    []string
	files      map[string]bool
	// tails are the ends of the paths that name nothing on disk, which may start from another directory at run time.
	tails []string
	texts []string
}

// Names reports whether a path names the file at the worktree-relative slash path rel, or a folder that holds it.
func (r OutsideReads) Names(rel string) bool {
	return r.everything || r.files[rel] ||
		slices.ContainsFunc(r.folders, func(folder string) bool { return UnderFolder(folder, rel) }) ||
		slices.ContainsFunc(r.tails, func(tail string) bool { return strings.Contains("/"+rel, "/"+tail) })
}

// NamesBase reports whether any text holds the base name of the slash path rel.
// It finds a file whose path is put together at run time.
func (r OutsideReads) NamesBase(rel string) bool {
	return slices.ContainsFunc(r.texts, func(text string) bool { return strings.Contains(text, path.Base(rel)) })
}

// UnderFolder reports whether the slash path rel is folder or lies in it, both relative to the same directory.
func UnderFolder(folder, rel string) bool {
	return folder == "." || rel == folder || strings.HasPrefix(rel, folder+"/")
}

// FindOutsideReads returns what folder names outside itself.
// folder is a clean, worktree-relative slash path.
// It reads the files git tracks or leaves untracked there, and runs, the commands run for the folder.
// A folder those name is read the same way, so what it names counts too.
// skips tells which files name nothing that counts.
// A path in a file counts when it holds a `..` segment, and a path in a command also when it exists.
func FindOutsideReads(worktree, folder string, runs []RunText, skips func(rel string) bool) (OutsideReads, error) {
	search := outsideSearch{worktree: worktree, folder: folder, reads: OutsideReads{files: map[string]bool{}}, pending: []string{folder}}
	for _, run := range runs {
		search.reads.texts = append(search.reads.texts, run.Text)
		search.addPaths(run.Dir, run.Text, true)
	}
	for len(search.pending) > 0 && !search.reads.everything {
		next := search.pending[0]
		search.pending = search.pending[1:]
		if err := search.readFolder(next, skips); err != nil {
			return OutsideReads{}, err
		}
	}
	return search.reads, nil
}

// outsideSearch is a search under way: what it found so far, and the folders it still has to read.
type outsideSearch struct {
	worktree string
	folder   string
	reads    OutsideReads
	pending  []string
}

// readFolder adds what the files of the worktree-relative folder name.
func (s *outsideSearch) readFolder(folder string, skips func(rel string) bool) error {
	listed, err := gitexec.Run([]string{"ls-files", "--cached", "--others", "--exclude-standard", "-z", "--", folder}, s.worktree)
	if err != nil {
		return fmt.Errorf("impactset: list the files of %s: %w", folder, err)
	}
	for _, rel := range strings.Split(listed, "\x00") {
		if rel == "" || skips(rel) {
			continue
		}
		file := filepath.Join(s.worktree, filepath.FromSlash(rel))
		info, err := os.Lstat(file)
		switch {
		case os.IsNotExist(err):
			continue
		case err != nil:
			return fmt.Errorf("impactset: read %s: %w", rel, err)
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(file)
			if err != nil {
				return fmt.Errorf("impactset: read %s: %w", rel, err)
			}
			s.addPaths(path.Dir(rel), target, false)
			continue
		case !info.Mode().IsRegular() || info.Size() > maxReadBytes:
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("impactset: read %s: %w", rel, err)
		}
		if bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		text := string(data)
		s.reads.texts = append(s.reads.texts, text)
		s.addPaths(path.Dir(rel), text, false)
	}
	return nil
}

// addPaths adds the paths text names, read from the worktree-relative directory dir.
// inCommand adds a path with no `..` segment too, when it exists.
func (s *outsideSearch) addPaths(dir, text string, inCommand bool) {
	joined := literalJoin.ReplaceAllString(text, "/")
	for _, span := range pathWord.FindAllStringIndex(joined, -1) {
		word := strings.ReplaceAll(joined[span[0]:span[1]], `\`, "/")
		climbs := slices.Contains(strings.Split(word, "/"), parentSegment)
		if word == parentSegment && !inCommand && !standsAlone(joined, span) {
			continue
		}
		if climbs || inCommand {
			s.addPath(dir, word, climbs)
		}
	}
}

// standsAlone reports whether the word at span of text is a value: in quotes, or the last word of its line.
// Such a `..` names a folder, where one between two operands is a range.
func standsAlone(text string, span []int) bool {
	if span[0] > 0 && strings.ContainsRune("\"'`", rune(text[span[0]-1])) {
		return true
	}
	return span[1] == len(text) || text[span[1]] == '\n' || text[span[1]] == '\r'
}

// addPath adds the path word names from the worktree-relative directory dir.
// A path that names nothing on disk counts only when it climbs.
func (s *outsideSearch) addPath(dir, word string, climbs bool) {
	target := path.Join(dir, word)
	if target == parentSegment || strings.HasPrefix(target, parentSegment+"/") {
		s.reads.everything = true
		return
	}
	if UnderFolder(s.folder, target) {
		return
	}
	info, err := os.Stat(filepath.Join(s.worktree, filepath.FromSlash(target)))
	switch {
	case err == nil && info.IsDir():
		s.addFolder(target)
	case err == nil:
		s.addFile(target)
	case climbs:
		s.addFile(target)
		tail := word[strings.LastIndex(word, parentSegment)+len(parentSegment):]
		if tail = strings.Trim(tail, "/"); tail != "" {
			s.reads.tails = append(s.reads.tails, tail)
		}
	}
}

// addFile adds the file at target, with its folder unless that folder holds the searched one.
func (s *outsideSearch) addFile(target string) {
	s.reads.files[target] = true
	if holder := path.Dir(target); !UnderFolder(holder, s.folder) {
		s.addFolder(holder)
	}
}

// addFolder adds folder, and has its files read too unless it holds the searched folder.
func (s *outsideSearch) addFolder(folder string) {
	if slices.ContainsFunc(s.reads.folders, func(held string) bool { return UnderFolder(held, folder) }) {
		return
	}
	s.reads.folders = append(s.reads.folders, folder)
	if !UnderFolder(folder, s.folder) {
		s.pending = append(s.pending, folder)
	}
}
