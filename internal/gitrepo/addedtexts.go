// addedtexts.go reads the text of the lines commits add, from the patches git prints.

package gitrepo

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// AddedText is a run of adjacent lines one commit adds to one file.
type AddedText struct {
	// Commit is the commit's full hex name.
	Commit string
	// Path is the file's repository-relative path.
	Path string
	// Line is the 1-based number of the first line in the file as the commit leaves it.
	Line int
	// Text holds the lines, joined by newlines.
	Text string
}

// AddedTexts returns the lines each commit q selects adds, newest commit first.
// A merge commit adds the lines none of its parents holds, and a root commit every line.
// A renamed file adds only the lines the rename changed.
// A line that another selected commit deletes still counts, and a file git takes as binary adds none.
// The attributes a repository tracks hide no file.
func (r *Repo) AddedTexts(q CommitQuery) ([]AddedText, error) {
	args, stdin, err := q.args(false)
	if err != nil {
		return nil, err
	}
	// The empty tree's name depends on the repository's hash, so git is asked for it.
	emptyTree, err := r.runCheckedStdin("", "hash-object", "-t", "tree", "--stdin")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: name the empty tree of %s: %w", r.path, err)
	}
	log := []string{
		"--attr-source=" + strings.TrimSpace(emptyTree), "log", "--no-show-signature", "--root", "--find-renames", "--diff-merges=combined", "--patch", "--unified=0",
		"--no-color", "--no-ext-diff", "--no-textconv", "--submodule=short", "--src-prefix=a/", "--dst-prefix=b/",
		"--format=" + patchCommitPrefix + "%H",
	}
	stdout, err := r.runCheckedStdin(stdin, append(log, args[1:]...)...)
	if err != nil {
		return nil, fmt.Errorf("gitrepo: read the lines commits add in %s: %w", r.path, err)
	}
	return parseAddedTexts(stdout), nil
}

// patchCommitPrefix opens the line that names a commit ahead of its patch.
const patchCommitPrefix = "commit "

// hunkHeaderPattern matches the header of a hunk.
// Its groups are the opening at signs, the old ranges and the start and length of the new range.
var hunkHeaderPattern = regexp.MustCompile(`^(@{2,}) ((?:-\d+(?:,\d+)? )+)\+(\d+)(?:,(\d+))? @{2,}`)

// patchHunk is the part of a hunk not read yet.
type patchHunk struct {
	// oldLeft holds the lines left of each parent's range, and newLeft those of the commit's own.
	oldLeft []int
	newLeft int
	// line is the number of the next line of the commit's own range.
	line int
}

// parseHunkHeader returns the hunk that header opens, and whether header is one.
func parseHunkHeader(header string) (patchHunk, bool) {
	match := hunkHeaderPattern.FindStringSubmatch(header)
	if match == nil {
		return patchHunk{}, false
	}
	// The pattern admits digits alone, and git's line numbers fit an int.
	number := func(digits string) int {
		if digits == "" {
			return 1
		}
		n, _ := strconv.Atoi(digits)
		return n
	}
	hunk := patchHunk{line: number(match[3]), newLeft: number(match[4])}
	for _, old := range strings.Fields(match[2]) {
		_, length, _ := strings.Cut(old, ",")
		hunk.oldLeft = append(hunk.oldLeft, number(length))
	}
	return hunk, true
}

// open reports whether lines of the hunk are left.
func (h *patchHunk) open() bool {
	left := h.newLeft
	for _, old := range h.oldLeft {
		left = max(left, old)
	}
	return left > 0
}

// take reads the hunk's next line, and reports whether the commit adds it over every parent.
// at is the line's number in the commit's own file, and text the line without its markers.
func (h *patchHunk) take(patchLine string) (text string, at int, added bool) {
	width := min(len(h.oldLeft), len(patchLine))
	markers, text := patchLine[:width], patchLine[width:]
	deleted := strings.Contains(markers, "-")
	for i := range h.oldLeft {
		// Git may print an empty context line with no markers.
		marker := byte(' ')
		if i < width {
			marker = markers[i]
		}
		if marker == '-' || (marker == ' ' && !deleted) {
			h.oldLeft[i]--
		}
	}
	if deleted {
		return "", 0, false
	}
	at = h.line
	h.line++
	h.newLeft--
	return text, at, markers == strings.Repeat("+", len(h.oldLeft))
}

// parseAddedTexts parses the patches git log prints, each behind a line naming its commit.
func parseAddedTexts(stdout string) []AddedText {
	var runs []AddedText
	var current AddedText
	var lines []string
	endRun := func() {
		if len(lines) > 0 {
			current.Text = strings.Join(lines, "\n")
			runs = append(runs, current)
			lines = nil
		}
	}
	var hunk patchHunk
	for _, line := range strings.Split(stdout, "\n") {
		if hunk.open() {
			// The marker for a missing newline at the end of a file is no line of it.
			if strings.HasPrefix(line, `\`) {
				continue
			}
			text, at, added := hunk.take(line)
			if !added {
				endRun()
				continue
			}
			if len(lines) == 0 {
				current.Line = at
			}
			lines = append(lines, text)
			continue
		}
		endRun()
		if commit, found := strings.CutPrefix(line, patchCommitPrefix); found {
			current.Commit = commit
		} else if name, found := strings.CutPrefix(line, "+++ "); found {
			current.Path = patchPath(name)
		} else if opened, found := parseHunkHeader(line); found {
			hunk = opened
		}
	}
	endRun()
	return runs
}

// patchPath returns the repository-relative path that name, a patch's name of the new file, stands for.
func patchPath(name string) string {
	// Git ends an unquoted name that holds a space with a tab.
	name = strings.TrimSuffix(name, "\t")
	if unquoted, err := strconv.Unquote(name); err == nil {
		name = unquoted
	}
	return strings.TrimPrefix(name, "b/")
}
