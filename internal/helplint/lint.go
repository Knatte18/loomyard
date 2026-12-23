// lint.go finds the declared cap and the help texts of a source tree, and judges each text against the cap.

package helplint

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"
)

const (
	// capMarker is the comment line that marks the constant holding a repository's cap.
	capMarker = "//lym:help-cap"
	// longField is the field of a command, or of a command's texts, that holds its help text.
	longField = "Long"
)

// Report is what the help texts of one working tree came to.
type Report struct {
	// Cap is the most bytes a help text may hold, 0 for a tree that declares none.
	Cap int
	// Findings holds one line per help text over the cap, opening with its `file:line`.
	Findings []string
	// Unread holds one line per text known whole only at run time and within the cap as far as it was read.
	// Each line opens with the text's `file:line`.
	Unread []string
}

// Lint measures the help texts of the working tree at root, whose source files end in one of extensions.
// A tree that declares no cap gives an empty report.
func Lint(root string, extensions []string) (Report, error) {
	if len(extensions) == 0 {
		return Report{}, nil
	}
	tree, err := readTree(root, extensions)
	if err != nil {
		return Report{}, err
	}
	limit, err := tree.helpCap()
	if err != nil || limit == 0 {
		return Report{}, err
	}
	texts, err := tree.helpTexts()
	if err != nil {
		return Report{}, err
	}
	report := Report{Cap: limit}
	for _, text := range texts {
		size := len(text.value)
		switch {
		case size > limit && text.whole:
			report.Findings = append(report.Findings, fmt.Sprintf("%s: the help text is %d bytes; the cap is %d, so move the long page into the package doc", text.place, size, limit))
		case size > limit:
			report.Findings = append(report.Findings, fmt.Sprintf("%s: the help text is at least %d bytes; the cap is %d, so move the long page into the package doc", text.place, size, limit))
		case !text.whole:
			report.Unread = append(report.Unread, fmt.Sprintf("%s: at least %d bytes read; the cap is %d", text.place, size, limit))
		}
	}
	return report, nil
}

// helpCap returns the value of the constant the tree marks as its cap, 0 when it marks none.
func (t *sourceTree) helpCap() (int, error) {
	limit, holder := 0, ""
	for _, file := range t.files {
		if !bytes.Contains(file.data, []byte(capMarker)) {
			continue
		}
		parsed, err := t.parse(file)
		if err != nil {
			return 0, err
		}
		for _, spec := range markedConstants(parsed) {
			place := t.place(file, spec.Pos())
			if holder != "" {
				return 0, fmt.Errorf("%s and %s both carry %s; keep it on one constant", holder, place, capMarker)
			}
			if len(spec.Values) == 1 {
				if literal, isLiteral := spec.Values[0].(*ast.BasicLit); isLiteral && literal.Kind == token.INT {
					limit, _ = strconv.Atoi(literal.Value)
				}
			}
			if limit <= 0 {
				return 0, fmt.Errorf("%s: a constant that carries %s holds one decimal number above zero", place, capMarker)
			}
			holder = place
		}
	}
	return limit, nil
}

// markedConstants returns the constant specs of file whose comment holds the cap marker.
func markedConstants(file *ast.File) []*ast.ValueSpec {
	var marked []*ast.ValueSpec
	for _, decl := range file.Decls {
		group, isGroup := decl.(*ast.GenDecl)
		if !isGroup || group.Tok != token.CONST {
			continue
		}
		for _, spec := range group.Specs {
			value := spec.(*ast.ValueSpec)
			if holdsMarker(value.Doc) || (!group.Lparen.IsValid() && holdsMarker(group.Doc)) {
				marked = append(marked, value)
			}
		}
	}
	return marked
}

// holdsMarker reports whether a line of comment is the cap marker.
func holdsMarker(comment *ast.CommentGroup) bool {
	return comment != nil && slices.ContainsFunc(comment.List, func(line *ast.Comment) bool {
		return strings.TrimSpace(line.Text) == capMarker
	})
}

// helpText is one help text, with the `file:line` that writes it.
type helpText struct {
	text
	place string
}

// textSink is a function that fills a help text from its own parameters.
type textSink struct {
	name string
	file *sourceFile
	// function is the *ast.FuncDecl or *ast.FuncLit, and long the expression it fills the field with.
	function ast.Node
	long     ast.Expr
	// scope is where long stands.
	scope scope
}

// helpTexts returns every help text the tree's non-test files write, in file order.
// Those written through a function's parameter come last.
func (t *sourceTree) helpTexts() ([]helpText, error) {
	var texts []helpText
	var sinks []textSink
	for _, file := range t.files {
		if file.test || !(bytes.Contains(file.data, []byte(longField+":")) || bytes.Contains(file.data, []byte("."+longField))) {
			continue
		}
		parsed, err := t.parse(file)
		if err != nil {
			return nil, err
		}
		names := literalNames(parsed)
		inspectScopes(parsed, func(node ast.Node, functions []ast.Node) {
			at := scope{file: file, functions: functions}
			for _, write := range helpWrites(node, at) {
				if write.value != nil {
					if filler := parameterFunction(write.value, functions); filler != nil {
						if name := functionName(filler, names); name != "" {
							sinks = append(sinks, textSink{name: name, file: file, function: filler, long: write.value, scope: at})
							continue
						}
					}
				}
				texts = append(texts, helpText{text: t.eval(write.value, at), place: t.place(file, write.position)})
			}
		})
	}
	for _, sink := range sinks {
		passed, err := t.passedTexts(sink)
		if err != nil {
			return nil, err
		}
		if len(passed) == 0 {
			passed = []helpText{{text: t.eval(sink.long, sink.scope), place: t.place(sink.file, sink.long.Pos())}}
		}
		texts = append(texts, passed...)
	}
	return texts, nil
}

// helpWrite is one place that sets a help text field.
type helpWrite struct {
	// value is nil when the source does not give what is set as one expression.
	value    ast.Expr
	position token.Pos
}

// helpWrites returns the help text fields that node sets, when node is a composite literal or an assignment at at.
// A value copied from another value's help text field is none, since the text is written where that field is set.
func helpWrites(node ast.Node, at scope) []helpWrite {
	var writes []helpWrite
	switch node := node.(type) {
	case *ast.CompositeLit:
		for _, element := range node.Elts {
			field, isField := element.(*ast.KeyValueExpr)
			if !isField {
				continue
			}
			if key, isIdent := field.Key.(*ast.Ident); isIdent && key.Name == longField && !copiesHelpText(field.Value, at) {
				writes = append(writes, helpWrite{value: field.Value, position: field.Value.Pos()})
			}
		}
	case *ast.AssignStmt:
		for i, target := range node.Lhs {
			if selector, isSelector := target.(*ast.SelectorExpr); !isSelector || selector.Sel.Name != longField {
				continue
			}
			switch {
			case node.Tok != token.ASSIGN || len(node.Rhs) != len(node.Lhs):
				writes = append(writes, helpWrite{position: target.Pos()})
			case !copiesHelpText(node.Rhs[i], at):
				writes = append(writes, helpWrite{value: node.Rhs[i], position: node.Rhs[i].Pos()})
			}
		}
	}
	return writes
}

// copiesHelpText reports whether value, at at, reads the help text field of another value.
// A package's constant or variable of the field's name is no such field.
func copiesHelpText(value ast.Expr, at scope) bool {
	selector, isSelector := value.(*ast.SelectorExpr)
	if !isSelector || selector.Sel.Name != longField {
		return false
	}
	if _, imported := importedPath(at.file, selector.X); !imported {
		return true
	}
	// A local name may hide the import of the same name.
	qualifier := selector.X.(*ast.Ident)
	return slices.ContainsFunc(at.functions, func(function ast.Node) bool {
		declaration, _ := localValues(qualifier.Name, function, qualifier.Pos())
		return declaration != nil
	})
}

// passedTexts returns the help text each call of sink passes, at the call's place.
func (t *sourceTree) passedTexts(sink textSink) ([]helpText, error) {
	var texts []helpText
	for _, file := range t.files {
		if file.test || !bytes.Contains(file.data, []byte(sink.name+"(")) {
			continue
		}
		parsed, err := t.parse(file)
		if err != nil {
			return nil, err
		}
		inspectScopes(parsed, func(node ast.Node, functions []ast.Node) {
			call, isCall := node.(*ast.CallExpr)
			if !isCall || !t.calls(call, file, sink) {
				return
			}
			bound := map[string]text{}
			for i, name := range parameterNames(sink.function) {
				if i < len(call.Args) {
					bound[name] = t.eval(call.Args[i], scope{file: file, functions: functions})
				}
			}
			at := sink.scope
			at.called, at.arguments = sink.function, bound
			texts = append(texts, helpText{text: t.eval(sink.long, at), place: t.place(file, call.Pos())})
		})
	}
	return texts, nil
}

// calls reports whether call, in file, calls sink.
func (t *sourceTree) calls(call *ast.CallExpr, file *sourceFile, sink textSink) bool {
	declared, isDeclared := sink.function.(*ast.FuncDecl)
	switch function := call.Fun.(type) {
	case *ast.Ident:
		if !isDeclared {
			if function.Name != sink.name || file != sink.file {
				return false
			}
			// A local variable that holds the literal is known only where its declaration holds.
			// A variable no function declares is known to the whole file.
			declaration, _ := localValues(sink.name, sink.scope.functions[0], sink.function.End())
			return declaration == nil || (declaration.Pos() <= call.Pos() && call.End() <= declaration.End())
		}
		return function.Name == sink.name && declared.Recv == nil && file.dir == sink.file.dir
	case *ast.SelectorExpr:
		if !isDeclared || function.Sel.Name != sink.name {
			return false
		}
		if declared.Recv != nil {
			return file.dir == sink.file.dir
		}
		dir, found := t.importedDir(file, function.X)
		return found && dir == sink.file.dir
	}
	return false
}
