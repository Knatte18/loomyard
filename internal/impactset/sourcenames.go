// sourcenames.go tells the files that a worktree's code names by path, such as a text the compiler takes in.

package impactset

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// literalQuotes are the characters that open and close a string literal in one language or another.
const literalQuotes = "\"'`"

// NamedInSource returns a function that reports whether a code file of worktree names the file at a slash path.
// Paths are relative to worktree, and the named file need not exist.
// isCode tells the code files among those git tracks or leaves untracked.
// A code file names a file by a string literal that holds its path from the code file's directory.
// The literal of `include_str!("../table.md")` is one.
// A literal that holds a slash may lead to it from any directory above the code file too.
// A bare file name counts from the code file's own directory alone.
// A `//go:embed` pattern that matches the file names it as well.
// The code is read once, at the first call.
func NamedInSource(worktree string, isCode func(rel string) bool) func(rel string) (bool, error) {
	read := sync.OnceValues(func() (map[string]string, error) { return readCode(worktree, isCode) })
	return func(rel string) (bool, error) {
		texts, err := read()
		if err != nil {
			return false, err
		}
		for file, text := range texts {
			if embedsFile(path.Dir(file), text, rel) || literalNamesFile(path.Dir(file), text, rel) {
				return true, nil
			}
		}
		return false, nil
	}
}

// readCode returns the text of each code file of worktree, by its worktree-relative slash path.
// It leaves out links and files too large to be code.
func readCode(worktree string, isCode func(rel string) bool) (map[string]string, error) {
	files, err := gitrepo.New(worktree).Files(gitrepo.FileQuery{Tracked: true, Untracked: true})
	if err != nil {
		return nil, err
	}
	texts := map[string]string{}
	for _, rel := range files {
		if !isCode(rel) {
			continue
		}
		file := filepath.Join(worktree, filepath.FromSlash(rel))
		info, err := os.Lstat(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > maxReadBytes {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		texts[rel] = string(data)
	}
	return texts, nil
}

// embedsFile reports whether a `//go:embed` pattern in text, the code of a file in dir, matches the file rel.
func embedsFile(dir, text, rel string) bool {
	below := rel
	if dir != "." {
		var inside bool
		if below, inside = strings.CutPrefix(rel, dir+"/"); !inside {
			return false
		}
	}
	return strings.Contains(text, goEmbedDirective) &&
		slices.ContainsFunc(EmbedPatterns([]byte(text)), func(pattern EmbedPattern) bool { return pattern.Matches(below) })
}

// literalNamesFile reports whether a string literal in text, the code of a file in dir, leads to the file rel.
func literalNamesFile(dir, text, rel string) bool {
	base := path.Base(rel)
	for from := 0; ; {
		at := strings.Index(text[from:], base)
		if at < 0 {
			return false
		}
		start, end := from+at, from+at+len(base)
		from = end
		opening := strings.LastIndexAny(text[:start], literalQuotes+"\n")
		// A bundler's import may add a query to the path, as in `./table.md?raw`.
		if opening < 0 || text[opening] == '\n' || end == len(text) || !strings.ContainsRune(literalQuotes+"?", rune(text[end])) {
			continue
		}
		literal := strings.ReplaceAll(strings.ReplaceAll(text[opening+1:end], `\\`, "/"), `\`, "/")
		if path.Join(dir, literal) == rel || strings.Contains(literal, "/") && leadsFromAbove(dir, literal, rel) {
			return true
		}
	}
}

// leadsFromAbove reports whether literal leads to rel from a directory above dir.
func leadsFromAbove(dir, literal, rel string) bool {
	for dir != "." {
		dir = path.Dir(dir)
		if path.Join(dir, literal) == rel {
			return true
		}
	}
	return false
}
