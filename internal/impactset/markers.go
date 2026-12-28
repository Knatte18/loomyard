// markers.go finds the top-level tests that carry a `//lym:` marker in the `_test.go` files of package directories.

package impactset

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const testtimingKeepTag = "//testtiming:keep"

// marker is one kind of `//lym:` line that marks a test.
type marker struct {
	// text is what a line of the marker opens with.
	text string
	// takesArguments means arguments may follow the text after a space or a tab.
	takesArguments bool
	// misplaced says what is wrong with a line that marks no top-level test, and the way forward.
	misplaced string
}

// argumentMarker returns the marker that opens with text and takes arguments.
// relation ties the test to the marker in the way forward, such as "it scopes".
func argumentMarker(text, relation string) marker {
	return marker{text: text, takesArguments: true, misplaced: fmt.Sprintf("is not in the comment block directly above a top-level func Test line; "+
		"way forward: move the `%s` line into the comment block directly above the `func Test…` line of the test %s", text, relation)}
}

// isLine reports whether a comment is a line of the marker, with or without the arguments it takes.
func (m marker) isLine(comment string) bool {
	rest, found := strings.CutPrefix(comment, m.text)
	return found && (rest == "" || m.takesArguments && (rest[0] == ' ' || rest[0] == '\t'))
}

// placedMarker is a marker line that marks a top-level test.
type placedMarker struct {
	// line is the line's number in its file.
	line int
	// text is the whole comment, and arguments the words after the marker.
	text      string
	arguments []string
}

// testFile is a parsed `_test.go` file of a package directory.
type testFile struct {
	// dir is the package directory and rel the file, both worktree-relative and slash-separated.
	dir, rel string
	fset     *token.FileSet
	syntax   *ast.File
}

// parseTestFile parses the file called name in the package directory dir of worktree.
// A file the parser rejects gives a *GuardScanError.
func parseTestFile(worktree, dir, name string) (testFile, error) {
	file := testFile{dir: dir, rel: dir + "/" + name, fset: token.NewFileSet()}
	if dir == "." {
		file.rel = name
	}
	syntax, err := parser.ParseFile(file.fset, filepath.Join(worktree, filepath.FromSlash(file.rel)), nil, parser.ParseComments)
	if err != nil {
		parseLine := 0
		var positions scanner.ErrorList
		if errors.As(err, &positions) && len(positions) > 0 {
			parseLine = positions[0].Pos.Line
		}
		return testFile{}, &GuardScanError{File: file.rel, Kind: GuardParse, Line: parseLine, message: fmt.Sprintf("impactset: parse %s: %v", file.rel, err)}
	}
	file.syntax = syntax
	return file, nil
}

// scanError returns the failure of kind at line of the file, whose text message ends.
func (f testFile) scanError(kind GuardScanKind, line int, message string) error {
	return &GuardScanError{File: f.rel, Kind: kind, Line: line, message: fmt.Sprintf("impactset: %s:%d: %s", f.rel, line, message)}
}

// eachMarkedTest calls mark once per top-level test that m marks, in file order, with the lines that mark it.
// The first error of mark ends the scan and is returned.
// A line of m that marks no top-level test is an error too, returned once every marked test has passed mark.
func (f testFile) eachMarkedTest(m marker, mark func(test string, placed []placedMarker) error) error {
	marks := map[*ast.Comment]bool{}
	for _, decl := range f.syntax.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Doc == nil || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") {
			continue
		}
		var placed []placedMarker
		for i, comment := range fn.Doc.List {
			if !m.isLine(comment.Text) || !onlyDirectiveLinesAfter(fn.Doc.List[i+1:]) {
				continue
			}
			marks[comment] = true
			placed = append(placed, placedMarker{
				line: f.fset.Position(comment.Pos()).Line, text: comment.Text,
				arguments: strings.Fields(strings.TrimPrefix(comment.Text, m.text)),
			})
		}
		if len(placed) == 0 {
			continue
		}
		if err := mark(fn.Name.Name, placed); err != nil {
			return err
		}
	}

	for _, group := range f.syntax.Comments {
		for _, comment := range group.List {
			if m.isLine(comment.Text) && !marks[comment] {
				return f.scanError(GuardMisplaced, f.fset.Position(comment.Pos()).Line, m.text+" "+m.misplaced)
			}
		}
	}
	return nil
}

// findMarkedTests returns, per directory of dirs, the tests inFile finds in its `_test.go` files, sorted by name.
// dirs are worktree-relative and slash-separated.
// A directory that holds such a file has an entry even when no test of it is marked.
func findMarkedTests[T any](worktree string, dirs []string, name func(test T) string, inFile func(file testFile) ([]T, error)) (map[string][]T, error) {
	marked := map[string][]T{}
	for _, dir := range dirs {
		entries, err := os.ReadDir(filepath.Join(worktree, filepath.FromSlash(dir)))
		if err != nil {
			return nil, fmt.Errorf("impactset: read %s: %w", dir, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			file, err := parseTestFile(worktree, dir, entry.Name())
			if err != nil {
				return nil, err
			}
			found, err := inFile(file)
			if err != nil {
				return nil, err
			}
			marked[dir] = append(marked[dir], found...)
		}
		tests := marked[dir]
		sort.Slice(tests, func(i, j int) bool { return name(tests[i]) < name(tests[j]) })
	}
	return marked, nil
}

// onlyDirectiveLinesAfter reports whether every comment is a `//lym:` or `//testtiming:keep` line.
// Only these lines may sit between a marker and its func line.
func onlyDirectiveLinesAfter(comments []*ast.Comment) bool {
	for _, comment := range comments {
		if !strings.HasPrefix(comment.Text, "//lym:") && !strings.HasPrefix(comment.Text, testtimingKeepTag) {
			return false
		}
	}
	return true
}
