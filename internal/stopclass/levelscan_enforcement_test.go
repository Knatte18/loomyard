// levelscan_enforcement_test.go enforces PATTERN-autonomy-table's Go half:
// no production file outside internal/stopclass compares an autonomy level,
// and every action row declares what enforces it.

package stopclass_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// minScannedLevelFiles is the fewest production Go files the level scan must read to be other than vacuous.
const minScannedLevelFiles = 500

// enforcedByCode is the enforcement a row declares when production Go asks Decide for it.
const enforcedByCode = "code"

// tableRendererFile is the production file that references every action to render the table, so it holds none of them.
const tableRendererFile = "internal/beamcli/autonomytable.go"

// Forms of level comparison the scan reports.
const (
	formConstant = "constant"
	formLiteral  = "literal"
	formList     = "list"
)

// levelConstantNames are the constants that name a level, in stopclass, beamsetting and dobbyengine.
var levelConstantNames = []string{"LevelHalts", "LevelFull", "AutonomyHalts", "AutonomyFull"}

// levelWords are the strings that read as a level, current and old, bar the retired off, which many other keys take.
var levelWords = []string{"halts", "full", "true", "false", "unattended"}

// levelComparison is one place a source file compares a level.
type levelComparison struct {
	pos  token.Pos
	form string
}

// lastName returns the identifier an expression ends in, or "" for any other expression.
func lastName(expr ast.Expr) string {
	switch expr := expr.(type) {
	case *ast.Ident:
		return expr.Name
	case *ast.SelectorExpr:
		return expr.Sel.Name
	}
	return ""
}

// conversionArgument returns the single argument of a call, which a conversion has, or nil for any other expression.
func conversionArgument(expr ast.Expr) ast.Expr {
	if call, ok := expr.(*ast.CallExpr); ok && len(call.Args) == 1 {
		return call.Args[0]
	}
	return nil
}

// namesLevelConstant reports whether expr is a level constant, possibly in parentheses or converted.
func namesLevelConstant(expr ast.Expr) bool {
	if paren, ok := expr.(*ast.ParenExpr); ok {
		return namesLevelConstant(paren.X)
	}
	if argument := conversionArgument(expr); argument != nil {
		return namesLevelConstant(argument)
	}
	return slices.Contains(levelConstantNames, lastName(expr))
}

// isLevelWord reports whether expr is a string literal that reads as a level.
func isLevelWord(expr ast.Expr) bool {
	literal, ok := expr.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return false
	}
	value, err := strconv.Unquote(literal.Value)
	return err == nil && slices.Contains(levelWords, value)
}

// isLevelOperand reports whether expr is a conversion to a level type, or is named for a level.
func isLevelOperand(expr ast.Expr) bool {
	if call, ok := expr.(*ast.CallExpr); ok {
		if selector, isSelector := call.Fun.(*ast.SelectorExpr); isSelector {
			qualifier := lastName(selector.X)
			return qualifier == "stopclass" && selector.Sel.Name == "Level" ||
				qualifier == "dobbyengine" && selector.Sel.Name == "AutonomyLevel"
		}
		return lastName(call.Fun) == "AutonomyLevel"
	}
	name := lastName(expr)
	return name == "level" || name == "autonomy" || strings.HasSuffix(name, "Level") || strings.HasSuffix(name, "Autonomy")
}

// comparisonForm returns the form of level comparison that left and right make, or "" when they make none.
func comparisonForm(left, right ast.Expr) string {
	if namesLevelConstant(left) || namesLevelConstant(right) {
		return formConstant
	}
	if isLevelWord(left) && isLevelOperand(right) || isLevelWord(right) && isLevelOperand(left) {
		return formLiteral
	}
	return ""
}

// isLevelListSearch reports whether call searches a literal list of levels with slices.Contains or slices.Index.
func isLevelListSearch(call *ast.CallExpr) bool {
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || lastName(selector.X) != "slices" || (selector.Sel.Name != "Contains" && selector.Sel.Name != "Index") || len(call.Args) == 0 {
		return false
	}
	list, ok := call.Args[0].(*ast.CompositeLit)
	return ok && slices.ContainsFunc(list.Elts, namesLevelConstant)
}

// levelComparisons returns every place file compares a level in one of the three forms the scan knows.
func levelComparisons(file *ast.File) []levelComparison {
	var found []levelComparison
	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.BinaryExpr:
			if node.Op == token.EQL || node.Op == token.NEQ {
				if form := comparisonForm(node.X, node.Y); form != "" {
					found = append(found, levelComparison{node.Pos(), form})
				}
			}
		case *ast.SwitchStmt:
			if node.Tag == nil {
				break
			}
			for _, statement := range node.Body.List {
				for _, expr := range statement.(*ast.CaseClause).List {
					if form := comparisonForm(node.Tag, expr); form != "" {
						found = append(found, levelComparison{expr.Pos(), form})
					}
				}
			}
		case *ast.CallExpr:
			if isLevelListSearch(node) {
				found = append(found, levelComparison{node.Pos(), formList})
			}
		}
		return true
	})
	return found
}

// TestAutonomyLevels_ComparedOnlyInStopclass fails on a production file outside internal/stopclass that compares a level.
// A comparison of a level is a second copy of the settlement table's answer, which drifts from it.
// It also holds that every action row declares an enforcement:
// a row of code is referenced by a production file outside internal/stopclass and the table renderer,
// and any other row names a shipped file that exists.
// A reference is not proof the site asks Decide, which review holds.
//
//lym:guard
func TestAutonomyLevels_ComparedOnlyInStopclass(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Detector", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			body string
			want []string
		}{
			{"ConstantEqual", `if level == stopclass.LevelFull {}`, []string{formConstant}},
			{"ConstantNotEqualOnField", `if a.Level != beamsetting.AutonomyHalts {}`, []string{formConstant}},
			{"ConstantConverted", `if string(stopclass.LevelHalts) == raw {}`, []string{formConstant}},
			{"ConstantSwitchCase", `switch x { case dobbyengine.AutonomyFull: }`, []string{formConstant}},
			{"LiteralAgainstLevelName", `if autonomy == "full" {}`, []string{formLiteral}},
			{"LiteralOnTheLeft", `if "halts" != cfg.TickLevel {}`, []string{formLiteral}},
			{"LiteralAgainstConversion", `if stopclass.Level(raw) == "full" {}`, []string{formLiteral}},
			{"RetiredLevelWord", `if level == "off" {}`, nil},
			{"LiteralSwitchCase", `switch level { case "true": }`, []string{formLiteral}},
			{"ListSearchHoldingConstant", `_ = slices.Contains([]stopclass.Level{stopclass.LevelHalts, stopclass.LevelFull}, level)`, []string{formList}},
			{"OtherName", `if name == "full" {}`, nil},
			{"TwoVariables", `if level == other {}`, nil},
			{"NilCheck", `if level == nil {}`, nil},
			{"SearchOverTheLevels", `_ = slices.Index(stopclass.Levels(), level)`, nil},
			{"MapKeyedByLevel", `_ = map[stopclass.Level]int{stopclass.LevelHalts: 1}[level]`, nil},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				source := "package p\n\nfunc f() {\n" + tt.body + "\n}\n"
				file, err := parser.ParseFile(token.NewFileSet(), "p.go", source, parser.SkipObjectResolution)
				if err != nil {
					t.Fatalf("parse the snippet: %v", err)
				}
				var got []string
				for _, comparison := range levelComparisons(file) {
					got = append(got, comparison.form)
				}
				if !slices.Equal(got, tt.want) {
					t.Errorf("levelComparisons(%q) = %q; want %q", tt.body, got, tt.want)
				}
			})
		}
	})

	referenced := map[string]bool{}
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"cmd", "internal"}}, func(f *scankit.File) {
		if strings.HasPrefix(f.Rel, "internal/stopclass/") {
			return
		}
		file := f.AST(t, parser.SkipObjectResolution)
		for _, comparison := range levelComparisons(file) {
			t.Errorf("%s:%d: compares an autonomy level (%s form); ask stopclass.Decide for the action's verdict instead,"+
				" and add the action's row to the settlement table when it has none",
				f.Rel, f.FileSet().Position(comparison.pos).Line, comparison.form)
		}
		if f.Rel == tableRendererFile {
			return
		}
		ast.Inspect(file, func(node ast.Node) bool {
			if selector, ok := node.(*ast.SelectorExpr); ok && lastName(selector.X) == "stopclass" {
				referenced[selector.Sel.Name] = true
			}
			return true
		})
	})
	scankit.RequireFloor(t, scanned, minScannedLevelFiles, "production Go files under cmd/ and internal/")

	identifiers := actionIdentifiers(t)
	for _, action := range stopclass.Actions() {
		enforcement := stopclass.RowEnforcement(action)
		switch {
		case enforcement == "":
			t.Errorf("RowEnforcement(%q) is empty; declare \"code\" or the file that holds the row", action)
		case enforcement == enforcedByCode:
			if identifier, ok := identifiers[action]; !ok || !referenced[identifier] {
				t.Errorf("row %q declares code enforcement, but no production file outside internal/stopclass and the"+
					" table renderer references stopclass.%s", action, identifier)
			}
		default:
			if _, err := os.Stat(filepath.Join(scankit.Root(t), enforcement)); err != nil {
				t.Errorf("row %q declares %q, which does not exist: %v", action, enforcement, err)
			}
		}
	}
}

// actionIdentifiers maps each Action value to the identifier of its constant in internal/stopclass/actions.go.
func actionIdentifiers(t *testing.T) map[stopclass.Action]string {
	t.Helper()
	path := filepath.Join(scankit.Root(t), "internal", "stopclass", "actions.go")
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	identifiers := map[stopclass.Action]string{}
	ast.Inspect(file, func(node ast.Node) bool {
		spec, ok := node.(*ast.ValueSpec)
		if !ok || len(spec.Names) != 1 || len(spec.Values) != 1 || !strings.HasPrefix(spec.Names[0].Name, "Action") {
			return true
		}
		literal, ok := spec.Values[0].(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			return true
		}
		value, err := strconv.Unquote(literal.Value)
		if err != nil {
			t.Fatalf("unquote %s: %v", literal.Value, err)
		}
		identifiers[stopclass.Action(value)] = spec.Names[0].Name
		return true
	})
	return identifiers
}
