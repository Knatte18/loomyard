// bindings.go finds what a name is set to within a function, by the declaration that binds it at a place.

package helplint

import (
	"go/ast"
	"go/token"
	"slices"
)

// localValues returns the declaration that binds name at position within function, and each value it is set to.
// The declaration is function itself for its parameters, its results and the names of its body's outermost block.
// It is a nested block, statement or literal for a name of its own.
// It is nil for a name function does not declare there.
// The values of a nil declaration are those function sets without declaring the name.
// A value the source does not give as one expression, such as a loop's or an appended one, is nil.
func localValues(name string, function ast.Node, position token.Pos) (ast.Node, []ast.Expr) {
	signature, body := functionParts(function)
	if body == nil {
		return nil, nil
	}
	// declared maps each scope that declares name to the position the declaration holds from.
	declared := map[ast.Node]token.Pos{}
	values := map[ast.Node][]ast.Expr{}
	declareSignature := func(scope ast.Node, signature *ast.FuncType) {
		fields := slices.Clone(signature.Params.List)
		if signature.Results != nil {
			fields = append(fields, signature.Results.List...)
		}
		for _, field := range fields {
			if slices.ContainsFunc(field.Names, func(ident *ast.Ident) bool { return ident.Name == name }) {
				declared[scope] = scope.Pos()
			}
		}
	}
	declareSignature(function, signature)

	open := []ast.Node{function}
	set := func(statement ast.Node, declares bool, target, value ast.Expr) {
		if ident, isIdent := target.(*ast.Ident); !isIdent || ident.Name != name {
			return
		}
		innermost := scopeOf(open)
		if _, already := declared[innermost]; declares && !already {
			declared[innermost] = statement.End()
		}
		var owner ast.Node
		for _, node := range slices.Backward(open) {
			if _, found := declared[node]; found {
				owner = node
				break
			}
		}
		values[owner] = append(values[owner], value)
	}
	ast.Inspect(body, func(node ast.Node) bool {
		if node == nil {
			open = open[:len(open)-1]
			return true
		}
		open = append(open, node)
		switch node := node.(type) {
		case *ast.FuncLit:
			declareSignature(node, node.Type)
		case *ast.AssignStmt:
			for i, target := range node.Lhs {
				var value ast.Expr
				if len(node.Rhs) == len(node.Lhs) && (node.Tok == token.ASSIGN || node.Tok == token.DEFINE) {
					value = node.Rhs[i]
				}
				set(node, node.Tok == token.DEFINE, target, value)
			}
		case *ast.ValueSpec:
			for i, target := range node.Names {
				if len(node.Values) == len(node.Names) {
					set(node, true, target, node.Values[i])
				} else if len(node.Values) > 0 {
					set(node, true, target, nil)
				} else if target.Name == name {
					declared[scopeOf(open)] = node.End()
				}
			}
		case *ast.RangeStmt:
			declares := node.Tok == token.DEFINE
			set(node.X, declares, node.Key, nil)
			set(node.X, declares, node.Value, nil)
		}
		return true
	})

	var binding ast.Node
	for scope, from := range declared {
		holds := scope.Pos() <= position && position < scope.End() && from <= position
		if holds && (binding == nil || scope.Pos() > binding.Pos()) {
			binding = scope
		}
	}
	return binding, values[binding]
}

// scopeOf returns the innermost of the open nodes that holds declarations of its own.
// open starts with a function, whose body's outermost block belongs to it, as a literal's does to the literal.
func scopeOf(open []ast.Node) ast.Node {
	for i := len(open) - 1; i > 0; i-- {
		switch open[i].(type) {
		case *ast.FuncLit, *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.CaseClause, *ast.CommClause:
			return open[i]
		case *ast.BlockStmt:
			if _, isBody := open[i-1].(*ast.FuncLit); i > 1 && !isBody {
				return open[i]
			}
		}
	}
	return open[0]
}
