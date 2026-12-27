// redfirst.go implements `lym gate red-first`, which proves a bug fix's test was red before the fix.
// It runs the tests the worktree's diff adds or changes once on the code of the diff's base.

package gatecli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pythonimpact"
	"github.com/Knatte18/loomyard/internal/testreach"
	"github.com/Knatte18/loomyard/internal/typescriptimpact"
)

// redFirstVerb labels the refusals of `lym gate red-first`.
const redFirstVerb = "gate red-first"

// verbDiffBase returns the commit a verb diffs from, or a refusal when there is none.
// requested is the verb's --base value.
// It is a commit the repository holds, or empty for the merge base with the parent branch.
// verb labels the refusal, such as "gate red-first".
func verbDiffBase(location *lymcwd.Location, fabric *fabricengine.Fabric, requested, verb string) (string, string) {
	if requested != "" {
		if !fabric.CommitExists(requested) {
			return "", fmt.Sprintf("%s: --base %q names no commit; way forward: pass the SHA of a commit the repository holds", verb, requested)
		}
		return requested, ""
	}
	base, found, err := parentMergeBase(location)
	switch {
	case err != nil:
		return "", fmt.Sprintf("%s: read the merge base with the parent branch: %v; way forward: re-run the same command", verb, err)
	case !found:
		return "", verb + ": the worktree has no parent branch to diff from; way forward: pass --base with the commit to diff from"
	}
	return base, ""
}

// noSeamWayForward returns the way forward of a refusal that only the run's parent can lift.
func noSeamWayForward() string {
	return fmt.Sprintf("the run's parent records the bug as having no seam a test can reach, "+
		"with `lym loom decision add` under a title opening %q", gateslot.NoTestSeamTitle)
}

// redFirstRequest is one `lym gate red-first` invocation after flag parsing.
type redFirstRequest struct {
	// gate is the --gate key whose tiers run the tests.
	gate string
	// base is the --base revision, empty for the merge base with the parent branch.
	base string
	// run carries the go command, the units, the delays and the stderr of the tier run;
	// the verb fills the rest.
	run testRequest
}

// redFirstCmd builds `lym gate red-first`.
// The parameters are those of the tier run the verb starts.
func redFirstCmd(goBinary string, samplePeriod, preTierCeiling, timeoutUnit, rerunDelay, pipeWaitDelay time.Duration) *cobra.Command {
	var gate, base string
	cmd := &cobra.Command{
		Use:         "red-first",
		Short:       "run the tests the worktree's diff adds or changes on the base's code and report whether any failed there",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `red-first proves that a bug fix's test was red before the fix.
It takes the tests the worktree's diff adds or changes, from --base, else the merge base with the parent branch.
It runs them through the tiers of the gate key --gate names, on the code of that base, never the key's lints or its scope.
In a hub of several languages each language's changed tests run once, through the key's tiers of that language.
Under the go scoper a Go build overlay puts the base's production files and the non-Go files they embed back.
Under the dotnet, python and typescript scopers it runs them in a checkout of the base,
where the changed test-side files keep their working-tree text.
A Python or TypeScript checkout links in the worktree's ` + pythonimpact.VenvDirName + ` or ` + typescriptimpact.NodeModulesDirName + `;
when the worktree holds none, each build of those tiers, ` + gateslot.LanguageBuildKeyName("") + ` by default, runs once there first, on this machine.
A test that does not build or import on the base counts as failing there,
except a TypeScript test file that vitest records neither as a test case nor as a failing suite, which reads unjudged.
It exits 0 when a changed test failed on the base, and prints the red tests.
It exits ` + fmt.Sprint(gateslot.RedFirstGreenExit) + ` when every changed test passed on the base, since such a test does not show the bug.
It exits ` + fmt.Sprint(gateslot.RedFirstNoTestExit) + ` when the diff adds or changes no test.
It exits ` + fmt.Sprint(gateslot.RedFirstUnjudgedExit) + ` when the run cannot judge the tests on the base:
when they are of a language whose tests it cannot run on the base, such as none,
or when the changed tests cannot be selected, no tier of the key can run them, or a changed test ran in no tier.
It exits 1 for a refusal, when the build the run needs is undeclared, fails or makes nothing to link,
or when tests ran and the run judged none of them.
The package doc of internal/gatecli gives each scoper's selection and judgement.

Examples:

  lym gate red-first --gate darn-write
  lym gate red-first --gate darn-write --base 3f2a9c1`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runRedFirst(cmd.Context(), cmd.OutOrStdout(), redFirstRequest{
				gate: gate, base: base,
				run: testRequest{
					goBinary: goBinary, samplePeriod: samplePeriod, preTierCeiling: preTierCeiling, timeoutUnit: timeoutUnit,
					rerunDelay: rerunDelay, pipeWaitDelay: pipeWaitDelay, stderr: cmd.ErrOrStderr(),
					farmGrace: defaultFarmGrace, farmSetup: defaultFarmSetup,
				},
			}))
			return nil
		},
	}
	cmd.Flags().StringVar(&gate, "gate", "", "key of "+keyName(gatesKey)+" whose tiers run the tests; required")
	cmd.Flags().StringVar(&base, "base", "", "commit whose code the tests run on; default the merge base with the parent branch")
	return cmd
}

// runRedFirst resolves the worktree's diff and runs its changed tests on the base's code.
// It returns the verb's exit code.
// The code is 0 when a changed test failed on the base.
// It is gateslot.RedFirstGreenExit when all passed.
// It is gateslot.RedFirstNoTestExit when the diff holds no changed test.
// It is gateslot.RedFirstUnjudgedExit when changed tests cannot be selected or run on the base, or ran in no tier.
// It is 1 for a refusal, a failed build the run needs, or a run that ran tests and judged none of them.
// After a terminating signal the code is 128 plus the signal number.
// In a hub of several languages a red test of one decides alone, and then a refusal, unjudged tests and green tests.
func runRedFirst(ctx context.Context, out io.Writer, request redFirstRequest) int {
	if request.gate == "" {
		return output.Err(out, redFirstVerb+": --gate names no gate key; way forward: pass --gate with a key of "+keyName(gatesKey)+", then re-run the same command")
	}
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: cannot read the working directory: %v; way forward: re-run the same command", redFirstVerb, err))
	}
	location, inHub, err := resolveHub(cwd)
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: %v; way forward: re-run the same command", redFirstVerb, err))
	}
	if !inHub {
		return output.Err(out, fmt.Sprintf("%s: %s is in no hub, and the gate keys live in a hub; way forward: run lym gate red-first from a worktree of the hub", redFirstVerb, cwd))
	}
	cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(location))
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: cannot read the hub's gate config: %v; way forward: take the step it names, then re-run the same command", redFirstVerb, err))
	}
	cfg = cfg.WithDefaultDir(location.AnchorRel)
	if names := cfg.HubLanguages(); !slices.ContainsFunc(names, func(name string) bool { return runsRedFirst(cfg, name) }) {
		return redFirstCannotJudge(cannotRunOnBase(names)).print(out)
	}
	tiers, err := cfg.TierList(request.gate)
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: --gate %q: %v", redFirstVerb, request.gate, err))
	}
	if len(tiers) == 0 {
		return output.Err(out, fmt.Sprintf("%s: --gate %q runs no tier, since the hub declares none; way forward: declare tier0 with lym config gate from the prime, then re-run the same command", redFirstVerb, request.gate))
	}
	hubEnv, err := envconfig.LoadConfig(configDirs(location, inHub))
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: cannot read the env config: %v; way forward: take the step it names, then re-run the same command", redFirstVerb, err))
	}
	root := location.WorktreePath()
	fabric, err := fabricengine.Open(location)
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: %v; way forward: re-run the same command", redFirstVerb, err))
	}
	base, refusal := verbDiffBase(location, fabric, request.base, redFirstVerb)
	if refusal != "" {
		return output.Err(out, refusal)
	}
	changed, err := impactset.ChangedPaths(ctx, root, base)
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: %v; way forward: re-run the same command", redFirstVerb, err))
	}
	return runLanguagesRedFirst(ctx, redFirstLanguages(cfg, request.gate, tiers), redFirstDiff{
		request: request, cfg: cfg, tiers: tiers, root: root, base: base, changed: changed,
		baseTree: commitTree{fabric: fabric, rev: base}, fabric: fabric, location: location, hubEnv: hubEnv,
	}).print(out)
}

// redFirstDiff is one red-first call's resolved diff.
type redFirstDiff struct {
	request redFirstRequest
	// cfg is the hub's gate config; a run of one language's tests gets the config's view of that language.
	cfg gateslot.Config
	// tiers are the tier numbers of the gate key, at least one; a run of one language's tests gets that language's alone.
	tiers []int
	// root is the worktree root.
	root string
	// base is the commit whose code the tests run on.
	base string
	// changed are the worktree-relative slash paths that differ between base and the working tree.
	changed []string
	// baseTree reads the files of the base commit.
	baseTree commitTree
	fabric   *fabricengine.Fabric
	// location is the worktree's place in its hub, and hubEnv the hub env module's variables.
	location *lymcwd.Location
	hubEnv   envconfig.Config
}

// redFirstKinds holds the gate's code for each red-first kind the language table declares.
// The code runs a diff's changed tests of one language on the diff's base.
// It is nil for a kind that cannot run them.
var redFirstKinds = map[langtable.RedFirstKind]func(ctx context.Context, diff redFirstDiff) redFirstReport{
	langtable.RedFirstNone:               nil,
	langtable.RedFirstGoOverlay:          runGoOverlayRedFirst,
	langtable.RedFirstDotnetCheckout:     runDotnetCheckoutRedFirst,
	langtable.RedFirstPythonCheckout:     runPythonCheckoutRedFirst,
	langtable.RedFirstTypeScriptCheckout: runTypeScriptCheckoutRedFirst,
}

// runPythonCheckoutRedFirst runs the pytest test functions diff adds or changes in a checkout of the base.
func runPythonCheckoutRedFirst(ctx context.Context, diff redFirstDiff) redFirstReport {
	return checkoutCallOf(diff).runPython(ctx)
}

// runTypeScriptCheckoutRedFirst runs the vitest test files diff adds or changes in a checkout of the base.
func runTypeScriptCheckoutRedFirst(ctx context.Context, diff redFirstDiff) redFirstReport {
	return checkoutCallOf(diff).runTypeScript(ctx)
}

// runGoOverlayRedFirst runs the Go tests diff adds or changes under an overlay of the base's production files.
func runGoOverlayRedFirst(ctx context.Context, diff redFirstDiff) redFirstReport {
	module, err := goModuleOf(diff.cfg, diff.root)
	if err != nil {
		return redFirstRefusal("%v; way forward: set the dir of the hub's lowest Go tier to the Go module's root with lym config gate from the prime, then re-run the same command", err)
	}
	tests, err := changedTestsAt(diff.baseTree, workingTree{root: diff.root}, module, diff.changed)
	if err != nil {
		return redFirstRefusal("find the tests the diff changes: %v; way forward: fix the file it names, then re-run the same command", err)
	}
	if len(tests) == 0 {
		return redFirstNoTest(diff.base)
	}
	return redFirstCall{
		request: diff.request, tiers: diff.tiers, root: diff.root, module: module, base: diff.base, changed: diff.changed, tests: tests, baseTree: diff.baseTree,
		runTiers: runTest,
	}.run(ctx)
}

// runDotnetCheckoutRedFirst runs the C# test methods diff adds or changes in a checkout of the base.
func runDotnetCheckoutRedFirst(ctx context.Context, diff redFirstDiff) redFirstReport {
	return dotnetRedFirstCall{
		request: diff.request, cfg: diff.cfg, tiers: diff.tiers, root: diff.root, base: diff.base, changed: diff.changed, baseTree: diff.baseTree,
		exportBase: func(dest string) error { return diff.fabric.ExportCodeTreeAt(diff.base, dest) },
		runTiers:   runTest,
	}.run(ctx)
}

// redFirstCall is one run of a diff's changed tests on its base, once the diff is resolved.
type redFirstCall struct {
	request redFirstRequest
	// tiers are the tier numbers of the gate key, which run the tests.
	tiers []int
	// root is the worktree root and module the Go module the tests belong to, or are nested in.
	root   string
	module goModule
	// base is the commit whose production code the tests run on.
	base string
	// changed are the worktree-relative slash paths that differ between base and the working tree.
	changed []string
	// tests are the tests the diff adds or changes, at least one.
	tests []testreach.ChangedTest
	// baseTree reads the files of the base commit.
	baseTree sourceTree
	// runTiers runs one package's tests through the gate key's tiers and returns the exit code.
	runTiers func(ctx context.Context, out io.Writer, request testRequest) int
}

// run runs the changed tests with the base's production files and the non-Go files they embed
// in place of the working tree's.
// A test of one package never runs by another's name.
// The tier runs' output and failure reports go to the verb's stderr as they come.
func (c redFirstCall) run(ctx context.Context) redFirstReport {
	dir, err := lymtemp.MkdirTemp("red-first-")
	if err != nil {
		return redFirstRefusal("cannot make the overlay directory: %v; way forward: re-run the same command", err)
	}
	defer os.RemoveAll(dir)
	modules, err := goModulesWithNested(c.module)
	if err != nil {
		return redFirstRefusal("%v; way forward: fix the go.mod it names, then re-run the same command", err)
	}
	replace, err := baseOverlay(dir, c.root, c.module, c.changed, c.baseTree)
	if err != nil {
		return redFirstRefusal("%v; way forward: re-run the same command", err)
	}
	overlayPath, err := writeOverlay(dir, replace)
	if err != nil {
		return redFirstRefusal("cannot write the overlay: %v; way forward: re-run the same command", err)
	}

	stderr := c.request.run.stderr
	if stderr == nil {
		stderr = io.Discard
	}
	labels := testLabels(c.tests)
	printLine(&lockedWriter{w: stderr}, fmt.Sprintf("%s: running %s on the code of %s; the overlay replaces %d files", redFirstVerb, strings.Join(labels, ", "), c.base, len(replace)))

	runCtx, caught, stop := catchTerminatingSignals(ctx)
	defer stop()
	var red []testreach.ChangedTest
	unjudgedCode := 0
	for _, group := range testsByPackage(c.tests) {
		var captured bytes.Buffer
		sink := &lockedWriter{w: io.MultiWriter(&captured, stderr)}
		run := c.request.run
		run.tiers = c.tiers
		// `go test` takes a package only from the module it runs in.
		module := moduleOfPackage(modules, group[0].Package)
		run.dir = module.dir
		run.targets = testTargetsOf(module, group)
		run.args = []string{"-overlay=" + overlayPath, "-run=^(" + strings.Join(testNamesOf(group), "|") + ")$"}
		run.stderr = sink
		code := c.runTiers(runCtx, sink, run)
		if caught.Load() != 0 {
			return redFirstCancelled(exitAfterSignal(caught, 1))
		}
		verdict := judgeRedFirst(code, captured.String(), group)
		red = append(red, verdict.red...)
		if verdict.outcome == redFirstUnjudged && unjudgedCode == 0 {
			unjudgedCode = code
		}
	}

	return redFirstJudged(c.base, labels, testLabels(red), unjudgedCode, nil)
}

// testsByPackage splits tests into one slice per package, in the order of each package's first test.
func testsByPackage(tests []testreach.ChangedTest) [][]testreach.ChangedTest {
	var groups [][]testreach.ChangedTest
	index := map[string]int{}
	for _, test := range tests {
		i, seen := index[test.Package]
		if !seen {
			i = len(groups)
			index[test.Package] = i
			groups = append(groups, nil)
		}
		groups[i] = append(groups[i], test)
	}
	return groups
}

// redFirstOutcome is what a run of the changed tests on the base showed.
type redFirstOutcome int

// The outcomes of a run of the changed tests on the base.
const (
	// redFirstUnjudged is a run that named none of the tests as failed and did not pass.
	redFirstUnjudged redFirstOutcome = iota
	// redFirstRed is a run in which a changed test failed.
	redFirstRed
	// redFirstGreen is a run in which every changed test passed.
	redFirstGreen
)

// redFirstVerdict is the judgement of a run of the changed tests on the base.
type redFirstVerdict struct {
	outcome redFirstOutcome
	// red are the changed tests that failed on the base; set for redFirstRed.
	red []testreach.ChangedTest
}

// judgeRedFirst judges a tier run of tests on the base from its exit code and its captured output.
// An exit code 0 is green.
// Otherwise a test is red in one of two cases.
// The output's failure report names its package and name as failed under a tier or guard run.
// What else the report holds does not matter.
// Or it names its package as failed outside any test, which is how a test that does not build on the base fails.
// A failing run that makes no test red judged none of them.
func judgeRedFirst(exitCode int, captured string, tests []testreach.ChangedTest) redFirstVerdict {
	if exitCode == 0 {
		return redFirstVerdict{outcome: redFirstGreen}
	}
	failed := gateslot.NamedFailedTests(captured)
	outside := gateslot.PackagesFailedOutsideTests(captured)
	var red []testreach.ChangedTest
	for _, test := range tests {
		named := slices.ContainsFunc(failed, func(f gateslot.FailedTest) bool {
			return f.Tier >= 0 && f.Package == test.Package && f.Test == test.Name
		})
		if named || slices.Contains(outside, test.Package) {
			red = append(red, test)
		}
	}
	if len(red) == 0 {
		return redFirstVerdict{outcome: redFirstUnjudged}
	}
	return redFirstVerdict{outcome: redFirstRed, red: red}
}

// changedTestsAt returns the tests the working tree head adds or changes against the tree base.
// changed are the worktree-relative slash paths that differ between the two.
// It covers the `_test.go` files of each package of module, or of a module nested in it, that holds a changed one.
// Each test's package is under its own module's import path.
func changedTestsAt(base, head sourceTree, module goModule, changed []string) ([]testreach.ChangedTest, error) {
	modules, baseFiles, headFiles, err := testFileSets(base, head, module, changed)
	if err != nil {
		return nil, err
	}
	var tests []testreach.ChangedTest
	for i, holder := range modules {
		changedTests, err := testreach.ChangedTests(testreachModule(holder), baseFiles[i], headFiles[i])
		if err != nil {
			return nil, err
		}
		tests = append(tests, changedTests...)
	}
	return tests, nil
}

// testFileSets reads the `_test.go` files of each package of module that holds a changed one, in the trees base and head.
// changed are the worktree-relative slash paths that differ between the two.
// It returns module and the modules nested in it, and per module the files of each tree that lie in its packages,
// so a package of a nested module counts under that module.
func testFileSets(base, head sourceTree, module goModule, changed []string) ([]goModule, []testreach.FileSet, []testreach.FileSet, error) {
	modules, err := goModulesWithNested(module)
	if err != nil {
		return nil, nil, nil, err
	}
	dirs := map[string]bool{}
	for _, rel := range changed {
		if dir := path.Dir(rel); strings.HasSuffix(rel, "_test.go") && isModulePackage(module.rel, dir) {
			dirs[dir] = true
		}
	}
	baseFiles, headFiles := make([]testreach.FileSet, len(modules)), make([]testreach.FileSet, len(modules))
	for i := range modules {
		baseFiles[i], headFiles[i] = testreach.FileSet{}, testreach.FileSet{}
	}
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		// The modules are sorted by directory, so the last one holding dir is the deepest.
		holder := 0
		for i, nested := range modules {
			if inModule(nested.rel, dir) {
				holder = i
			}
		}
		for _, side := range []struct {
			tree  sourceTree
			files testreach.FileSet
		}{{base, baseFiles[holder]}, {head, headFiles[holder]}} {
			names, err := side.tree.goFiles(dir)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("list the Go files of %s: %w", dir, err)
			}
			for _, name := range names {
				if !strings.HasSuffix(name, "_test.go") {
					continue
				}
				data, found, err := side.tree.file(path.Join(dir, name))
				if err != nil {
					return nil, nil, nil, fmt.Errorf("read %s: %w", path.Join(dir, name), err)
				}
				if found {
					side.files[path.Join(dir, name)] = data
				}
			}
		}
	}
	return modules, baseFiles, headFiles, nil
}

// baseOverlay writes into dir the base's text of each changed file of module that the base's build reads.
// Those are the production Go files and the non-Go files a production Go file at the base embeds.
// It returns the overlay's replacements: the absolute working-tree path of the file, mapped to the written copy.
// A file the base lacks maps to "", which the Go overlay reads as deleted.
// changed are the worktree-relative slash paths that differ between base and the working tree under root.
// These files are left as the working tree holds them:
// a test file, a Go file outside the module's packages or under testdata, a file outside the module,
// and a non-Go file no production file embeds.
// They are the tests' inputs, or nothing the build reads.
func baseOverlay(dir, root string, module goModule, changed []string, base sourceTree) (map[string]string, error) {
	replace := map[string]string{}
	for i, rel := range changed {
		if strings.HasSuffix(rel, "_test.go") {
			continue
		}
		if strings.HasSuffix(rel, ".go") {
			if !isModulePackage(module.rel, path.Dir(rel)) {
				continue
			}
		} else {
			if !inModule(module.rel, path.Dir(rel)) {
				continue
			}
			// The go command reads an embedded file through the overlay too.
			embedded, err := embeddedAtBase(base, module.rel, rel)
			if err != nil {
				return nil, err
			}
			if !embedded {
				continue
			}
		}
		data, found, err := base.file(rel)
		if err != nil {
			return nil, fmt.Errorf("read %s at the base: %w", rel, err)
		}
		copyPath := ""
		if found {
			copyPath = filepath.Join(dir, fmt.Sprintf("%d-%s", i, path.Base(rel)))
			if err := os.WriteFile(copyPath, data, 0o600); err != nil {
				return nil, fmt.Errorf("write the base copy of %s: %w", rel, err)
			}
		}
		replace[filepath.Join(root, filepath.FromSlash(rel))] = copyPath
	}
	return replace, nil
}

// goEmbedDirective opens the comment line that names the files a Go package embeds.
// A space or a tab separates it from its patterns.
const goEmbedDirective = "//go:embed"

// embeddedAtBase reports whether a production Go file of base embeds the worktree-relative slash path rel.
// The Go files that count are those in rel's directory
// and in each directory above it, up to the module's root at moduleRel.
// A pattern embeds rel when it matches rel's path below the Go file's directory, or a directory rel lies under.
func embeddedAtBase(base sourceTree, moduleRel, rel string) (bool, error) {
	dir := path.Dir(rel)
	for {
		names, err := base.goFiles(dir)
		if err != nil {
			return false, fmt.Errorf("list the Go files of %s at the base: %w", dir, err)
		}
		below := strings.TrimPrefix(rel, dir+"/")
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			source, _, err := base.file(path.Join(dir, name))
			if err != nil {
				return false, fmt.Errorf("read %s at the base: %w", path.Join(dir, name), err)
			}
			if slices.ContainsFunc(embedPatterns(source), func(pattern embedPattern) bool { return embedPatternMatches(pattern, below) }) {
				return true, nil
			}
		}
		if dir == moduleRel || dir == "." {
			return false, nil
		}
		dir = path.Dir(dir)
	}
}

// embedPattern is one pattern of an embed directive.
type embedPattern struct {
	// glob is the pattern, unquoted and without its `all:` prefix.
	glob string
	// all is whether the pattern carried the `all:` prefix.
	// Such a pattern embeds the files of a directory whose names open with a dot or an underscore too.
	all bool
}

// embedPatterns returns the patterns of every embed directive in the Go source.
// It reads a directive's arguments as Go does:
// a double-quoted or backtick-quoted argument runs to its closing quote, and any other argument ends at whitespace.
// An argument with a malformed quote ends the directive's patterns.
func embedPatterns(source []byte) []embedPattern {
	var patterns []embedPattern
	for line := range strings.Lines(string(source)) {
		rest, found := strings.CutPrefix(strings.TrimSpace(line), goEmbedDirective)
		if !found || rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
			continue
		}
		for rest = strings.TrimLeft(rest, " \t"); rest != ""; rest = strings.TrimLeft(rest, " \t") {
			var field string
			if rest[0] == '"' || rest[0] == '`' {
				quoted, err := strconv.QuotedPrefix(rest)
				if err == nil {
					field, err = strconv.Unquote(quoted)
				}
				if err != nil {
					break
				}
				rest = rest[len(quoted):]
			} else {
				end := strings.IndexAny(rest, " \t")
				if end < 0 {
					end = len(rest)
				}
				field, rest = rest[:end], rest[end:]
			}
			glob, all := strings.CutPrefix(field, "all:")
			patterns = append(patterns, embedPattern{glob: glob, all: all})
		}
	}
	return patterns
}

// embedPatternMatches reports whether the embed pattern matches the slash path below, or a directory below lies under.
// A directory's subtree leaves out the names that open with a dot or an underscore, unless the pattern carries `all:`.
// A malformed pattern matches nothing, since the build that reads it fails anyway.
func embedPatternMatches(pattern embedPattern, below string) bool {
	for candidate := below; candidate != "."; candidate = path.Dir(candidate) {
		if matched, _ := path.Match(pattern.glob, candidate); !matched {
			continue
		}
		if candidate == below || pattern.all {
			return true
		}
		inside := strings.Split(strings.TrimPrefix(below, candidate+"/"), "/")
		if !slices.ContainsFunc(inside, func(name string) bool { return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") }) {
			return true
		}
	}
	return false
}

// writeOverlay writes the Go build overlay file that holds replace into dir and returns its path.
func writeOverlay(dir string, replace map[string]string) (string, error) {
	data, err := json.Marshal(struct{ Replace map[string]string }{replace})
	if err != nil {
		return "", err
	}
	overlayPath := filepath.Join(dir, "overlay.json")
	return overlayPath, os.WriteFile(overlayPath, data, 0o600)
}

// testTargetsOf returns the module-relative package of each of tests as a `go test` target, sorted and without repeats.
func testTargetsOf(module goModule, tests []testreach.ChangedTest) []string {
	seen := map[string]bool{}
	for _, test := range tests {
		if rel := module.relativePackage(test.Package); rel == "." {
			seen["."] = true
		} else {
			seen["./"+rel] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// testNamesOf returns the name of each of tests, sorted and without repeats.
func testNamesOf(tests []testreach.ChangedTest) []string {
	seen := map[string]bool{}
	for _, test := range tests {
		seen[test.Name] = true
	}
	return slices.Sorted(maps.Keys(seen))
}

// testLabels returns each of tests as `<package>.<Name>`.
func testLabels(tests []testreach.ChangedTest) []string {
	labels := make([]string, len(tests))
	for i, test := range tests {
		labels[i] = test.Package + "." + test.Name
	}
	return labels
}
