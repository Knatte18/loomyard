// redfirstpython_integration_test.go drives the python path of `lym gate red-first` over a real export of the base.
// The hub is a hubforge hub whose prime worktree holds the base's commit, with the diff left uncommitted on top.
// Only the tier runs are stood in for, with copies of the recordings under testdata/junit.
// It is Tier 1: it builds a hub and spawns git.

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

// pythonVenvConfig is the text of the fixture's virtual environment marker file.
const pythonVenvConfig = "home = /usr/bin\n"

// pythonCallFixture is the worktree of a python call test.
// It holds a module calc.py and a test file with its data under app, the tier's directory.
// The diff changes calc.py and data.json, and changes the test file from baseTests to headTests.
// The working tree also holds a virtual environment the base's commit lacks.
type pythonCallFixture struct {
	// testFile is the base name of the test file under app/tests.
	testFile             string
	baseTests, headTests string
}

func (f pythonCallFixture) testPath() string {
	return "app/tests/" + f.testFile
}

// changed returns the worktree-relative slash paths that differ between the base and the working tree.
func (f pythonCallFixture) changed() []string {
	return []string{"app/calc.py", f.testPath(), "app/tests/data.json"}
}

// baseFiles returns the files of the base's commit.
func (f pythonCallFixture) baseFiles() map[string]string {
	return map[string]string{"app/calc.py": "base calc\n", f.testPath(): f.baseTests, "app/tests/data.json": "base data\n"}
}

// headFiles returns the files of the working tree; withVenv adds its virtual environment.
func (f pythonCallFixture) headFiles(withVenv bool) map[string]string {
	files := map[string]string{"app/calc.py": "head calc\n", f.testPath(): f.headTests, "app/tests/data.json": "head data\n"}
	if withVenv {
		files["app/.venv/pyvenv.cfg"] = pythonVenvConfig
	}
	return files
}

// checkoutFiles returns the files a checkout of the base holds when a tier runs.
// They are the base's code, the working tree's tests and data and the linked environment.
func (f pythonCallFixture) checkoutFiles() map[string]string {
	return map[string]string{
		"app/calc.py": "base calc\n", f.testPath(): f.headTests, "app/tests/data.json": "head data\n", "app/.venv/pyvenv.cfg": pythonVenvConfig,
	}
}

// pythonCallConfig returns the gate config of a key whose tiers all run pytest in app and set results.
func pythonCallConfig(tiers []int, results string) gateslot.Config {
	declared := map[string]gateslot.Tier{}
	for _, number := range tiers {
		declared[tierName(number)] = gateslot.Tier{Command: "pytest {targets} {args}", Dir: "app", Results: results}
	}
	return gateslot.Config{Scoper: "python", Languages: langtable.Shipped(), Tiers: declared}
}

// pythonTierRuns stands in for the tier runs of a python call.
// A run of a tier writes a copy of the recording the test names for it, and checks the request and the checkout it gets.
type pythonTierRuns struct {
	t       *testing.T
	fixture pythonCallFixture
	// recordings maps a tier to the file under testdata/junit its run writes unchanged; a tier it lacks writes none.
	recordings map[int]string
	// exit is the exit code of every run.
	exit int
	// wantTests are the names of the test functions of the fixture's test file the runs take as targets, in order.
	wantTests []string
	// tiers are the tiers run so far, in order.
	tiers []int
	files []string
}

func (r *pythonTierRuns) run(_ context.Context, out io.Writer, request testRequest) int {
	r.t.Helper()
	checkout := request.checkoutRoot
	if len(request.tiers) != 1 || !request.noCarry {
		r.t.Errorf("tier run request = tiers %v, noCarry %v; want one tier and no carry", request.tiers, request.noCarry)
		return 1
	}
	tier := request.tiers[0]
	r.tiers = append(r.tiers, tier)
	var wantTargets []string
	for _, name := range r.wantTests {
		wantTargets = append(wantTargets, filepath.Join(checkout, "app", "tests", r.fixture.testFile+"::"+name))
	}
	if !slices.Equal(request.targets, wantTargets) {
		r.t.Errorf("tier run targets = %v; want %v", request.targets, wantTargets)
	}
	if inside, err := filepath.Rel(checkout, request.junitFile); err == nil && !strings.HasPrefix(inside, "..") {
		r.t.Errorf("tier run JUnit file %s lies inside the checkout %s; want it outside", request.junitFile, checkout)
	}
	if slices.Contains(r.files, request.junitFile) {
		r.t.Errorf("tier run JUnit file %s repeats an earlier run's; want one file per tier run", request.junitFile)
	}
	r.files = append(r.files, request.junitFile)
	for rel, want := range r.fixture.checkoutFiles() {
		if got, err := os.ReadFile(filepath.Join(checkout, filepath.FromSlash(rel))); err != nil || string(got) != want {
			r.t.Errorf("checkout %s = %q, %v; want %q", rel, got, err, want)
		}
	}
	if recording, writes := r.recordings[tier]; writes {
		data, err := os.ReadFile(filepath.Join("testdata", "junit", recording))
		if err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(request.junitFile, data, 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	_, _ = io.WriteString(out, "pytest ran\n")
	return r.exit
}

func TestPythonRedFirstCallRun_RunsTheChangedTestsInACheckoutOfTheBase(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// failed.xml fails test_breaks and passes test_holds.
	const holds = "def test_holds():\n    pass\n"
	const breaks = "def test_breaks():\n    assert False\n"
	addsBreaks := pythonCallFixture{testFile: "test_failing.py", baseTests: holds, headTests: holds + "\n\n" + breaks}
	changesHolds := pythonCallFixture{testFile: "test_failing.py", baseTests: holds + "\n\n" + breaks, headTests: "def test_holds():\n    assert True\n\n\n" + breaks}
	// passed.xml passes test_adds and test_joins, skips test_skipped and holds no test_other.
	const joins = "def test_joins():\n    pass\n"
	const adds = "def test_adds():\n    pass\n"
	addsAdds := pythonCallFixture{testFile: "test_passing.py", baseTests: joins, headTests: joins + "\n\n" + adds}
	addsNothing := pythonCallFixture{testFile: "test_passing.py", baseTests: joins, headTests: joins}
	addsAddsAndOther := pythonCallFixture{testFile: "test_passing.py", baseTests: joins, headTests: joins + "\n\n" + adds + "\n\ndef test_other():\n    pass\n"}
	addsSkipped := pythonCallFixture{testFile: "test_passing.py", baseTests: joins, headTests: joins + "\n\ndef test_skipped():\n    pass\n"}
	// collection-error.xml holds the collection error of test_broken.py.
	addsNeverCollected := pythonCallFixture{
		testFile: "test_broken.py", baseTests: "def test_kept():\n    pass\n", headTests: "def test_kept():\n    pass\n\n\ndef test_never_collected():\n    pass\n",
	}
	// class-parametrized.xml fails the case [3] of TestHalves.test_halves_evenly in test_halves.py.
	// It passes the method of that name in test_other_halves.py; both modules lie under the rootdir app.
	const halvesClass = "class TestHalves:\n    def test_kept(self):\n        pass\n"
	const parametrizedHalves = "\n    @pytest.mark.parametrize(\"value\", [2, 3])\n    def test_halves_evenly(self, value):\n        assert value % 2 == 0\n"
	addsParametrizedMethod := pythonCallFixture{testFile: "test_halves.py", baseTests: halvesClass, headTests: halvesClass + parametrizedHalves}
	addsOtherModulesMethod := pythonCallFixture{
		testFile: "test_other_halves.py", baseTests: halvesClass, headTests: halvesClass + "\n    def test_halves_evenly(self):\n        pass\n",
	}

	rows := []struct {
		name string
		// tiers are the key's tiers; nil takes tier0 alone.
		tiers   []int
		fixture pythonCallFixture
		// noJUnitTier sets the key's tiers to write no JUnit file.
		noJUnitTier bool
		// exportFails makes the export name a commit the repository lacks.
		exportFails bool
		// buildsVenv leaves the working tree without a virtual environment and gives the hub a build that makes one.
		buildsVenv bool
		// recordings is the recording each tier's run writes, by tier; a tier it lacks writes none.
		recordings map[int]string
		tierExit   int
		wantTests  []string
		// wantRuns are the tiers the call runs, in order; none means the call runs no tier.
		wantRuns     []int
		wantExit     int
		wantContains []string
	}{
		{
			name: "ATestThatFailsOnTheBaseExitsZeroNamingItByNodeID", fixture: addsBreaks, recordings: map[int]string{0: "failed.xml"}, tierExit: 1,
			wantTests: []string{"test_breaks"}, wantRuns: []int{0},
			wantExit: 0, wantContains: []string{`"ok":true`, `"red_tests":["app/tests/test_failing.py::test_breaks"]`},
		},
		{
			name: "AWorktreeWithNoVirtualEnvironmentBuildsOneThereAndLinksIt", fixture: addsBreaks, buildsVenv: true,
			recordings: map[int]string{0: "failed.xml"}, tierExit: 1,
			wantTests: []string{"test_breaks"}, wantRuns: []int{0},
			wantExit: 0, wantContains: []string{`"red_tests":["app/tests/test_failing.py::test_breaks"]`},
		},
		{
			name: "ATestThatPassesOnTheBaseExitsWithTheGreenCode", fixture: addsAdds, recordings: map[int]string{0: "passed.xml"},
			wantTests: []string{"test_adds"}, wantRuns: []int{0},
			wantExit: gateslot.RedFirstGreenExit, wantContains: []string{"does not show the bug", gateslot.NoBugFixedTitle},
		},
		{
			name: "ATestFileThatDoesNotImportOnTheBaseExitsZero", fixture: addsNeverCollected, recordings: map[int]string{0: "collection-error.xml"}, tierExit: 2,
			wantTests: []string{"test_never_collected"}, wantRuns: []int{0},
			wantExit: 0, wantContains: []string{`"red_tests":["app/tests/test_broken.py::test_never_collected"]`},
		},
		{
			name: "AFailureOfAnotherTestThanTheChangedOneJudgedNone", fixture: changesHolds, recordings: map[int]string{0: "failed.xml"}, tierExit: 1,
			wantTests: []string{"test_holds"}, wantRuns: []int{0},
			wantExit: 1, wantContains: []string{"judged none of"},
		},
		{
			name: "AFailedParametrizedCaseOfAClassMethodNamesTheMethodByNodeID", fixture: addsParametrizedMethod,
			recordings: map[int]string{0: "class-parametrized.xml"}, tierExit: 1,
			wantTests: []string{"TestHalves::test_halves_evenly"}, wantRuns: []int{0},
			wantExit: 0, wantContains: []string{`"red_tests":["app/tests/test_halves.py::TestHalves::test_halves_evenly"]`},
		},
		{
			name: "AFailureOfTheSameNamedTestInAnotherModuleJudgedNone", fixture: addsOtherModulesMethod,
			recordings: map[int]string{0: "class-parametrized.xml"}, tierExit: 1,
			wantTests: []string{"TestHalves::test_halves_evenly"}, wantRuns: []int{0},
			wantExit: 1, wantContains: []string{"judged none of"},
		},
		{
			name: "ARunWhoseFileHoldsNoTestCaseRanNone", fixture: addsAdds, recordings: map[int]string{0: "no-tests.xml"},
			wantTests: []string{"test_adds"}, wantRuns: []int{0},
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"the run of tier0 ran none of them", "a red-first gate passes this exit"},
		},
		{
			name: "ARunThatExitedWithAnErrorBeforeAnyTestRanNamesItsExit", fixture: addsAdds, recordings: map[int]string{0: "no-tests.xml"}, tierExit: 4,
			wantTests: []string{"test_adds"}, wantRuns: []int{0},
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"the run of tier0 exited 4 before any test ran"},
		},
		{
			name: "ARunThatWroteNoJUnitFileExitsOne", fixture: addsBreaks, tierExit: 1,
			wantTests: []string{"test_breaks"}, wantRuns: []int{0},
			wantExit: 1, wantContains: []string{"judged none of"},
		},
		{
			name: "AChangedTestThatNoTierRanCannotBeJudged", fixture: addsAddsAndOther, recordings: map[int]string{0: "passed.xml"},
			wantTests: []string{"test_adds", "test_other"}, wantRuns: []int{0},
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"no tier's run ran app/tests/test_passing.py::test_other"},
		},
		{
			name: "AChangedTestThatASkipEndedIsNoRunOfIt", fixture: addsSkipped, recordings: map[int]string{0: "passed.xml"},
			wantTests: []string{"test_skipped"}, wantRuns: []int{0},
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"no tier's run ran app/tests/test_passing.py::test_skipped"},
		},
		{
			name: "EachTierRunsOnceWithItsOwnJUnitFileAndOneRedTierDecides", tiers: []int{0, 1}, fixture: addsBreaks,
			recordings: map[int]string{0: "no-tests.xml", 1: "failed.xml"}, tierExit: 1,
			wantTests: []string{"test_breaks"}, wantRuns: []int{0, 1},
			wantExit: 0, wantContains: []string{`"red_tests":["app/tests/test_failing.py::test_breaks"]`},
		},
		{
			name: "ADiffThatChangesNoTestFunctionExitsWithTheNoTestCode", fixture: addsNothing,
			wantExit: gateslot.RedFirstNoTestExit, wantContains: []string{"adds or changes no test", gateslot.NoTestSeamTitle},
		},
		{
			name: "AKeyWithNoTierThatWritesAJUnitFileCannotBeJudged", fixture: addsAdds, noJUnitTier: true,
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"holds {targets} and sets results junit"},
		},
		{
			name: "AnExportOfTheBaseThatFailsExitsOneWithoutRunningATier", fixture: addsAdds, exportFails: true,
			wantExit: 1, wantContains: []string{"cannot check out the base"},
		},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tiers := tt.tiers
			if tiers == nil {
				tiers = []int{0}
			}
			results := resultsJUnit
			if tt.noJUnitTier {
				results = ""
			}
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			prime := h.PrimeWorktree()
			plankit.WriteTree(t, prime, tt.fixture.baseFiles())
			gitkit.Git(t, prime, "add", "app")
			gitkit.Git(t, prime, "commit", "-q", "-m", "seed the python fixture")
			base := gitkit.RevParse(t, prime, "HEAD")
			plankit.WriteTree(t, prime, tt.fixture.headFiles(!tt.buildsVenv))
			cfg := pythonCallConfig(tiers, results)
			if tt.buildsVenv {
				cfg.Build = gateslot.BuildStep{Command: "mkdir -p app/.venv && printf 'home = /usr/bin\\n' > app/.venv/pyvenv.cfg", Dir: ".", TimeoutMin: 1}
			}

			fabric := hubforge.OpenFabric(t, h)
			exportRev := base
			if tt.exportFails {
				exportRev = strings.Repeat("ab", 20)
			}
			runs := &pythonTierRuns{t: t, fixture: tt.fixture, recordings: tt.recordings, exit: tt.tierExit, wantTests: tt.wantTests}
			call := checkoutRedFirstCall{
				request: redFirstRequest{gate: "rf", run: testRequest{timeoutUnit: time.Minute}}, cfg: cfg,
				tiers: tiers, root: prime, location: h.Location, base: base, changed: tt.fixture.changed(),
				baseTree:   commitTree{fabric: fabric, rev: base},
				exportBase: func(dest string) error { return fabric.ExportCodeTreeAt(exportRev, dest) },
				runTiers:   runs.run,
			}
			var out bytes.Buffer
			code := call.runPython(context.Background(), &out)
			if code != tt.wantExit {
				t.Errorf("run() = exit %d, output %q; want exit %d", code, out.String(), tt.wantExit)
			}
			if diff := cmp.Diff(tt.wantRuns, runs.tiers); diff != "" {
				t.Errorf("run() tier runs mismatch (-want +got):\n%s", diff)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(out.String(), want) {
					t.Errorf("run() output = %q; want it to contain %q", out.String(), want)
				}
			}
			if _, err := os.Stat(filepath.Join(prime, "app", ".venv", "pyvenv.cfg")); err != nil {
				t.Errorf("the worktree's virtual environment after the call: %v; want it kept", err)
			}
		})
	}
}
