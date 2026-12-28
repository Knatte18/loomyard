// panebin_enforcement_test.go enforces that no pane or window creation site exists outside the named allowlists,
// and that the strand-pane chokepoint still composes the pane-binary prelude.
// It covers only the non-_test.go .go files directly inside internal/reedengine,
// not internal/reedengine/render/ or any sibling package.
// It is a tripwire over string literals: a pane created by a helper in another package is not seen,
// nor is one created through a "split-window" value assembled from fragments or held in a variable defined elsewhere.
// It spawns no process, so it carries no build tag.

package reedengine

import (
	"go/ast"
	"go/token"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// panebinScanMinFiles is the plausible floor for how many non-test .go files internal/reedengine holds.
// It guards against a misconfigured directory read passing vacuously instead of failing.
const panebinScanMinFiles = 10

// reedengineScanDir is the module-relative package directory the reedengine enforcement scans walk.
const reedengineScanDir = "internal/reedengine"

// paneCreationAllowlist names the files in this package permitted to contain the "split-window" string literal, each with the reason.
var paneCreationAllowlist = []scankit.Entry{
	{
		Key: "internal/reedengine/spawn.go",
		Why: "the chokepoint itself: the one strand-pane split, which composes the pane-binary prelude via composePaneLaunchLine before every send-keys",
	},
	{
		Key: "internal/reedengine/selvagepane.go",
		Why: "Selvage's own split, exempt by name per the Pane Binary Resolution clause: Selvage is a one-row status band with no operator input and no lym invocation",
	},
	{
		Key: "internal/reedengine/probe.go",
		Why: "lists \"split-window\" as a required subcommand NAME in requiredSubcommands; it issues no split of its own",
	},
}

// windowCreationAllowlist lists the files in this package that may contain the "new-window" string literal;
// each entry gives the reason.
var windowCreationAllowlist = []scankit.Entry{
	{
		Key: "internal/reedengine/spawn.go",
		Why: "the one window-creation helper, newWindowLocked: own windows open through it with a bare shell pane that then runs the same prelude-composing tail as every strand pane, and OpenPausedWindow opens its `lym` command through it, composed by composeWindowCommand, which carries the pane-binary prelude; Selvage's new window opens through it with the operator's plain shell, exempt as Selvage's split is",
	},
	{
		Key: "internal/reedengine/probe.go",
		Why: "lists \"new-window\" as a required subcommand NAME in requiredSubcommands; it issues no window of its own",
	},
}

//testtiming:keep pins that no file outside the pane-creation allowlist holds the "split-window" string literal, so every strand pane is created through the prelude chokepoint; its covering tests run this code without asserting it
func TestPaneCreationSitesRouteThroughThePreludeChokepoint(t *testing.T) {
	tiergate.Require(t, 0)
	scans := []struct {
		literal   string
		allowlist []scankit.Entry
		advice    string
	}{
		{`"split-window"`, paneCreationAllowlist, "route the split through launchStrandLocked instead"},
		{`"new-window"`, windowCreationAllowlist, "route the window through newWindowLocked instead"},
	}
	for _, scan := range scans {
		allow := scankit.NewAllowlist(scan.allowlist)

		var failures []string
		scanned := scankit.Walk(t, scankit.Options{Roots: []string{reedengineScanDir}, Shallow: true}, func(f *scankit.File) {
			// The scan reads the AST, not raw bytes, so that a comment mentioning a scanned literal never trips it.
			if !fileContainsStringLiteral(f.AST(t, 0), scan.literal) {
				return
			}
			if allow.Allowed(f.Rel) {
				return
			}
			failures = append(failures, f.Rel)
		})

		scankit.RequireFloor(t, scanned, panebinScanMinFiles, "panebin enforcement")
		allow.RequireNoStale(t)

		if len(failures) > 0 {
			t.Errorf("pane-creation chokepoint violated (see reedengine's package doc): %v carries a %s literal outside the named allowlist -- %s", failures, scan.literal, scan.advice)
		}
	}
}

//testtiming:keep pins launchStrandLocked still calling composePaneLaunchLine, so the allowlisted chokepoint cannot become a plain pass-through; its covering tests run this code without asserting it
func TestLaunchStrandLockedStillComposesThePrelude(t *testing.T) {
	tiergate.Require(t, 0)
	var fn *ast.FuncDecl
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{reedengineScanDir}, Shallow: true}, func(f *scankit.File) {
		if f.Rel != reedengineScanDir+"/spawn.go" {
			return
		}
		for _, decl := range f.AST(t, 0).Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Name.Name != "launchStrandLocked" {
				continue
			}
			fn = fd
			break
		}
	})
	scankit.RequireFloor(t, scanned, panebinScanMinFiles, "launchStrandLocked scan")
	if fn == nil {
		t.Fatal("spawn.go: launchStrandLocked function declaration not found")
	}

	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		ident, ok := call.Fun.(*ast.Ident)
		if ok && ident.Name == "composePaneLaunchLine" {
			found = true
		}
		return true
	})
	if !found {
		t.Error("launchStrandLocked's body contains no call to composePaneLaunchLine -- the chokepoint no longer composes the pane-binary prelude")
	}
}

// fileContainsStringLiteral reports whether astFile contains an *ast.BasicLit whose value is quoted:
// the string literal as written in source.
func fileContainsStringLiteral(astFile *ast.File, quoted string) bool {
	found := false
	ast.Inspect(astFile, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		if lit.Value == quoted {
			found = true
		}
		return true
	})
	return found
}
