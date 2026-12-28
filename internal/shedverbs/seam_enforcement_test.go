// seam_enforcement_test.go enforces this package's no-resolver, no-<module>cli import seam:
// production code in internal/shedverbs takes every path it operates on from a told Spec, never derives one,
// and never imports back into a CLI module.

package shedverbs

import (
	"go/ast"
	"go/parser"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// shedverbsAllowedImports are the only non-stdlib import paths production code in this package may use.
// It is an allowlist so that it catches the excluded imports and anything else that would drag geometry resolution in,
// and it changes only for a genuine new dependency.
// cobra is deliberate although this is no <module>cli package:
// the rule is that an engine never imports cli/cobra, and shedverbs is not an engine.
// logger is admitted for step-boundary logging and for logger.TraceFile/logger.TraceDir,
// the only path sources admitted into this package, which name the logger's own sink location.
// gopanic is admitted so a panic on a goroutine this package starts reaches the catcher its context carries;
// it brings no path resolution with it.
// agentname is admitted to read the strand name in a pause's caller label; it imports the standard library only.
var shedverbsAllowedImports = []string{
	"github.com/Knatte18/loomyard/internal/agentname",
	"github.com/Knatte18/loomyard/internal/buildvcs",
	"github.com/Knatte18/loomyard/internal/clihelp",
	"github.com/Knatte18/loomyard/internal/fsx",
	"github.com/Knatte18/loomyard/internal/fswatch",
	"github.com/Knatte18/loomyard/internal/gopanic",
	"github.com/Knatte18/loomyard/internal/lock",
	"github.com/Knatte18/loomyard/internal/logger",
	"github.com/Knatte18/loomyard/internal/output",
	"github.com/Knatte18/loomyard/internal/pacedwait",
	"github.com/Knatte18/loomyard/internal/pauserecord",
	"github.com/Knatte18/loomyard/internal/proc",
	"github.com/Knatte18/loomyard/internal/state",
	"github.com/Knatte18/loomyard/internal/shedengine",
	"github.com/spf13/cobra",
}

// shedverbsDeniedLymcwdImport is the import path the no-resolver clause excludes from this package's production files.
const shedverbsDeniedLymcwdImport = "github.com/Knatte18/loomyard/internal/lymcwd"

// isModuleCLIImportPath reports whether importPath has the <module>cli shape this package must
// never import: an internal/ path whose final segment ends in "cli".
func isModuleCLIImportPath(importPath string) bool {
	const prefix = "github.com/Knatte18/loomyard/internal/"
	if !strings.HasPrefix(importPath, prefix) {
		return false
	}
	rest := strings.TrimPrefix(importPath, prefix)
	// rest may still contain a slash for a nested package; the module name is its first segment.
	if idx := strings.IndexByte(rest, '/'); idx >= 0 {
		rest = rest[:idx]
	}
	return strings.HasSuffix(rest, "cli")
}

func TestNoResolverNoModuleCLIInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/shedverbs", shedverbsAllowedImports...)

	var deniedFound []string
	var moduleCLIFound []string
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/shedverbs"}, Shallow: true}, func(f *scankit.File) {
		for _, imp := range f.AST(t, parser.ImportsOnly).Imports {
			importPath := strings.Trim(imp.Path.Value, `"`)
			if importPath == shedverbsDeniedLymcwdImport {
				deniedFound = append(deniedFound, f.Rel)
			}
			if isModuleCLIImportPath(importPath) {
				moduleCLIFound = append(moduleCLIFound, f.Rel+": "+importPath)
			}
		}
	})
	scankit.RequireFloor(t, scanned, 1, "shedverbs denied-import scan")

	if len(deniedFound) > 0 {
		t.Errorf("no-resolver seam violated; %s imported directly in: %v", shedverbsDeniedLymcwdImport, deniedFound)
	}
	if len(moduleCLIFound) > 0 {
		t.Errorf("no-<module>cli seam violated; a <module>cli-shaped import was found in: %v", moduleCLIFound)
	}
}

func TestNoBareGoStatement(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// A pass run inside its host's process must hand a goroutine's panic to the catcher its context carries.
	// The exempt files run only in the loop's and the keeper's own processes.
	ownProcess := "runs only in a process of its own, where a crash ends nothing else"
	scankit.RequireNoGoStatements(t, "internal/shedverbs", []scankit.Entry{
		{Key: "internal/shedverbs/loop.go", Why: ownProcess},
		{Key: "internal/shedverbs/loopkeeper.go", Why: ownProcess},
		{Key: "internal/shedverbs/loopwatchdog.go", Why: ownProcess},
	}, "start the goroutine with gopanic.Go")
}

func TestNoResolverInvariant_NoOSGetwd(t *testing.T) {
	tiergate.Require(t, 0)
	// Looking for os.Getwd alone is enough,
	// since the package imports no shell runner through which `git rev-parse` could run.
	var found []string

	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/shedverbs"}, Shallow: true}, func(f *scankit.File) {
		ast.Inspect(f.AST(t, parser.ParseComments), func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkgIdent, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			if pkgIdent.Name == "os" && sel.Sel.Name == "Getwd" {
				found = append(found, f.Rel)
			}
			return true
		})
	})
	scankit.RequireFloor(t, scanned, 1, "shedverbs os.Getwd scan")

	if len(found) > 0 {
		t.Errorf("no-resolver seam violated; os.Getwd referenced in: %v", found)
	}
}
