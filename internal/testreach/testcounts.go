// testcounts.go counts the tests a set of test files declares per package: top-level test functions and subtests.

package testreach

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
)

// subtestCallName is the method name of the call that starts a subtest, as in `t.Run(name, body)`.
const subtestCallName = "Run"

// TestCounts returns, per import path, how many tests the test files of files declare.
// A package's count is its top-level test functions, as ChangedTests names them, and its subtest calls.
// A subtest call is a `Run` method call with two arguments that reads as one:
// its second is a function literal over `*testing.T` or `*testing.B`, or its receiver is a parameter of such a type.
// A table-driven test's loop therefore counts once however many rows its table holds.
// Every package with a test file in files has a count, 0 when it declares none.
// A file outside the module, or under testdata or a directory opening with "." or "_", is passed over;
// a file that does not parse is an error naming it.
func TestCounts(module Module, files FileSet) (map[string]int, error) {
	counts := map[string]int{}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		pkg, ok := testFileImportPath(module, name)
		if !ok {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), name, files[name], parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
		counts[pkg] += countTests(parsed)
	}
	return counts, nil
}

// countTests returns the top-level test functions and subtest calls file declares.
func countTests(file *ast.File) int {
	count := 0
	for _, decl := range file.Decls {
		if fn, isFunc := decl.(*ast.FuncDecl); isFunc && isTestFunc(fn) {
			count++
		}
	}
	return count + countSubtestCalls(file, nil)
}

// countSubtestCalls returns the subtest calls under root.
// testers names the `*testing.T` and `*testing.B` parameters of the functions that enclose root.
func countSubtestCalls(root ast.Node, testers []string) int {
	count := 0
	ast.Inspect(root, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncDecl:
			if node.Body != nil {
				count += countSubtestCalls(node.Body, slices.Concat(testers, testingParams(node.Type)))
			}
			return false
		case *ast.FuncLit:
			count += countSubtestCalls(node.Body, slices.Concat(testers, testingParams(node.Type)))
			return false
		case *ast.CallExpr:
			if isSubtestCall(node, testers) {
				count++
			}
		}
		return true
	})
	return count
}

// isSubtestCall reports whether call starts a subtest, testers being the testing parameters in scope.
func isSubtestCall(call *ast.CallExpr, testers []string) bool {
	selector, isSelector := call.Fun.(*ast.SelectorExpr)
	if !isSelector || selector.Sel.Name != subtestCallName || len(call.Args) != 2 {
		return false
	}
	if body, isLiteral := call.Args[1].(*ast.FuncLit); isLiteral {
		params := body.Type.Params.List
		return len(params) == 1 && isTestingType(params[0].Type)
	}
	receiver, isIdent := selector.X.(*ast.Ident)
	return isIdent && slices.Contains(testers, receiver.Name)
}

// testingParams returns the names of funcType's parameters of type `*testing.T` or `*testing.B`.
func testingParams(funcType *ast.FuncType) []string {
	var names []string
	for _, field := range funcType.Params.List {
		if !isTestingType(field.Type) {
			continue
		}
		for _, name := range field.Names {
			names = append(names, name.Name)
		}
	}
	return names
}

// isTestingType reports whether expr spells `*testing.T` or `*testing.B`.
func isTestingType(expr ast.Expr) bool {
	pointer, isPointer := expr.(*ast.StarExpr)
	if !isPointer {
		return false
	}
	selector, isSelector := pointer.X.(*ast.SelectorExpr)
	if !isSelector || (selector.Sel.Name != "T" && selector.Sel.Name != "B") {
		return false
	}
	qualifier, isIdent := selector.X.(*ast.Ident)
	return isIdent && qualifier.Name == "testing"
}
