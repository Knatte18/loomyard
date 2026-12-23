// eval.go reads the text of an expression from its source, as far as the source tells it.

package helplint

import (
	"go/ast"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// formatVerb matches one verb of a format string.
// Its first group is the argument index and its second the verb's letter.
var formatVerb = regexp.MustCompile(`%[-+# 0]*[0-9]*(?:\.[0-9]*)?(?:\[([0-9]+)\])?([a-zA-Z%])`)

// starWidth matches a verb whose width or precision an argument gives.
var starWidth = regexp.MustCompile(`%[-+# 0]*(?:[0-9]*\.)?(?:\[[0-9]+\])?\*`)

// text is what the source tells of a string or a whole number.
type text struct {
	// value is the text's known part; a number's is its decimal digits.
	value string
	// whole is false when a part is known only at run time.
	whole  bool
	number bool
}

// scope is where an expression stands.
type scope struct {
	file *sourceFile
	// functions are the functions that enclose the expression, outermost first.
	functions []ast.Node
	// called is the one of functions whose parameters hold arguments, nil when no call is followed.
	called    ast.Node
	arguments map[string]text
}

// evaluated is a name of a function, or with no name the function's result, while its text is being read.
// declaration tells apart the same name declared in two places of the function.
type evaluated struct {
	function, declaration ast.Node
	name                  string
}

// eval returns the text of expr in at.
func (t *sourceTree) eval(expr ast.Expr, at scope) text {
	switch expr := expr.(type) {
	case *ast.ParenExpr:
		return t.eval(expr.X, at)
	case *ast.BasicLit:
		return literalText(expr)
	case *ast.BinaryExpr:
		left, right := t.eval(expr.X, at), t.eval(expr.Y, at)
		if expr.Op != token.ADD || left.number || right.number {
			return text{}
		}
		return text{value: left.value + right.value, whole: left.whole && right.whole}
	case *ast.Ident:
		return t.named(expr, at)
	case *ast.SelectorExpr:
		dir, found := t.importedDir(at.file, expr.X)
		if !found {
			return text{}
		}
		return t.packageValue(dir, expr.Sel.Name)
	case *ast.CallExpr:
		return t.callText(expr, at)
	}
	return text{}
}

// once returns what read returns, and an unknown text when the text of what is already being read.
// A value set from itself so ends.
func (t *sourceTree) once(what evaluated, read func() text) text {
	if t.reading[what] {
		return text{}
	}
	t.reading[what] = true
	defer delete(t.reading, what)
	return read()
}

// literalText returns the text of a string or integer literal.
func literalText(literal *ast.BasicLit) text {
	switch literal.Kind {
	case token.STRING:
		value, err := strconv.Unquote(literal.Value)
		return text{value: value, whole: err == nil}
	case token.INT:
		number, err := strconv.ParseInt(literal.Value, 0, 64)
		return text{value: strconv.FormatInt(number, 10), whole: err == nil, number: true}
	}
	return text{}
}

// named returns the text of the parameter, variable or constant that ident means in at.
// A parameter the function sets again is not known whole.
func (t *sourceTree) named(ident *ast.Ident, at scope) text {
	name := ident.Name
	for i, function := range slices.Backward(at.functions) {
		declaration, values := localValues(name, function, ident.Pos())
		if declaration == function && slices.Contains(parameterNames(function), name) {
			if function != at.called {
				return text{}
			}
			argument := at.arguments[name]
			argument.whole = argument.whole && len(values) == 0
			return argument
		}
		// A name the function does not declare is an enclosing function's or the package's.
		// A package's name the outermost function sets counts with what that function sets it to.
		if declaration == nil && (i > 0 || len(values) == 0) {
			continue
		}
		if len(values) == 0 {
			return text{}
		}
		inside := at
		inside.functions = at.functions[:i+1]
		return t.once(evaluated{function: function, declaration: declaration, name: name}, func() text { return t.longest(values, inside) })
	}
	return t.packageValue(at.file.dir, name)
}

// longest returns the longest text of values in at, whole when each of them is.
// A nil value is one known only at run time.
func (t *sourceTree) longest(values []ast.Expr, at scope) text {
	longest := text{whole: true}
	for _, value := range values {
		candidate := t.eval(value, at)
		whole := longest.whole && candidate.whole
		if len(candidate.value) > len(longest.value) {
			longest = candidate
		}
		longest.whole = whole
	}
	return longest
}

// packageValue returns the text of the package-level constant or variable name of the package in dir.
func (t *sourceTree) packageValue(dir, name string) text {
	declared, found := t.packageIn(dir).values[name]
	if !found {
		return text{}
	}
	return t.eval(declared.value, scope{file: declared.file})
}

// callText returns the text of call's result: a formatted string, a conversion to string,
// or the result of one of the tree's functions that has one return statement.
func (t *sourceTree) callText(call *ast.CallExpr, at scope) text {
	arguments := make([]text, len(call.Args))
	for i, argument := range call.Args {
		arguments[i] = t.eval(argument, at)
	}
	dir, name := at.file.dir, ""
	switch function := call.Fun.(type) {
	case *ast.Ident:
		name = function.Name
		if name == "string" && len(arguments) == 1 {
			if arguments[0].number {
				return text{}
			}
			return arguments[0]
		}
	case *ast.SelectorExpr:
		name = function.Sel.Name
		if imported, found := importedPath(at.file, function.X); found && imported == "fmt" && name == "Sprintf" && len(arguments) > 0 {
			return formatted(arguments[0], arguments[1:])
		}
		imported, found := t.importedDir(at.file, function.X)
		if !found {
			return text{}
		}
		dir = imported
	}
	declared, found := t.packageIn(dir).functions[name]
	if !found {
		return text{}
	}
	result := onlyResult(declared.function)
	if result == nil {
		return text{}
	}
	bound := map[string]text{}
	for i, parameter := range parameterNames(declared.function) {
		if i < len(arguments) {
			bound[parameter] = arguments[i]
		}
	}
	return t.once(evaluated{function: declared.function}, func() text {
		return t.eval(result, scope{file: declared.file, functions: []ast.Node{declared.function}, called: declared.function, arguments: bound})
	})
}

// onlyResult returns the result of function's one return statement, nil when it has several or returns several values.
func onlyResult(function *ast.FuncDecl) ast.Expr {
	var results []ast.Expr
	statements := 0
	ast.Inspect(function, func(node ast.Node) bool {
		if returned, isReturn := node.(*ast.ReturnStmt); isReturn {
			statements++
			results = returned.Results
		}
		_, isLiteral := node.(*ast.FuncLit)
		return !isLiteral
	})
	if statements != 1 || len(results) != 1 {
		return nil
	}
	return results[0]
}

// formatted returns format with each verb replaced by its argument's text.
// A verb other than a plain `%s`, `%d` or `%v`, and one whose argument is not known whole, leaves nothing in its place.
// A verb whose width or precision an argument gives leaves the result not known whole.
func formatted(format text, arguments []text) text {
	whole := format.whole && !starWidth.MatchString(strings.ReplaceAll(format.value, "%%", ""))
	next := 0
	value := formatVerb.ReplaceAllStringFunc(format.value, func(verb string) string {
		groups := formatVerb.FindStringSubmatch(verb)
		index, letter := groups[1], groups[2]
		if letter == "%" {
			return "%"
		}
		plain := "%" + letter
		if index != "" {
			plain = "%[" + index + "]" + letter
			position, err := strconv.Atoi(index)
			if err != nil {
				whole = false
				return ""
			}
			next = position - 1
		}
		position := next
		next++
		if verb != plain || !strings.Contains("sdv", letter) || position < 0 || position >= len(arguments) || !arguments[position].whole {
			whole = false
			return ""
		}
		return arguments[position].value
	})
	return text{value: value, whole: whole}
}
