// comments.go tells a source file's comments from its code: the reader of each comment kind, and the one for Go.

package rewriteengine

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"path"
	"regexp"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// commentReaders holds the reader of each comment kind but the one that reads none.
var commentReaders = map[langtable.CommentKind]func(source []byte) reading{
	langtable.CommentsGo:         readGo,
	langtable.CommentsCSharp:     csharpGrammar.read,
	langtable.CommentsPython:     pythonGrammar.read,
	langtable.CommentsTypeScript: typescriptGrammar.read,
	langtable.CommentsRust:       rustGrammar.read,
}

// directivePattern matches a comment that a compiler, test runner, linter or formatter acts on.
var directivePattern = regexp.MustCompile(`^//([a-z0-9]+:[a-z0-9]|line |export |extern |nolint| \+build | (Unordered )?[Oo]utput:)` +
	`|^#!|#\s*(noqa|type:\s*ignore|(pyright|pylint|mypy|ruff|isort|pragma):|fmt:\s*(on|off|skip)|-\*-)` +
	`|^(///?|/\*)\s*(eslint-|@ts-|prettier-ignore|biome-ignore|@vitest|(v8|c8|istanbul) ignore|webpack[A-Z]|[#@]__|ReSharper )|^/\*\s*eslint\s|^///\s*<(reference|amd-)` +
	`|^/\*[\s\S]*@jsx(Frag|Runtime|ImportSource)?\s`)

// expectedOutputPattern matches the comment that opens the expected output of a Go example.
var expectedOutputPattern = regexp.MustCompile(`^// (Unordered )?[Oo]utput:`)

// lineSpan is a run of lines, both ends included.
type lineSpan struct{ first, last int }

// reading is what one source text holds.
type reading struct {
	// code is the text's code in a form that no comment or layout changes.
	code string
	// comments are the comment blocks in order;
	// comments on consecutive lines form one block.
	comments []lineSpan
	// undocumented is true when a declaration has no docstring.
	undocumented bool
}

// addComment adds a comment that stands on the lines first to last, after every comment added before it.
func (r *reading) addComment(first, last int) {
	if n := len(r.comments); n > 0 && first <= r.comments[n-1].last+1 {
		r.comments[n-1].last = last
		return
	}
	r.comments = append(r.comments, lineSpan{first, last})
}

// readerOf returns the comment reader for the slash-separated path, and whether its language has one.
func readerOf(file string) (func(source []byte) reading, bool) {
	row, _ := langtable.Shipped().RowOfSourceExtension(path.Ext(file))
	read, ok := commentReaders[row.Plan.Comments]
	return read, ok
}

// CommentsOnly reports whether two texts of the source file at path differ in comments and docstrings alone.
// A directive comment and a test inside documentation are code.
// It is false for a file of a language with no comment reader.
func CommentsOnly(path string, before, after []byte) bool {
	read, ok := readerOf(path)
	return ok && read(before).code == read(after).code
}

// readGo reads Go source.
func readGo(source []byte) reading {
	var found reading
	var code strings.Builder
	files := token.NewFileSet()
	file := files.AddFile("", files.Base(), len(source))
	var tokens scanner.Scanner
	tokens.Init(file, source, func(token.Position, string) {}, scanner.ScanComments)
	preamble := cgoPreambleOffsets(source)
	inExpectedOutput := false
	for {
		pos, tok, literal := tokens.Scan()
		if tok == token.EOF {
			break
		}
		// The lines below an example's output comment are what its test compares with.
		inExpectedOutput = tok == token.COMMENT && (inExpectedOutput || expectedOutputPattern.MatchString(literal) && strings.Contains(string(source), "func Example"))
		isCode := inExpectedOutput || preamble[file.Offset(pos)] || directivePattern.MatchString(literal)
		if tok == token.COMMENT && !isCode {
			found.addComment(file.Line(pos), file.Line(pos)+strings.Count(literal, "\n"))
			continue
		}
		code.WriteString(tok.String() + " " + literal + "\n")
	}
	found.code = code.String()
	found.undocumented = hasUndocumentedGo(source)
	return found
}

// cgoPreambleOffsets returns the byte offset of each comment directly above an import of "C" in the Go source.
// Those comments hold C code, which is compiled with the file.
func cgoPreambleOffsets(source []byte) map[int]bool {
	offsets := map[int]bool{}
	files := token.NewFileSet()
	// Source that does not parse still gives the imports read before the fault.
	file, _ := parser.ParseFile(files, "", source, parser.ImportsOnly|parser.ParseComments)
	for _, declaration := range file.Decls {
		imports, ok := declaration.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range imports.Specs {
			imported, ok := spec.(*ast.ImportSpec)
			if !ok || imported.Path.Value != `"C"` {
				continue
			}
			preamble := imported.Doc
			if preamble == nil && len(imports.Specs) == 1 {
				preamble = imports.Doc
			}
			if preamble == nil {
				continue
			}
			for _, comment := range preamble.List {
				offsets[files.Position(comment.Pos()).Offset] = true
			}
		}
	}
	return offsets
}

// hasUndocumentedGo reports whether a function or type of the Go source has no doc comment, test functions aside.
// It is false for source that does not parse.
func hasUndocumentedGo(source []byte) bool {
	file, err := parser.ParseFile(token.NewFileSet(), "", source, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return false
	}
	for _, declaration := range file.Decls {
		switch declared := declaration.(type) {
		case *ast.FuncDecl:
			if declared.Doc == nil && !strings.HasPrefix(declared.Name.Name, "Test") {
				return true
			}
		case *ast.GenDecl:
			for _, spec := range declared.Specs {
				if typed, ok := spec.(*ast.TypeSpec); ok && typed.Doc == nil && declared.Doc == nil {
					return true
				}
			}
		}
	}
	return false
}
