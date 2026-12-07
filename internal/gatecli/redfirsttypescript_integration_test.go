// redfirsttypescript_integration_test.go drives the typescript path of `lym gate red-first`.
// It runs over a real export of the base.
// The hub is a hubforge hub whose prime worktree holds the base's commit, with the diff left uncommitted on top.
// Only the tier runs are stood in for, with copies of the vitest recordings under testdata/junit.
// The hub's build step, where a row sets one, is a real shell command standing in for the install.
// It is Tier 1: it builds a hub and spawns git and a shell.

package gatecli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// typescriptInstallMarker is the worktree-relative file of the fixture's installed packages.
// typescriptInstalled is its text.
const (
	typescriptInstallMarker = "node_modules/.package-lock.json"
	typescriptInstalled     = "{}\n"
)

// typescriptCallFixture is the worktree of a typescript call test.
// It holds a module and a test file under web/src, and a test helper under web/test.
// The diff changes the module and the helper, and the test file when it names one.
type typescriptCallFixture struct {
	// testFile is the base name of the changed test file under web/src; empty for a diff that changes none.
	testFile string
}

func (f typescriptCallFixture) testPath() string {
	return "web/src/" + f.testFile
}

// changed returns the worktree-relative slash paths that differ between the base and the working tree.
func (f typescriptCallFixture) changed() []string {
	changed := []string{"web/src/halve.ts", "web/test/helpers.ts"}
	if f.testFile != "" {
		changed = append(changed, f.testPath())
	}
	return changed
}

// baseFiles returns the files of the base's commit.
func (f typescriptCallFixture) baseFiles() map[string]string {
	files := map[string]string{"web/src/halve.ts": "base halve\n", "web/test/helpers.ts": "base helpers\n"}
	if f.testFile != "" {
		files[f.testPath()] = "base test\n"
	}
	return files
}

// headFiles returns the files of the working tree; installed adds its installed packages at the root.
func (f typescriptCallFixture) headFiles(installed bool) map[string]string {
	files := map[string]string{"web/src/halve.ts": "head halve\n", "web/test/helpers.ts": "head helpers\n"}
	if f.testFile != "" {
		files[f.testPath()] = "head test\n"
	}
	if installed {
		files[typescriptInstallMarker] = typescriptInstalled
	}
	return files
}

// checkoutFiles returns the files a checkout of the base holds when a tier runs.
// They are the base's module, the working tree's test file and helper, and the linked packages.
func (f typescriptCallFixture) checkoutFiles() map[string]string {
	return map[string]string{
		"web/src/halve.ts": "base halve\n", "web/test/helpers.ts": "head helpers\n", f.testPath(): "head test\n", typescriptInstallMarker: typescriptInstalled,
	}
}

// typescriptTierRuns stands in for the tier runs of a typescript call.
// A run of a tier writes a copy of the recording the test names, and checks the request and the checkout it gets.
type typescriptTierRuns struct {
	t       *testing.T
	fixture typescriptCallFixture
	// recording is the file under testdata/junit every run writes unchanged; empty writes none.
	recording string
	// exit is the exit code of every run.
	exit int
	// wantTargets are the targets every run takes.
	wantTargets []string
	// tiers are the tiers run so far, in order.
	tiers []int
}

func (r *typescriptTierRuns) run(_ context.Context, out io.Writer, request testRequest) int {
	r.t.Helper()
	checkout := request.checkoutRoot
	if len(request.tiers) != 1 || !request.noCarry {
		r.t.Errorf("tier run request = tiers %v, noCarry %v; want one tier and no carry", request.tiers, request.noCarry)
		return 1
	}
	r.tiers = append(r.tiers, request.tiers[0])
	if !slices.Equal(request.targets, r.wantTargets) {
		r.t.Errorf("tier run targets = %v; want %v", request.targets, r.wantTargets)
	}
	if inside, err := filepath.Rel(checkout, request.junitFile); err == nil && !strings.HasPrefix(inside, "..") {
		r.t.Errorf("tier run JUnit file %s lies inside the checkout %s; want it outside", request.junitFile, checkout)
	}
	for rel, want := range r.fixture.checkoutFiles() {
		if got, err := os.ReadFile(filepath.Join(checkout, filepath.FromSlash(rel))); err != nil || string(got) != want {
			r.t.Errorf("checkout %s = %q, %v; want %q", rel, got, err, want)
		}
	}
	if r.recording != "" {
		data, err := os.ReadFile(filepath.Join("testdata", "junit", r.recording))
		if err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(request.junitFile, data, 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	_, _ = io.WriteString(out, "vitest ran\n")
	return r.exit
}

func TestTypeScriptRedFirstCallRun_RunsTheChangedTestFilesInACheckoutOfTheBase(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// Each recording's classnames and suite names are paths from vitest's root, which the tier's dir web is.
	failing := typescriptCallFixture{testFile: "failing.test.ts"}
	broken := typescriptCallFixture{testFile: "broken.test.ts"}
	passing := typescriptCallFixture{testFile: "passing.test.ts"}
	const makesPackages = "mkdir -p node_modules && printf '{}\\n' > " + typescriptInstallMarker

	rows := []struct {
		name    string
		fixture typescriptCallFixture
		// tierDir is the dir of the key's one tier; empty takes web.
		tierDir string
		// counter is the counter of the key's one tier; empty takes vitest.
		counter string
		// uninstalled leaves the worktree without installed packages, and build is the hub's build command.
		uninstalled bool
		build       string
		// recording is the file every tier run writes; empty writes none.
		recording string
		tierExit  int
		// wantTargets are the targets the tier run takes; nil takes the test file relative to web.
		wantTargets []string
		// wantRuns are the tiers the call runs, in order; none means the call runs no tier.
		wantRuns     []int
		wantExit     int
		wantContains []string
	}{
		{
			name: "ATestFileThatFailsOnTheBaseExitsZeroNamingIt", fixture: failing, recording: "vitest-failed.xml", tierExit: 1,
			wantRuns: []int{0}, wantExit: 0, wantContains: []string{`"ok":true`, `"red_tests":["web/src/failing.test.ts"]`},
		},
		{
			name: "ATestFileThatFailsToLoadOnTheBaseExitsZero", fixture: broken, recording: "vitest-load-error.xml", tierExit: 1,
			wantRuns: []int{0}, wantExit: 0, wantContains: []string{`"red_tests":["web/src/broken.test.ts"]`},
		},
		{
			name: "ATestFileThatPassesOnTheBaseExitsWithTheGreenCode", fixture: passing, recording: "vitest-passed.xml",
			wantRuns: []int{0}, wantExit: gateslot.RedFirstGreenExit, wantContains: []string{"does not show the bug"},
		},
		{
			name: "ARunThatWroteNoJUnitFileExitsOne", fixture: failing, tierExit: 1,
			wantRuns: []int{0}, wantExit: 1, wantContains: []string{"judged none of"},
		},
		{
			name: "ARunWhoseFileHoldsNoTestCaseNamesTheLoadFailureBound", fixture: passing, recording: "vitest-no-tests.xml",
			wantRuns: []int{0}, wantExit: gateslot.RedFirstUnjudgedExit,
			wantContains: []string{"the run of tier0 ran none of them: vitest recorded no test case", "a red-first gate passes this exit"},
		},
		{
			name: "ARunWhoseTestCasesNameNoChangedFileNamesVitestsRoot", fixture: passing, tierDir: ".", recording: "vitest-passed.xml",
			tierExit: 1, wantTargets: []string{"web/src/passing.test.ts"},
			wantRuns: []int{0}, wantExit: gateslot.RedFirstUnjudgedExit,
			wantContains: []string{"the run of tier0 exited 1 and ran none of them", "the tier's dir must be vitest's root"},
		},
		{
			name: "AWorktreeWithNoNodeModulesBuildsThemThereAndLinksThem", fixture: failing, uninstalled: true, build: makesPackages,
			recording: "vitest-failed.xml", tierExit: 1,
			wantRuns: []int{0}, wantExit: 0, wantContains: []string{`"red_tests":["web/src/failing.test.ts"]`},
		},
		{
			name: "ABuildThatFailsInTheWorktreeExitsOneNamingItsExit", fixture: failing, uninstalled: true, build: "exit 3",
			wantExit: 1, wantContains: []string{"gate.build exited 3 in the worktree"},
		},
		{
			name: "ABuildThatMakesNoNodeModulesExitsOneNamingThem", fixture: failing, uninstalled: true, build: "true",
			wantExit: 1, wantContains: []string{"made no npm package directory node_modules there", typescriptHubGuide},
		},
		{
			name: "ADiffThatChangesNoTestFileExitsWithTheNoTestCode", fixture: typescriptCallFixture{},
			wantExit: gateslot.RedFirstNoTestExit, wantContains: []string{"adds or changes no test", gateslot.NoTestSeamTitle},
		},
		{
			name: "AKeyWithNoVitestTierCannotBeJudged", fixture: failing, counter: "pytest",
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"holds {targets} and has counter vitest"},
		},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tier := gateslot.Tier{Command: "npx vitest run {targets} {args}", Dir: "web", Counter: langtable.CounterVitest.String(), Results: resultsJUnit}
			if tt.tierDir != "" {
				tier.Dir = tt.tierDir
			}
			if tt.counter != "" {
				tier.Counter = tt.counter
			}
			cfg := gateslot.Config{Scoper: "typescript", Languages: langtable.Shipped(), Tiers: map[string]gateslot.Tier{tierName(0): tier}}
			if tt.build != "" {
				cfg.Build = gateslot.BuildStep{Command: tt.build, Dir: ".", TimeoutMin: 1}
			}
			wantTargets := tt.wantTargets
			if wantTargets == nil {
				wantTargets = []string{"src/" + tt.fixture.testFile}
			}
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			prime := h.PrimeWorktree()
			plankit.WriteTree(t, prime, tt.fixture.baseFiles())
			gitkit.Git(t, prime, "add", "web")
			gitkit.Git(t, prime, "commit", "-q", "-m", "seed the typescript fixture")
			base := gitkit.RevParse(t, prime, "HEAD")
			plankit.WriteTree(t, prime, tt.fixture.headFiles(!tt.uninstalled))

			fabric := hubforge.OpenFabric(t, h)
			runs := &typescriptTierRuns{t: t, fixture: tt.fixture, recording: tt.recording, exit: tt.tierExit, wantTargets: wantTargets}
			call := checkoutRedFirstCall{
				request: redFirstRequest{gate: "rf", run: testRequest{timeoutUnit: time.Minute}}, cfg: cfg,
				tiers: []int{0}, root: prime, location: h.Location, base: base, changed: tt.fixture.changed(),
				baseTree:   commitTree{fabric: fabric, rev: base},
				exportBase: func(dest string) error { return fabric.ExportCodeTreeAt(base, dest) },
				runTiers:   runs.run,
			}
			var out bytes.Buffer
			code := call.runTypeScript(context.Background(), &out)
			if code != tt.wantExit {
				t.Errorf("runTypeScript() = exit %d, output %q; want exit %d", code, out.String(), tt.wantExit)
			}
			if diff := cmp.Diff(tt.wantRuns, runs.tiers); diff != "" {
				t.Errorf("runTypeScript() tier runs mismatch (-want +got):\n%s", diff)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(out.String(), want) {
					t.Errorf("runTypeScript() output = %q; want it to contain %q", out.String(), want)
				}
			}
			if tt.wantExit == 0 {
				if got, err := os.ReadFile(filepath.Join(prime, filepath.FromSlash(typescriptInstallMarker))); err != nil || string(got) != typescriptInstalled {
					t.Errorf("the worktree's installed packages after the call = %q, %v; want %q kept", got, err, typescriptInstalled)
				}
			}
		})
	}
}
