// startpatterns_test.go guards the start of every process against text patterns that most commands never use:
// the packages that hold many build none while they load, and each regular expression they declare compiles.

package main

import (
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"regexp"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// startPatternPackages are the packages the guard reads.
var startPatternPackages = []string{"internal/shellguard", "internal/shuttleengine/claudeengine", "internal/planparser"}

// startCheapExpressions are the calls and joins a package variable of those packages may run while the package loads.
// A call is spelled by the function it calls and a join by the whole expression, each as the source spells it.
// Each only wraps a function for later, or makes a short value of a few operations.
var startCheapExpressions = map[string]bool{
	"sync.OnceValue":              true,
	"lazyCommandRowPattern":       true,
	"lazyregexp.New":              true,
	"append":                      true,
	"bashMaxTimeout.Milliseconds": true,
	"configengine.KeyName":        true,
	"errors.New":                  true,
	"filepath.Join":               true,
	"fmt.Errorf":                  true,
	"keyName":                     true,
	"strconv.FormatInt":           true,
	"strings.NewReplacer":         true,
	`"with the Bash tool timeout set to " + bashMaxTimeoutMS`: true,
}

// startPatternMinRegexps is the vacuous-scan floor for the regular expressions the guard compiles.
const startPatternMinRegexps = 20

// loadCallsAndJoins returns the calls that file's package variables make while the package loads,
// and their + expressions that values records no constant value for.
// Those include a constant sum that names another package, though it costs nothing while the package loads.
// Whatever stands inside a function literal runs later and is left out, and so is a conversion to a parenthesized type.
func loadCallsAndJoins(file *ast.File, values map[ast.Expr]types.TypeAndValue) (calls []*ast.CallExpr, joins []*ast.BinaryExpr) {
	for _, decl := range file.Decls {
		variables, ok := decl.(*ast.GenDecl)
		if !ok || variables.Tok != token.VAR {
			continue
		}
		ast.Inspect(variables, func(node ast.Node) bool {
			if _, literal := node.(*ast.FuncLit); literal {
				return false
			}
			switch expression := node.(type) {
			case *ast.CallExpr:
				if _, conversion := expression.Fun.(*ast.ParenExpr); !conversion {
					calls = append(calls, expression)
				}
			case *ast.BinaryExpr:
				if expression.Op == token.ADD && values[expression].Value == nil {
					joins = append(joins, expression)
				}
			}
			return true
		})
	}
	return calls, joins
}

// constantValues returns the type checker's record of each expression in files, which holds the value of a constant one.
// Imports stay unresolved, so an expression that names another package has no value.
func constantValues(fset *token.FileSet, files []*ast.File) map[ast.Expr]types.TypeAndValue {
	info := types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
	config := types.Config{Error: func(error) {}}
	// The error only names the first unresolved import.
	_, _ = config.Check("scanned", fset, files, &info)
	return info.Types
}

//lym:guard
//lym:watch internal/shellguard/*.go internal/shuttleengine/claudeengine/*.go internal/planparser/*.go internal/testkit/scankit/*.go
func TestStartPatterns_NoneIsBuiltWhileAPackageLoads(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	compiled := 0
	for _, pkg := range startPatternPackages {
		fset := token.NewFileSet()
		var files []*ast.File
		scankit.Walk(t, scankit.Options{Roots: []string{pkg}, Shallow: true}, func(f *scankit.File) {
			file, err := parser.ParseFile(fset, f.Rel, f.Data, parser.SkipObjectResolution)
			if err != nil {
				t.Fatalf("parse %s: %v", f.Rel, err)
			}
			files = append(files, file)
		})
		values := constantValues(fset, files)
		for _, file := range files {
			calls, joins := loadCallsAndJoins(file, values)
			for _, call := range calls {
				if name := types.ExprString(call.Fun); !startCheapExpressions[name] {
					t.Errorf("%s: a package variable calls %s while the package loads; build the value at first use, with sync.OnceValue or lazyregexp.New", fset.Position(call.Pos()), name)
				}
			}
			for _, join := range joins {
				if spelled := types.ExprString(join); !startCheapExpressions[spelled] {
					t.Errorf("%s: a package variable joins %s while the package loads; build the value at first use, with sync.OnceValue or lazyregexp.New", fset.Position(join.Pos()), spelled)
				}
			}
			ast.Inspect(file, func(node ast.Node) bool {
				if function, ok := node.(*ast.FuncDecl); ok && function.Recv == nil && function.Name.Name == "init" {
					t.Errorf("%s: an init function runs at every start; do its work at first use, or check it in a test", fset.Position(function.Pos()))
				}
				call, ok := node.(*ast.CallExpr)
				if !ok || len(call.Args) != 1 {
					return true
				}
				if name := types.ExprString(call.Fun); name != "lazyregexp.New" && name != "regexp.MustCompile" {
					return true
				}
				compiled++
				pattern := values[call.Args[0]].Value
				if pattern == nil {
					t.Errorf("%s: the pattern is no constant of its package, so this test cannot compile it", fset.Position(call.Pos()))
					return true
				}
				// A pattern built at first use that is invalid would otherwise fail only in the command that first uses it.
				if _, err := regexp.Compile(constant.StringVal(pattern)); err != nil {
					t.Errorf("%s: %v", fset.Position(call.Pos()), err)
				}
				return true
			})
		}
	}
	scankit.RequireFloor(t, compiled, startPatternMinRegexps, "start pattern guard")
}
