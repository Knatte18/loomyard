// redfirsttypescript_integration_test.go tests the TypeScript path of `lym gate red-first` over a real export of the base.
// One test's tier runs are fakes that write the recordings under testdata/junit, and another runs the real vitest.
// A build step is a real shell command.
// Both are Tier 1 tests: they build a hub and spawn git and a shell.

package gatecli

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/fslink"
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

// typescriptTierRuns stands in for the tier runs of a typescript call.
// Every run fails the test unless its request and its checkout are the ones the test expects.
type typescriptTierRuns struct {
	t       *testing.T
	fixture typescriptCallFixture
	// recording is the file under testdata/junit every run writes unchanged; empty writes none.
	recording string
	// changeRecording takes the place of recording in the checkout that holds every change, where the run exits changeExit.
	changeRecording string
	changeExit      int
	// exit is the exit code of every run on the base.
	exit int
	// failsWithTheChange ends a run in the checkout that holds every change as one on the base ends.
	failsWithTheChange bool
	// wantTargets are the targets every run takes.
	wantTargets []string
	// tiers are the tiers run on the base so far, in order, and changeTiers those run with every change.
	tiers, changeTiers []int
	// packagesUnder is the directory that holds the installed packages; empty for the worktree root.
	packagesUnder string
	// workspace says that the worktree holds the packages of an npm workspace, as linkTypescriptWorkspace makes them.
	workspace bool
}

// typescriptNestedPackage is the worktree-relative file of a package installed below a workspace member no tier runs in.
const typescriptNestedPackage = "packages/app/node_modules/ms/index.js"

// linkTypescriptWorkspace gives the worktree root the links npm makes to the workspace member web and to its program.
// It also installs a package below the member packages/app.
func linkTypescriptWorkspace(t *testing.T, root string) {
	t.Helper()
	plankit.WriteTree(t, root, map[string]string{typescriptNestedPackage: "nested ms\n"})
	if err := fslink.CreateDirLink(filepath.Join(root, "node_modules", "@hunt", "web"), filepath.Join(root, "web")); err != nil {
		t.Fatal(err)
	}
	if err := fslink.CreateFileLink(filepath.Join(root, "node_modules", ".bin", "halve"), filepath.Join(root, "web", "src", "halve.ts")); err != nil {
		t.Fatal(err)
	}
}

// run records the tier the request asks for and returns the run's exit code.
// It writes the recording to the request's JUnit file when there is one, and a line to out.
func (r *typescriptTierRuns) run(_ context.Context, out io.Writer, request testRequest) int {
	r.t.Helper()
	checkout := request.checkoutRoot
	if len(request.tiers) != 1 || !request.noCarry {
		r.t.Errorf("tier run request = tiers %v, noCarry %v; want one tier and no carry", request.tiers, request.noCarry)
		return 1
	}
	wantFiles := r.fixture.checkoutFiles()
	module, err := os.ReadFile(filepath.Join(checkout, "web", "src", "halve.ts"))
	if err != nil {
		r.t.Error(err)
	}
	withTheChange := string(module) == "head halve\n"
	if withTheChange {
		wantFiles["web/src/halve.ts"] = "head halve\n"
		r.changeTiers = append(r.changeTiers, request.tiers[0])
	} else {
		r.tiers = append(r.tiers, request.tiers[0])
	}
	if r.workspace {
		wantFiles["node_modules/@hunt/web/src/halve.ts"] = wantFiles["web/src/halve.ts"]
		wantFiles["node_modules/.bin/halve"] = wantFiles["web/src/halve.ts"]
		wantFiles[typescriptNestedPackage] = "nested ms\n"
	}
	passes := withTheChange && !r.failsWithTheChange
	if !slices.Equal(request.targets, r.wantTargets) {
		r.t.Errorf("tier run targets = %v; want %v", request.targets, r.wantTargets)
	}
	if inside, err := filepath.Rel(checkout, request.junitFile); err == nil && !strings.HasPrefix(inside, "..") {
		r.t.Errorf("tier run JUnit file %s lies inside the checkout %s; want it outside", request.junitFile, checkout)
	}
	for rel, want := range wantFiles {
		if rel == typescriptInstallMarker {
			rel = path.Join(r.packagesUnder, rel)
		}
		if got, err := os.ReadFile(filepath.Join(checkout, filepath.FromSlash(rel))); err != nil || string(got) != want {
			r.t.Errorf("checkout %s = %q, %v; want %q", rel, got, err, want)
		}
	}
	recording := r.recording
	if passes {
		recording = r.changeRecording
	}
	if recording != "" {
		data, err := os.ReadFile(filepath.Join("testdata", "junit", recording))
		if err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(request.junitFile, data, 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	_, _ = io.WriteString(out, "vitest ran\n")
	if passes {
		return r.changeExit
	}
	return r.exit
}

//lym:watch internal/gatecli/redfirst*.go internal/testreach/*.go internal/typescriptimpact/*.go internal/langtable/*
//lym:watch internal/gatecli/junit*.go internal/gatecli/counter*.go internal/gatecli/nocode.go internal/gatecli/rig_test.go
//lym:watch internal/gatecli/testdata/vitestsuite/package.json
//lym:watch internal/importimpact/*.go internal/impactset/testsupport.go
func TestGateRedFirst_VitestKeepsANewHelperThatServesTestsAlone(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const install = "npm install --offline --no-audit --no-fund"
	for _, tool := range []string{"node", "npm", "npx"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
	}
	manifest, err := os.ReadFile(filepath.Join(vitestSuiteDir, "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	probe := t.TempDir()
	plankit.WriteTree(t, probe, map[string]string{"package.json": string(manifest)})
	if output, err := runInDir(t, probe, "sh", "-c", install); err != nil {
		// A skip is read by its last printed line, so npm's output goes before the reason.
		t.Log(output)
		t.Skip("vitest is not in npm's local cache")
	}
	const gateYAML = "slots: 1\n" +
		"languages:\n  typescript:\n    build: {command: \"" + install + "\", timeout_min: 5}\n" +
		"tiers:\n  tier0:\n    command: \"npx --no-install vitest run {targets} {args}\"\n    all_targets: src\n" +
		"    counter: vitest\n    results: junit\n    timeout_min: 5\n" +
		"gates:\n  rf: {tiers: [0], scope: diff}\n"

	const (
		calc    = "export const add = (a: number, b: number) => a + b;\n"
		helper  = "export const one = () => 1;\n"
		imports = "import { expect, test } from \"vitest\";\nimport { add } from \"./calc\";\n"
		addsOne = "import { one } from \"./test-utils\";\n\ntest(\"adds one\", () => expect(add(one(), 1)).toBe(2));\n"
		// The diff changes the table of runSteps alone, so steps.test.ts changes through its helper.
		steps     = "export const runSteps = () => [1].every((value) => value > 0);\n"
		testSteps = "import { expect, test } from \"vitest\";\nimport { runSteps } from \"../tests/steps\";\n\ntest(\"steps\", () => expect(runSteps()).toBe(true));\n"
	)
	config := "export default { test: { include: [\"src/**/*.test.ts\"] } };\n"
	code, out := redFirstOverBase(t, gateYAML,
		map[string]string{
			"package.json": string(manifest), "vitest.config.js": config,
			"src/calc.ts": calc, "src/test-utils.ts": helper, "src/calc.test.ts": imports + addsOne,
			"tests/steps.ts": steps, "src/steps.test.ts": testSteps,
		},
		map[string]string{
			"tests/steps.ts":    strings.Replace(steps, "[1]", "[1, 2]", 1),
			"src/calc.ts":       calc + "export const subtract = (a: number, b: number) => a - b;\n",
			"src/test-utils.ts": helper + "export const two = () => 2;\n",
			"src/calc.test.ts": imports + strings.Replace(addsOne, "{ one }", "{ one, two }", 1) +
				"test(\"adds two\", () => expect(add(two(), 2)).toBe(4));\n",
		})

	if code != gateslot.RedFirstGreenExit {
		t.Errorf("red-first = exit %d, output %q; want exit %d", code, out, gateslot.RedFirstGreenExit)
	}
	if want := "discovered 3 passed 3"; !strings.Contains(out, want) {
		t.Errorf("red-first printed %q; want the tier run to report %q", out, want)
	}
}

func TestTypeScriptRedFirstCallRun_RunsTheChangedTestFilesInACheckoutOfTheBase(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// Each recording's classnames and suite names are paths from vitest's root, which the tier's dir web is.
	failing := typescriptCallFixture{testFile: "failing.test.ts"}
	broken := typescriptCallFixture{testFile: "broken.test.ts"}
	passing := typescriptCallFixture{testFile: "passing.test.ts"}
	unhandled := typescriptCallFixture{testFile: "unhandled.test.ts"}
	besideSkipped := typescriptCallFixture{testFile: "passing.test.ts", skippedFile: "skipped.test.ts"}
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
		// ownBuild is the command of the tier's own build; empty leaves it the hub's.
		ownBuild string
		// packagesUnder is the one directory that holds installed packages; empty leaves that to uninstalled.
		// The key then holds a second tier, in the dir api, whose own build is secondBuild, empty for none.
		packagesUnder string
		secondBuild   string
		// workspace adds the packages of an npm workspace to the worktree.
		workspace bool
		// recording is the file every tier run writes; empty writes none.
		recording string
		// changeRecording is the file every tier run with every change writes.
		changeRecording string
		tierExit        int
		// changeExit is the exit code of every run with every change.
		changeExit int
		// failsWithTheChange makes the runs in the checkout that holds every change fail as those on the base.
		failsWithTheChange bool
		// wantTargets are the targets the tier run takes; nil takes the test file relative to web.
		wantTargets []string
		// wantRuns are the tiers the call runs on the base, in order; none means the call runs no tier.
		// The same tiers run again with every change when the test file is red on the base.
		wantRuns     []int
		wantExit     int
		wantContains []string
	}{
		{
			name: "ATestFileThatFailsOnTheBaseExitsZeroNamingIt", fixture: failing, recording: "vitest-failed.xml", tierExit: 1,
			changeRecording: "vitest-failed-fixed.xml",
			wantRuns:        []int{0}, wantExit: 0, wantContains: []string{`"ok":true`, `"red_tests":["web/src/failing.test.ts"]`},
		},
		{
			name: "ATestFileThatFailsWithTheChangeTooCannotBeJudged", fixture: failing, recording: "vitest-failed.xml", tierExit: 1, failsWithTheChange: true,
			wantRuns: []int{0}, wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"web/src/failing.test.ts failed on the base"},
		},
		{
			name: "ATestFileThatFailsToLoadOnTheBaseExitsZero", fixture: broken, recording: "vitest-load-error.xml", tierExit: 1,
			changeRecording: "vitest-load-error-fixed.xml",
			wantRuns:        []int{0}, wantExit: 0, wantContains: []string{`"red_tests":["web/src/broken.test.ts"]`},
		},
		{
			name: "ATestFileWhoseRunFailsOnTheBaseForAnUnhandledRejectionExitsZero", fixture: unhandled, recording: "vitest-unhandled.xml", tierExit: 1,
			changeRecording: "vitest-unhandled-fixed.xml",
			wantRuns:        []int{0}, wantExit: 0, wantContains: []string{`"red_tests":["web/src/unhandled.test.ts"]`},
		},
		{
			name: "AConfirmingRunThatExitsOneStillProvesAFileRedByItsOwnCase", fixture: failing, recording: "vitest-failed.xml", tierExit: 1,
			changeRecording: "vitest-failed-fixed.xml", changeExit: 1,
			wantRuns: []int{0}, wantExit: 0, wantContains: []string{`"red_tests":["web/src/failing.test.ts"]`},
		},
		{
			name: "AConfirmingRunThatExitsOneProvesNoFileRedByTheExitCode", fixture: unhandled, recording: "vitest-unhandled.xml", tierExit: 1,
			changeRecording: "vitest-unhandled-fixed.xml", changeExit: 1,
			wantRuns: []int{0}, wantExit: gateslot.RedFirstUnjudgedExit,
			wantContains: []string{"web/src/unhandled.test.ts failed on the base"},
		},
		{
			name: "ARejectionASkippedFileLeavesWithTheChangeTooProvesNothing", fixture: besideSkipped, recording: "vitest-unhandled-skipped.xml",
			tierExit: 1, failsWithTheChange: true, wantTargets: []string{"src/passing.test.ts", "src/skipped.test.ts"},
			wantRuns: []int{0}, wantExit: gateslot.RedFirstUnjudgedExit,
			wantContains: []string{"web/src/passing.test.ts failed on the base"},
		},
		{
			name: "AWorkspacesPackagesLeadToTheCheckoutsOwnCode", fixture: failing, workspace: true, recording: "vitest-failed.xml", tierExit: 1,
			changeRecording: "vitest-failed-fixed.xml",
			wantRuns:        []int{0}, wantExit: 0, wantContains: []string{`"red_tests":["web/src/failing.test.ts"]`},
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
			recording: "vitest-failed.xml", changeRecording: "vitest-failed-fixed.xml", tierExit: 1,
			wantRuns: []int{0}, wantExit: 0, wantContains: []string{`"red_tests":["web/src/failing.test.ts"]`},
		},
		{
			name: "ABuildThatFailsInTheWorktreeExitsOneNamingItsExit", fixture: failing, uninstalled: true, build: "exit 3",
			wantExit: 1, wantContains: []string{"gate.languages.typescript.build exited 3 in the worktree"},
		},
		{
			name: "ATiersOwnBuildRunsInPlaceOfTheHubs", fixture: failing, uninstalled: true, build: makesPackages, ownBuild: "exit 4",
			wantExit: 1, wantContains: []string{"gate.tiers.tier0.build exited 4 in the worktree"},
		},
		{
			name: "ATiersOwnBuildRunsWhenOnlyAnotherTiersDirHoldsPackages", fixture: failing, uninstalled: true, ownBuild: "exit 4", packagesUnder: "api",
			wantExit: 1, wantContains: []string{"gate.tiers.tier0.build exited 4 in the worktree"},
		},
		{
			name: "ATierWithNoChangedTestFileRunsNoBuildOfItsOwn", fixture: failing, uninstalled: true, packagesUnder: "web", secondBuild: "exit 5",
			recording: "vitest-failed.xml", changeRecording: "vitest-failed-fixed.xml", tierExit: 1,
			wantRuns: []int{0}, wantExit: 0, wantContains: []string{`"red_tests":["web/src/failing.test.ts"]`},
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
			name: "AHelperOfATreeWithUnreadAliasesTakesTheBasesText", fixture: typescriptCallFixture{testFile: "passing.test.ts", unreadAliases: true},
			recording: "vitest-passed.xml", wantRuns: []int{0}, wantExit: gateslot.RedFirstGreenExit, wantContains: []string{"does not show the bug"},
		},
		{
			name: "AKeyWithNoVitestTierCannotBeJudged", fixture: failing, counter: "pytest",
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"holds {targets} and has counter vitest"},
		},
	}
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.PrimeWorktree()
	fabric := hubforge.OpenFabric(t, h)
	for _, fixture := range []typescriptCallFixture{failing, broken, passing, unhandled, besideSkipped} {
		plankit.WriteTree(t, prime, fixture.baseFiles())
	}
	plankit.WriteTree(t, prime, map[string]string{"packages/app/package.json": "{}\n"})
	gitkit.Git(t, prime, "add", "web", "packages")
	gitkit.Git(t, prime, "commit", "-q", "-m", "seed the typescript fixtures")
	base := gitkit.RevParse(t, prime, "HEAD")

	// The rows are not parallel: each writes its working tree into the one prime.
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			tier := gateslot.Tier{Command: "npx vitest run {targets} {args}", Dir: "web", Counter: langtable.CounterVitest.String(), Results: resultsJUnit}
			if tt.tierDir != "" {
				tier.Dir = tt.tierDir
			}
			if tt.counter != "" {
				tier.Counter = tt.counter
			}
			if tt.ownBuild != "" {
				tier.Build = gateslot.BuildStep{Command: tt.ownBuild, Dir: ".", TimeoutMin: 1, Tier: tierName(0)}
			}
			cfg := gateslot.Config{Scoper: "typescript", Languages: langtable.Shipped(), Tiers: map[string]gateslot.Tier{tierName(0): tier}}
			if tt.build != "" {
				cfg.Build = gateslot.BuildStep{Command: tt.build, Dir: ".", TimeoutMin: 1, Language: "typescript"}
			}
			wantTargets := tt.wantTargets
			if wantTargets == nil {
				wantTargets = []string{"src/" + tt.fixture.testFile}
			}
			for _, leftover := range []string{"node_modules", "web/node_modules", "api/node_modules", "packages/app/node_modules", "package.json"} {
				if err := os.RemoveAll(filepath.Join(prime, filepath.FromSlash(leftover))); err != nil {
					t.Fatal(err)
				}
			}
			plankit.WriteTree(t, prime, tt.fixture.headFiles(!tt.uninstalled))
			if tt.workspace {
				linkTypescriptWorkspace(t, prime)
			}
			tiers := []int{0}
			if tt.packagesUnder != "" {
				second := tier
				second.Dir = "api"
				second.Build = gateslot.BuildStep{}
				if tt.secondBuild != "" {
					second.Build = gateslot.BuildStep{Command: tt.secondBuild, Dir: ".", TimeoutMin: 1, Tier: tierName(1)}
				}
				cfg.Tiers[tierName(1)] = second
				tiers = append(tiers, 1)
				plankit.WriteTree(t, prime, map[string]string{path.Join(tt.packagesUnder, typescriptInstallMarker): typescriptInstalled})
			}

			runs := &typescriptTierRuns{
				t: t, fixture: tt.fixture, recording: tt.recording, changeRecording: tt.changeRecording, exit: tt.tierExit, changeExit: tt.changeExit,
				failsWithTheChange: tt.failsWithTheChange, wantTargets: wantTargets, packagesUnder: tt.packagesUnder, workspace: tt.workspace,
			}
			call := checkoutRedFirstCall{
				redFirstDiff: redFirstDiff{
					request: redFirstRequest{gate: "rf", run: testRequest{timeoutUnit: time.Minute}}, cfg: cfg,
					tiers: tiers, root: prime, location: h.Location, base: base, changed: tt.fixture.changed(),
					baseTree: commitTree{fabric: fabric, rev: base},
				},
				exportBase: func(dest string) error { return fabric.ExportCodeTreeAt(base, dest) },
				runTiers:   runs.run,
			}
			var out bytes.Buffer
			code := call.runTypeScript(context.Background()).print(&out)
			if code != tt.wantExit {
				t.Errorf("runTypeScript() = exit %d, output %q; want exit %d", code, out.String(), tt.wantExit)
			}
			if diff := cmp.Diff(tt.wantRuns, runs.tiers); diff != "" {
				t.Errorf("runTypeScript() tier runs mismatch (-want +got):\n%s", diff)
			}
			var wantChangeRuns []int
			if tt.wantExit == 0 || tt.failsWithTheChange || tt.changeExit != 0 {
				wantChangeRuns = tt.wantRuns
			}
			if diff := cmp.Diff(wantChangeRuns, runs.changeTiers); diff != "" {
				t.Errorf("runTypeScript() tier runs with every change mismatch (-want +got):\n%s", diff)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(out.String(), want) {
					t.Errorf("runTypeScript() output = %q; want it to contain %q", out.String(), want)
				}
			}
			if tt.wantExit == 0 {
				if got, err := os.ReadFile(filepath.Join(prime, filepath.FromSlash(path.Join(tt.packagesUnder, typescriptInstallMarker)))); err != nil || string(got) != typescriptInstalled {
					t.Errorf("the worktree's installed packages after the call = %q, %v; want %q kept", got, err, typescriptInstalled)
				}
			}
		})
	}
}
