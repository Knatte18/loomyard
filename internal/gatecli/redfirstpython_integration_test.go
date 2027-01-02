// redfirstpython_integration_test.go tests the python path of `lym gate red-first` against a real export of the base.
// One test's tier runs are stand-ins that write recorded JUnit files, and another runs the real pytest.
// Both are Tier 1.

package gatecli

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// pythonVenvConfig is the text of the fixture's virtual environment marker file.
const pythonVenvConfig = "home = /usr/bin\n"

// pythonTierRuns stands in for the tier runs of a python call.
type pythonTierRuns struct {
	t       *testing.T
	fixture pythonCallFixture
	// recordings maps a tier to the file under testdata/junit its run writes unchanged;
	// a tier it lacks writes none.
	recordings map[int]string
	// changeRecordings takes the place of recordings in the checkout that holds every change.
	// A run there that writes a file exits 0, and one that writes none exits with exit.
	changeRecordings map[int]string
	// exit is the exit code of every run on the base.
	exit int
	// failsWithTheChange ends a run in the checkout that holds every change as one on the base ends.
	failsWithTheChange bool
	// wantTests are the names of the test functions of the fixture's test file the runs take as targets, in order.
	wantTests []string
	// tiers are the tiers run on the base so far, in order, and changeTiers those run with every change.
	tiers, changeTiers []int
	files              []string
}

// run returns the exit code of the run, for a request that names one tier and no carry.
// It records the tier and the JUnit file, and writes a fixed line to out.
// When the tier has a recording, it writes that recording to the request's JUnit file.
func (r *pythonTierRuns) run(_ context.Context, out io.Writer, request testRequest) int {
	r.t.Helper()
	checkout := request.checkoutRoot
	if len(request.tiers) != 1 || !request.noCarry {
		r.t.Errorf("tier run request = tiers %v, noCarry %v; want one tier and no carry", request.tiers, request.noCarry)
		return 1
	}
	tier := request.tiers[0]
	wantFiles := r.fixture.checkoutFiles()
	module, err := os.ReadFile(filepath.Join(checkout, "app", "calc.py"))
	if err != nil {
		r.t.Error(err)
	}
	withTheChange := string(module) == "head calc\n"
	if withTheChange {
		wantFiles["app/calc.py"] = "head calc\n"
		r.changeTiers = append(r.changeTiers, tier)
	} else {
		r.tiers = append(r.tiers, tier)
	}
	passes := withTheChange && !r.failsWithTheChange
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
	for rel, want := range wantFiles {
		if got, err := os.ReadFile(filepath.Join(checkout, filepath.FromSlash(rel))); err != nil || string(got) != want {
			r.t.Errorf("checkout %s = %q, %v; want %q", rel, got, err, want)
		}
	}
	recordings := r.recordings
	if passes {
		recordings = r.changeRecordings
	}
	recording, writes := recordings[tier]
	if writes {
		data, err := os.ReadFile(filepath.Join("testdata", "junit", recording))
		if err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(request.junitFile, data, 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	_, _ = io.WriteString(out, "pytest ran\n")
	if passes && writes {
		return 0
	}
	return r.exit
}

//lym:watch internal/gatecli/redfirst*.go internal/testreach/*.go internal/pythonimpact/*.go internal/langtable/*
//lym:watch internal/gatecli/junit*.go internal/gatecli/counter*.go internal/gatecli/nocode.go internal/gatecli/rig_test.go
//lym:watch internal/importimpact/*.go internal/impactset/testsupport.go
func TestGateRedFirst_PytestKeepsANewHelperThatServesTestsAlone(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const venv = "uv venv --relocatable --allow-existing .venv && uv pip install --offline --python .venv/bin/python pytest"
	if _, err := exec.LookPath("uv"); err != nil {
		t.Skip("uv is not on PATH")
	}
	if output, err := runInDir(t, t.TempDir(), "sh", "-c", venv); err != nil {
		// A skip is read by its last printed line, so uv's output goes before the reason.
		t.Log(output)
		t.Skip("pytest is not in uv's local cache")
	}
	const gateYAML = "slots: 1\n" +
		"languages:\n  python:\n    build: {command: \"" + venv + "\", timeout_min: 5}\n" +
		"tiers:\n  tier0:\n    command: \".venv/bin/python -m pytest {targets} {args}\"\n    all_targets: tests\n" +
		"    counter: pytest\n    results: junit\n    timeout_min: 5\n" +
		"gates:\n  rf: {tiers: [0], scope: diff}\n"

	const (
		calc    = "def add(a, b):\n    return a + b\n"
		helper  = "def one():\n    return 1\n"
		addsOne = "from calc import add\nfrom testing import one\n\n\ndef test_adds_one():\n    assert add(one(), 1) == 2\n"
		// The diff changes the table of run_steps and the rows of the fixture sizes.
		// So test_steps changes through its helper, test_sizes through the conftest.py above it, and test_kept does not.
		steps     = "def run_steps():\n    for value in [1]:\n        assert value\n"
		conftest  = "import pytest\n\n\n@pytest.fixture\ndef sizes():\n    return [1]\n"
		testSteps = "from steps import run_steps\n\n\ndef test_steps():\n    run_steps()\n\n\ndef test_sizes(sizes):\n    assert sizes\n\n\ndef test_kept():\n    pass\n"
	)
	code, out := redFirstOverBase(t, gateYAML,
		map[string]string{
			"calc.py": calc, "testing.py": helper, "tests/test_calc.py": addsOne,
			"tests/conftest.py": conftest, "tests/steps.py": steps, "tests/test_steps.py": testSteps,
		},
		map[string]string{
			"tests/conftest.py": strings.Replace(conftest, "[1]", "[1, 2]", 1),
			"tests/steps.py":    strings.Replace(steps, "[1]", "[1, 2]", 1),
			"calc.py":           calc + "\n\ndef subtract(a, b):\n    return a - b\n",
			"testing.py":        helper + "\n\ndef two():\n    return 2\n",
			"tests/test_calc.py": strings.Replace(addsOne, "import one", "import one, two", 1) +
				"\n\ndef test_adds_two():\n    assert add(two(), 2) == 4\n",
		})

	if code != gateslot.RedFirstGreenExit {
		t.Errorf("red-first = exit %d, output %q; want exit %d", code, out, gateslot.RedFirstGreenExit)
	}
	if want := "discovered 3 passed 3"; !strings.Contains(out, want) {
		t.Errorf("red-first printed %q; want the tier run to report %q", out, want)
	}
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
	// It passes the method of that name in test_other_halves.py;
	// both modules lie under the rootdir app.
	const halvesClass = "class TestHalves:\n    def test_kept(self):\n        pass\n"
	const parametrizedHalves = "\n    @pytest.mark.parametrize(\"value\", [2, 3])\n    def test_halves_evenly(self, value):\n        assert value % 2 == 0\n"
	addsParametrizedMethod := pythonCallFixture{testFile: "test_halves.py", baseTests: halvesClass, headTests: halvesClass + parametrizedHalves}
	addsOtherModulesMethod := pythonCallFixture{
		testFile: "test_other_halves.py", baseTests: halvesClass, headTests: halvesClass + "\n    def test_halves_evenly(self):\n        pass\n",
	}

	rows := []struct {
		name string
		// tiers are the key's tiers.
		// nil takes tier0 alone.
		tiers []int
		// secondDir is the dir of tier1; empty takes the dir of the others.
		secondDir string
		fixture   pythonCallFixture
		// noJUnitTier sets the key's tiers to write no JUnit file.
		noJUnitTier bool
		// exportFails makes the export name a commit the repository lacks.
		exportFails bool
		// buildsVenv leaves the working tree without a virtual environment and gives the hub a build that makes one.
		buildsVenv bool
		// recordings is the recording each tier's run writes, by tier;
		// a tier it lacks writes none.
		recordings map[int]string
		// changeRecordings is the recording each tier's run with every change writes, by tier.
		changeRecordings map[int]string
		tierExit         int
		// failsWithTheChange makes the runs in the checkout that holds every change fail as those on the base.
		failsWithTheChange bool
		wantTests          []string
		// wantRuns are the tiers the call runs on the base, in order;
		// none means the call runs no tier.
		// The same tiers run again with every change when the tests are red on the base.
		wantRuns     []int
		wantExit     int
		wantContains []string
	}{
		{
			name: "ATestThatFailsOnTheBaseExitsZeroNamingItByNodeID", fixture: addsBreaks, recordings: map[int]string{0: "failed.xml"}, tierExit: 1,
			changeRecordings: map[int]string{0: "failed-fixed.xml"},
			wantTests:        []string{"test_breaks"}, wantRuns: []int{0},
			wantExit: 0, wantContains: []string{`"ok":true`, `"red_tests":["app/tests/test_failing.py::test_breaks"]`},
		},
		{
			name: "ATestThatFailsWithTheChangeTooCannotBeJudgedAndNamesTheIgnoredFiles", fixture: addsBreaks,
			recordings: map[int]string{0: "failed.xml"}, tierExit: 1, failsWithTheChange: true,
			wantTests: []string{"test_breaks"}, wantRuns: []int{0},
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"app/tests/test_failing.py::test_breaks failed on the base", "app/settings.local"},
		},
		{
			name: "AWorktreeWithNoVirtualEnvironmentBuildsOneThereAndLinksIt", fixture: addsBreaks, buildsVenv: true,
			recordings: map[int]string{0: "failed.xml"}, changeRecordings: map[int]string{0: "failed-fixed.xml"}, tierExit: 1,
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
			changeRecordings: map[int]string{0: "collection-error-fixed.xml"},
			wantTests:        []string{"test_never_collected"}, wantRuns: []int{0},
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
			changeRecordings: map[int]string{0: "class-parametrized-fixed.xml"},
			wantTests:        []string{"TestHalves::test_halves_evenly"}, wantRuns: []int{0},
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
			changeRecordings: map[int]string{0: "no-tests.xml", 1: "failed-fixed.xml"},
			wantTests:        []string{"test_breaks"}, wantRuns: []int{0, 1},
			wantExit: 0, wantContains: []string{`"red_tests":["app/tests/test_failing.py::test_breaks"]`},
		},
		{
			name: "ATierRunsNoTestOfAnotherTiersFolder", tiers: []int{0, 1}, secondDir: "lib", fixture: addsAdds,
			recordings: map[int]string{0: "passed.xml", 1: "failed.xml"},
			wantTests:  []string{"test_adds"}, wantRuns: []int{0},
			wantExit: gateslot.RedFirstGreenExit, wantContains: []string{"does not show the bug"},
		},
		{
			name: "ATierThatWritesNoJUnitFileInEitherRunKeepsWhatTheOtherProved", tiers: []int{0, 1}, fixture: addsBreaks,
			recordings: map[int]string{0: "failed.xml"}, changeRecordings: map[int]string{0: "failed-fixed.xml"}, tierExit: 1,
			wantTests: []string{"test_breaks"}, wantRuns: []int{0, 1},
			wantExit: 0, wantContains: []string{`"red_tests":["app/tests/test_failing.py::test_breaks"]`},
		},
		{
			name: "ATierThatFoundTheTestFailingAndCannotRunItWithTheChangeProvesNothing", tiers: []int{0, 1}, fixture: addsBreaks,
			recordings: map[int]string{0: "failed-fixed.xml", 1: "failed.xml"}, changeRecordings: map[int]string{0: "failed-fixed.xml"}, tierExit: 1,
			wantTests: []string{"test_breaks"}, wantRuns: []int{0, 1},
			wantExit: 1, wantContains: []string{"judged none of"},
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
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.PrimeWorktree()
	fabric := hubforge.OpenFabric(t, h)
	// commitBase commits the base files of fixtures, each with a test file of its own, and returns the commit.
	commitBase := func(fixtures ...pythonCallFixture) string {
		t.Helper()
		for _, fixture := range fixtures {
			plankit.WriteTree(t, prime, fixture.baseFiles())
		}
		gitkit.Git(t, prime, "add", "app")
		gitkit.Git(t, prime, "commit", "-q", "-m", "seed the python fixtures")
		return gitkit.RevParse(t, prime, "HEAD")
	}
	plankit.WriteTree(t, prime, map[string]string{"app/.gitignore": "*.local\n", "app/settings.local": "local\n", "lib/libmod.py": "one = 1\n"})
	shared := []pythonCallFixture{addsBreaks, addsAdds, addsNeverCollected, addsParametrizedMethod, addsOtherModulesMethod}
	sharedBase := commitBase(shared...)
	// changesHolds has another base text of test_failing.py than addsBreaks, so it has a commit of its own.
	changesHoldsBase := commitBase(changesHolds)

	// The rows are not parallel: each writes its working tree into the one prime.
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			tiers := tt.tiers
			if tiers == nil {
				tiers = []int{0}
			}
			results := resultsJUnit
			if tt.noJUnitTier {
				results = ""
			}
			base := sharedBase
			if tt.fixture == changesHolds {
				base = changesHoldsBase
			}
			if err := os.RemoveAll(filepath.Join(prime, "app", ".venv")); err != nil {
				t.Fatal(err)
			}
			// An earlier row's test file differs from the base, which the row's changed paths would not name.
			for _, fixture := range shared {
				plankit.WriteTree(t, prime, fixture.baseFiles())
			}
			plankit.WriteTree(t, prime, tt.fixture.headFiles(!tt.buildsVenv))
			cfg := pythonCallConfig(tiers, results)
			if tt.secondDir != "" {
				second := cfg.Tiers[tierName(1)]
				second.Dir = tt.secondDir
				cfg.Tiers[tierName(1)] = second
			}
			if tt.buildsVenv {
				cfg.Build = gateslot.BuildStep{Command: "mkdir -p app/.venv && printf 'home = /usr/bin\\n' > app/.venv/pyvenv.cfg", Dir: ".", TimeoutMin: 1}
			}

			exportRev := base
			if tt.exportFails {
				exportRev = strings.Repeat("ab", 20)
			}
			runs := &pythonTierRuns{
				t: t, fixture: tt.fixture, recordings: tt.recordings, changeRecordings: tt.changeRecordings, exit: tt.tierExit,
				failsWithTheChange: tt.failsWithTheChange, wantTests: tt.wantTests,
			}
			call := checkoutRedFirstCall{
				redFirstDiff: redFirstDiff{
					request: redFirstRequest{gate: "rf", run: testRequest{timeoutUnit: time.Minute}}, cfg: cfg,
					tiers: tiers, root: prime, location: h.Location, base: base, changed: tt.fixture.changed(),
					baseTree: commitTree{fabric: fabric, rev: base},
				},
				exportBase: func(dest string) error { return fabric.ExportCodeTreeAt(exportRev, dest) },
				runTiers:   runs.run,
			}
			var out bytes.Buffer
			code := call.runPython(context.Background()).print(&out)
			if code != tt.wantExit {
				t.Errorf("run() = exit %d, output %q; want exit %d", code, out.String(), tt.wantExit)
			}
			if diff := cmp.Diff(tt.wantRuns, runs.tiers); diff != "" {
				t.Errorf("run() tier runs mismatch (-want +got):\n%s", diff)
			}
			var wantChangeRuns []int
			if tt.wantExit == 0 || tt.failsWithTheChange || tt.changeRecordings != nil {
				wantChangeRuns = tt.wantRuns
			}
			if diff := cmp.Diff(wantChangeRuns, runs.changeTiers); diff != "" {
				t.Errorf("run() tier runs with every change mismatch (-want +got):\n%s", diff)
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
