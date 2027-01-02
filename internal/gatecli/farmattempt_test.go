// farmattempt_test.go covers the request a farm attempt renders for the farm.
// It also covers what the caller makes of an attempt, with no farm to run it.
// Nothing is spawned.

package gatecli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmwire"
)

// sourcedTree is a farm tree whose dependency streams come from a source per language, and whose worktree is one word.
type sourcedTree struct {
	// sources holds the source of each language, the run's own under the empty language.
	sources map[farmwire.Language]farmcaller.DependencySource
	// keptHome are the files the tree says never travel.
	keptHome []string
	// data is what the tree sends of data directories, unless dataErr says why it cannot.
	data    farmcaller.DataDirs
	dataErr error
}

func (s sourcedTree) Data() (farmcaller.DataDirs, error) { return s.data, s.dataErr }

func (sourcedTree) Identity() (buildvcs.Identity, error) { return buildvcs.Identity{}, nil }

func (sourcedTree) Excludes() (info, global []string, err error) { return nil, nil, nil }

func (s sourcedTree) KeptHome() ([]string, error) { return s.keptHome, nil }

func (sourcedTree) Delta([]string) (treeDelta, error) { return treeDelta{}, nil }

// Write writes `tree` to w, whatever the delta, and names no file as sent.
func (sourcedTree) Write(w io.Writer, _ treeDelta) (sentFiles, error) {
	_, err := io.WriteString(w, "tree")
	return nil, err
}

// Dependencies returns the archive of the source for `language`, for the missing dependencies.
func (s sourcedTree) Dependencies(ctx context.Context, language farmwire.Language, missing []farmwire.Dependency) (*farmcaller.DependencyArchive, error) {
	return s.sources[language].Archive(ctx, missing)
}

// Toolchain returns the Go toolchain.
func (sourcedTree) Toolchain(context.Context) (farmwire.Toolchain, error) {
	return farmwire.Toolchain{Language: farmwire.LanguageGo, Version: "go1.99.0"}, nil
}

// stalledTree is a farm tree whose dependency gathering of language stalls until its context ends;
// the empty language is the run's own, and every other language's gathering sends nothing.
// A registry that stalls mid-body does the same.
type stalledTree struct {
	sourcedTree
	language farmwire.Language
}

// Dependencies returns an empty archive for any language but `language`, and for that one it waits.
func (s stalledTree) Dependencies(ctx context.Context, language farmwire.Language, missing []farmwire.Dependency) (*farmcaller.DependencyArchive, error) {
	if language != s.language {
		return &farmcaller.DependencyArchive{}, nil
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(time.Minute):
		return nil, errors.New("the dependency gathering was never ended")
	}
}

// endedLease is a lease of the farm septim, lacking missing, whose run prints output and ends with result.
type endedLease struct {
	farmLease
	missing []farmwire.Dependency
	output  string
	result  farmwire.RunResult
	// written are the chunks of written files the run sends.
	written []farmwire.WrittenChunk
	// joined is the results file the run sends back when the request asks for one.
	joined string
	// lacks is the one file the farm's tree lacks, which the result says of a request that asks about it.
	lacks string
	// roomMB is the memory the farm says its runs may take.
	roomMB int64
	// alone says the farm granted the lease the whole farm.
	alone bool
	// end replaces how the run ends, under the run's own context; nil ends it with result and no error.
	end func(ctx context.Context) (result farmwire.RunResult, finished bool, err error)
}

// Answer returns the septim machine, whose tree is `/farm/tree`, with the lease's missing dependencies.
func (l endedLease) Answer() farmwire.LeaseAnswer {
	return farmwire.LeaseAnswer{Machine: "septim", Tree: "/farm/tree", MissingDependencies: l.missing, MemoryRoomMB: l.roomMB, Alone: l.alone}
}

// Run writes the lease's output to output and returns its result, with true, or ends as the lease's end does.
func (l endedLease) Run(ctx context.Context, request farmwire.RunRequest, tree func(io.Writer) error, output io.Writer) (farmwire.RunResult, bool, error) {
	if err := tree(io.Discard); err != nil {
		return farmwire.RunResult{}, false, err
	}
	if _, err := io.WriteString(output, l.output); err != nil {
		return farmwire.RunResult{}, false, err
	}
	for _, chunk := range l.written {
		receiver := output.(interface {
			ReceiveWritten(farmwire.WrittenChunk) error
		})
		if err := receiver.ReceiveWritten(chunk); err != nil {
			return farmwire.RunResult{}, false, err
		}
	}
	if l.joined != "" && request.AsksForJUnitFile() {
		receiver := output.(interface {
			ReceiveResults(farmwire.ResultsChunk) error
		})
		if err := receiver.ReceiveResults(farmwire.ResultsChunk{Data: []byte(l.joined), Last: true}); err != nil {
			return farmwire.RunResult{}, false, err
		}
	}
	if l.end != nil {
		return l.end(ctx)
	}
	l.result.AskedFileMissing = l.lacks != "" && request.AskedFile == l.lacks
	return l.result, true, nil
}

// checkNoVerdict checks a result that judged no code on machine and names cause.
func checkNoVerdict(t *testing.T, got tierResult, stderr, machine, cause string) {
	t.Helper()
	if !strings.Contains(got.noVerdict, cause) || !strings.Contains(stderr, got.noVerdict) {
		t.Errorf("noVerdict = %q, stderr %q; want a printed line naming %q", got.noVerdict, stderr, cause)
	}
	record := got.record
	if record.Outcome != gateslot.OutcomeNoVerdict || record.ExitCode != 1 || record.Host != machine || record.Failed != 0 || len(record.Failures) != 0 || len(got.failures) != 0 {
		t.Errorf("record = %+v, failures %+v; want a no-verdict record on %s with no failed test", record, got.failures, machine)
	}
}

// checkFallback checks a result of an attempt that ran nothing and names cause.
func checkFallback(t *testing.T, got tierResult, cause string) {
	t.Helper()
	if !strings.Contains(got.fallback, cause) || got.record.Outcome != "" || got.noVerdict != "" {
		t.Errorf("fallback = %q, record %+v; want a fallback naming %q and no record", got.fallback, got.record, cause)
	}
}

func TestRunFarmAttemptJudgesOnTheCallersSide(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		lease   endedLease
		tierEnv map[string]string
		env     []string
		// exported are variables of the calling shell, which the call's environment holds unchanged.
		exported []string
		// tree replaces the tree whose dependency source sends nothing; nil keeps it.
		tree             farmTree
		farmDependencies time.Duration
		// junit makes the tier one whose counts come from a JUnit file, which the lease sends none of.
		junit bool
		// end ends the run in the lease's place, and may cancel the call; nil ends it as the lease does.
		end func(ctx context.Context, cancelCall func()) (farmwire.RunResult, bool, error)
		// unit is the tier's timeout and each allowance beside it; 0 means a minute.
		unit time.Duration
		// counter and command, when set, replace the tier's.
		counter, command string
		// project, when set, is a project file of the worktree and replaces the run's target.
		project string
		// quiet, when set, holds the run after its output until a quiet line ends in it, and then ends it timed out.
		// A printed line and a cause of the result must both end in it.
		quiet string
		// earlierMB, when set, is what each package held in earlier runs, and they are the run's targets, two at a time.
		earlierMB map[string]int64
		// held are files the worktree holds, by path.
		held map[string]string
		// budgetRerun runs the attempt as the re-run of a budget check, which must neither fail nor give the farm up.
		budgetRerun bool
		check       func(t *testing.T, got tierResult, stderr string)
	}{
		{
			name: "packages that would pass the farm's memory together run apart there, and the record keeps what each held",
			lease: endedLease{roomMB: 100, result: farmwire.RunResult{Started: true, AllRan: true,
				MemoryPeaks: []farmwire.MemoryPeaks{{DirsMB: map[string]int64{"a": 70, "b": 60}, TreeMB: 90}}}},
			earlierMB: map[string]int64{"a": 60, "b": 60},
			check: func(t *testing.T, got tierResult, _ string) {
				if strings.Count(got.record.Command, "( true; ") != 2 {
					t.Errorf("command = %q; want it in two parts", got.record.Command)
				}
				want := []gateslot.PackagePeak{{Package: "a", PeakMB: 70}, {Package: "b", PeakMB: 60}}
				if !slices.Equal(got.record.PackagePeaks, want) || got.record.MissingPeaks != nil {
					t.Errorf("peaks = %+v, missing %+v; want %+v and none missing", got.record.PackagePeaks, got.record.MissingPeaks, want)
				}
			},
		},
		{
			name: "a run that had the farm alone is recorded so, with the threads it could use",
			lease: endedLease{alone: true, result: farmwire.RunResult{Started: true, AllRan: true,
				CPUs: farmwire.CPUs{Allowed: 24, Online: 32}}},
			check: func(t *testing.T, got tierResult, _ string) {
				if !got.record.FarmAlone || got.record.FarmCPUs.Allowed != 24 {
					t.Errorf("farm alone = %t on %d threads; want true on 24", got.record.FarmAlone, got.record.FarmCPUs.Allowed)
				}
			},
		},
		{
			name:      "a farm of an earlier build, which tells no memory, gets the command as it is, and the record says so",
			lease:     endedLease{result: farmwire.RunResult{Started: true, AllRan: true}},
			earlierMB: map[string]int64{"a": 60, "b": 60},
			check: func(t *testing.T, got tierResult, _ string) {
				if want := "true; : './a' './b'"; got.record.Command != want {
					t.Errorf("command = %q; want %q", got.record.Command, want)
				}
				if missing := got.record.MissingPeaks; len(missing) != 1 || missing[0].Reason != peakEarlierFarm {
					t.Errorf("missing peaks = %+v; want one entry that names the farm's earlier build", missing)
				}
			},
		},
		{
			name:  "a silent go-json run names the test it started",
			lease: endedLease{output: `{"Action":"run","Package":"example.com/m/p","Test":"TestHang"}` + "\n"},
			quiet: "example.com/m/p: TestHang",
		},
		{
			name: "a silent nextest run names the tests of its latest slow lines, though it left no results file",
			lease: endedLease{output: "        SLOW [> 60.000s] bin done\n        PASS [  61.000s] bin done\n" +
				"\x1b[33m        SLOW\x1b[0m [> 60.000s] (───) bin suite::hangs\n  TRY 2 SLOW [> 60.000s] bin suite::hangs\n"},
			junit: true, counter: counterNextest,
			quiet: "the tests last reported as slow on the farm: bin suite::hangs",
		},
		{
			name:    "a silent run of a runner that reports no test says so",
			counter: "exit-code",
			quiet:   "what still runs on the farm cannot be read",
		},
		{
			name:    "a passing vstest run that ran no test says so",
			lease:   endedLease{output: dotnetTestRecording(t, "vstest-no-match.txt"), result: farmwire.RunResult{Started: true, AllRan: true}},
			counter: counterVSTest,
			check: func(t *testing.T, got tierResult, stderr string) {
				const want = "gate test: tier6 ran no test of ./pkg: dotnet test exited 0 and reported no test"
				if got.record.ExitCode != 0 || !strings.Contains(stderr, want) || !strings.Contains(string(got.log), want) {
					t.Errorf("exit %d, stderr %q, log %q; want exit 0 and both to hold %q", got.record.ExitCode, stderr, got.log, want)
				}
			},
		},
		{
			name:    "a passing vstest run whose project was never built on the farm fails",
			lease:   endedLease{result: farmwire.RunResult{Started: true, AllRan: true}, lacks: "new/obj/project.assets.json"},
			counter: counterVSTest,
			project: "new/new.csproj",
			check: func(t *testing.T, got tierResult, stderr string) {
				const want = "gate test: tier6 ran no test of new/new.csproj: dotnet test exited 0, but the project was never built"
				isCause := slices.ContainsFunc(got.causes, func(cause string) bool { return strings.HasPrefix(cause, want) })
				if got.record.ExitCode != 1 || got.noVerdict != "" || !isCause || !strings.Contains(stderr, want) || !strings.Contains(string(got.log), want) {
					t.Errorf("exit %d, noVerdict %q, causes %q, stderr %q, log %q; want exit 1, a verdict and the others to hold %q",
						got.record.ExitCode, got.noVerdict, got.causes, stderr, got.log, want)
				}
			},
		},
		{
			name: "a vstest run's joined TRX files tell which test skipped for a program the farm lacks",
			lease: endedLease{
				output: dotnetTestRecording(t, "vstest-skipped.txt"), result: farmwire.RunResult{Started: true, AllRan: true},
				joined: "\uFEFF<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<TestRun><Results><UnitTestResult testName=\"Other\" outcome=\"NotExecuted\">" +
					"<Output><ErrorInfo><Message>not written yet</Message></ErrorInfo></Output></UnitTestResult></Results></TestRun>" +
					"\uFEFF<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<TestRun><Results><UnitTestResult testName=\"Later\" outcome=\"NotExecuted\">" +
					"<Output><ErrorInfo><Message>farmtool is not on PATH</Message></ErrorInfo></Output></UnitTestResult></Results></TestRun>",
			},
			counter: counterVSTest, command: "dotnet test {targets}",
			check: func(t *testing.T, got tierResult, stderr string) {
				want := []toolSkip{{test: "Later", reason: "farmtool is not on PATH"}}
				if got.record.ExitCode != 0 || got.record.Skipped != 1 || !slices.Equal(got.toolSkips, want) || strings.Contains(stderr, "cannot read") {
					t.Errorf("record %+v, tool skips %+v, stderr %q; want a pass with the console's one skip, %+v and no line on unread reasons",
						got.record, got.toolSkips, stderr, want)
				}
			},
		},
		{
			name: "a vstest run whose TRX files cover only some of its skips reads those and names the rest",
			lease: endedLease{
				output: dotnetTestRecording(t, "vstest-skipped.txt") + dotnetTestRecording(t, "vstest-skipped.txt"),
				result: farmwire.RunResult{Started: true, AllRan: true},
				joined: "<TestRun><Results><UnitTestResult testName=\"Later\" outcome=\"NotExecuted\">" +
					"<Output><ErrorInfo><Message>farmtool is not on PATH</Message></ErrorInfo></Output></UnitTestResult></Results></TestRun>",
			},
			counter: counterVSTest, command: "dotnet test {targets}",
			check: func(t *testing.T, got tierResult, stderr string) {
				want := []toolSkip{{test: "Later", reason: "farmtool is not on PATH"}}
				const line = "on the farm machine septim, 1 of them for reasons the gate cannot read"
				if got.record.Skipped != 2 || !slices.Equal(got.toolSkips, want) || !strings.Contains(stderr, line) {
					t.Errorf("record %+v, tool skips %+v, stderr %q; want two skips, %+v and a line that holds %q",
						got.record, got.toolSkips, stderr, want, line)
				}
			},
		},
		{
			name:    "a vstest run that sends no TRX file back names its skipped tests",
			lease:   endedLease{output: dotnetTestRecording(t, "vstest-skipped.txt"), result: farmwire.RunResult{Started: true, AllRan: true}},
			counter: counterVSTest, command: "dotnet test {targets}",
			check: func(t *testing.T, got tierResult, stderr string) {
				const want = "on the farm machine septim, 1 in all, for reasons the gate cannot read, so none of them runs again on this machine: Later; way forward: "
				if got.record.ExitCode != 0 || got.noVerdict != "" || !strings.Contains(stderr, want) || !strings.Contains(string(got.log), want) {
					t.Errorf("exit %d, noVerdict %q, stderr %q, log %q; want a pass and both to hold %q", got.record.ExitCode, got.noVerdict, stderr, got.log, want)
				}
			},
		},
		{
			name:    "a vstest run that did not use its filter says so among the causes",
			lease:   endedLease{output: dotnetTestRecording(t, "property-ignored-filter.txt"), result: farmwire.RunResult{Started: true, ExitCode: 1, AllRan: true}},
			counter: counterVSTest,
			check: func(t *testing.T, got tierResult, stderr string) {
				const want = "gate test: tier6 did not use its test filter: dotnet test warned MTP0001"
				isCause := slices.ContainsFunc(got.causes, func(cause string) bool { return strings.HasPrefix(cause, want) })
				if !strings.Contains(stderr, want) || !strings.Contains(string(got.log), want) || !isCause {
					t.Errorf("stderr %q, log %q, causes %q; want each to hold %q", stderr, got.log, got.causes, want)
				}
			},
		},
		{
			name: "a result judges the code whatever ended the run after it",
			end: func(_ context.Context, cancelCall func()) (farmwire.RunResult, bool, error) {
				cancelCall()
				return farmwire.RunResult{Started: true}, true, errors.New("the connection closed after the result")
			},
			check: func(t *testing.T, got tierResult, _ string) {
				if got.noVerdict != "" || got.fallback != "" || got.record.Host != "septim" {
					t.Errorf("noVerdict = %q, fallback %q, record %+v; want neither and a record on septim", got.noVerdict, got.fallback, got.record)
				}
			},
		},
		{
			name: "a passed deadline is named ahead of a later cancel and error",
			unit: time.Millisecond,
			end: func(ctx context.Context, cancelCall func()) (farmwire.RunResult, bool, error) {
				<-ctx.Done()
				cancelCall()
				return farmwire.RunResult{}, false, ctx.Err()
			},
			check: func(t *testing.T, got tierResult, stderr string) {
				checkNoVerdict(t, got, stderr, "septim", "the farm sent no result within")
			},
		},
		{
			name: "a failed command that sent no results file failed of its own and is named with its last line of output",
			lease: endedLease{
				output: "error: Failed to download `pygments==2.21.1`\n  cause: Network connectivity is disabled",
				result: farmwire.RunResult{Started: true, ExitCode: 101},
			},
			junit: true,
			check: func(t *testing.T, got tierResult, stderr string) {
				checkNoVerdict(t, got, stderr, "septim", "the farm sent back no JUnit XML file")
				checkNoVerdict(t, got, stderr, "septim", `code 101; the last line of its output: "cause: Network connectivity is disabled"`)
				if !got.failedWithoutResults {
					t.Errorf("failedWithoutResults = false; want true")
				}
			},
		},
		{
			name: "a command that sent no results file since the farm lacks a package did not fail of its own",
			lease: endedLease{
				output: "npm error request to https://registry.example/absent/-/absent-1.0.0.tgz failed: cache mode is 'only-if-cached' but no cached response is available.",
				result: farmwire.RunResult{Started: true, ExitCode: 1},
			},
			junit: true,
			check: func(t *testing.T, got tierResult, stderr string) {
				checkNoVerdict(t, got, stderr, "septim", "the farm sent back no JUnit XML file")
				if got.failedWithoutResults {
					t.Errorf("failedWithoutResults = true; want false")
				}
				markFarmLacks(&got, "tier6", "/farm/tree")
				if len(got.record.FarmLacks) != 1 || !strings.Contains(got.causes[len(got.causes)-1], "absent-1.0.0.tgz") {
					t.Errorf("FarmLacks = %q, causes %q; want both to name the package", got.record.FarmLacks, got.causes)
				}
			},
		},
		{
			name: "a lack that names a path in the run's tree names it from the tree",
			lease: endedLease{
				output: "/farm/tree/A.csproj : error : Unable to find fallback package folder '/farm/tree/fallback'.\n",
				result: farmwire.RunResult{Started: true, ExitCode: 1},
			},
			check: func(t *testing.T, got tierResult, _ string) {
				markFarmLacks(&got, "tier6", "/farm/tree")
				if want := []string{"Unable to find fallback package folder './fallback'."}; !slices.Equal(got.record.FarmLacks, want) {
					t.Errorf("FarmLacks = %q; want %q", got.record.FarmLacks, want)
				}
			},
		},
		{
			name:  "a crashed command that sent no results file is the farm's",
			lease: endedLease{result: farmwire.RunResult{Started: true, ExitCode: 134}},
			junit: true,
			check: func(t *testing.T, got tierResult, stderr string) {
				checkNoVerdict(t, got, stderr, "septim", "the farm sent back no JUnit XML file")
				if got.failedWithoutResults {
					t.Errorf("failedWithoutResults = true; want false")
				}
			},
		},
		{
			name:  "a refused run judges nothing",
			lease: endedLease{result: farmwire.RunResult{Refusal: "it holds no such toolchain"}},
			junit: true,
			check: func(t *testing.T, got tierResult, stderr string) {
				checkNoVerdict(t, got, stderr, "septim", "the farm could not run it: it holds no such toolchain")
				if missing := got.record.MissingPeaks; len(missing) != 1 || missing[0].Reason != peakNoVerdict {
					t.Errorf("missing peaks = %+v; want one entry that says the run has no verdict", missing)
				}
			},
		},
		{
			name:  "a farm short of free space judges nothing, whatever else its result says",
			lease: endedLease{result: farmwire.RunResult{LowFreeSpace: true, CacheFault: "a damaged file", Refusal: "it holds no such toolchain"}},
			check: func(t *testing.T, got tierResult, stderr string) {
				checkNoVerdict(t, got, stderr, "septim", "the farm ran short of free space during the run")
			},
		},
		{
			name:             "a dependency gathering that stalls past its bound falls back with no record",
			tree:             stalledTree{},
			farmDependencies: time.Millisecond,
			check: func(t *testing.T, got tierResult, _ string) {
				checkFallback(t, got, "gathering the dependencies the farm lacks took longer than 1ms")
			},
		},
		{
			name: "a dependency gathering of another language that stalls past its bound leaves the run to go ahead",
			lease: endedLease{
				missing: []farmwire.Dependency{{Name: "NUnit", Version: "4.3.2", Language: "dotnet"}},
				result:  farmwire.RunResult{Started: true},
			},
			tree:             stalledTree{language: "dotnet"},
			farmDependencies: time.Millisecond,
			check: func(t *testing.T, got tierResult, _ string) {
				if got.fallback != "" || got.record.Host != "septim" {
					t.Errorf("fallback = %q, record %+v; want no fallback and a record on septim", got.fallback, got.record)
				}
			},
		},
		{
			name: "a run request over the frame cap falls back with no record",
			env:  []string{"BIG=" + strings.Repeat("x", farmwire.MaxFrameBytes)},
			check: func(t *testing.T, got tierResult, _ string) {
				checkFallback(t, got, "over the farm's cap")
			},
		},
		{
			name:    "a tier env that overrides the session's and sets -trimpath is named",
			tierEnv: map[string]string{"GOFLAGS": "-trimpath"},
			check: func(t *testing.T, got tierResult, stderr string) {
				first, _, _ := strings.Cut(string(got.log), "\n")
				if !strings.Contains(first, "GOFLAGS=-trimpath") || !strings.Contains(stderr, first) {
					t.Errorf("log opens %q, stderr %q; want the env override line in both", first, stderr)
				}
				if !strings.Contains(got.trimpathNote, "-trimpath") {
					t.Errorf("trimpathNote = %q; want the trimpath line", got.trimpathNote)
				}
			},
		},
		{
			name: "a Go toolchain crash is no verdict and names the machine and its toolchain, and one a second machine repeats is a failure",
			lease: endedLease{
				output: `{"Action":"pass","Package":"example.com/m/a","Test":"TestA"}` + "\n" +
					"unexpected fault address 0x0\nfatal error: fault\ncmd/compile/internal/gc.dumpLinkerObj(...)\n",
				result: farmwire.RunResult{ExitCode: 1},
			},
			check: func(t *testing.T, got tierResult, stderr string) {
				checkNoVerdict(t, got, stderr, "septim", "a Go toolchain program crashed")
				record := got.record
				if !record.ToolchainCrash || record.Discovered != 0 || record.Passed != 0 || record.Skipped != 0 || record.Launches != nil {
					t.Errorf("record = %+v; want a toolchain crash with no test count and no launches", record)
				}
				if missing := record.MissingPeaks; len(missing) != 1 || missing[0].Reason != peakNoVerdict {
					t.Errorf("missing peaks = %+v; want one entry that says the run has no verdict", missing)
				}
				if !strings.Contains(got.noVerdict, "go1.99.0") {
					t.Errorf("noVerdict = %q; want it to name the toolchain go1.99.0", got.noVerdict)
				}

				judgeRepeatedCrash(&got, io.Discard, tierRun{number: 6}, "osl46", "septim")
				if faultedOnFarm(got) || got.record.Outcome != "failed" || got.record.ExitCode != 1 || len(got.causes) != 1 || !strings.Contains(got.causes[0], "osl46 and septim") {
					t.Errorf("after a repeated crash: record %+v, causes %q; want a failed run whose one cause names both machines", got.record, got.causes)
				}
			},
		},
		{
			name: "a build step that read a damaged build-cache file of the farm is no verdict",
			lease: endedLease{
				output: "vet: $WORK/b595/_cgo_import.go:1:1: expected 'package', found 'EOF'\n",
				result: farmwire.RunResult{Started: true, ExitCode: 1, CacheFault: "$WORK/b595/_cgo_import.go:1:1"},
			},
			check: func(t *testing.T, got tierResult, stderr string) {
				checkNoVerdict(t, got, stderr, "septim", "a build step read a damaged file of the farm's own build cache")
			},
		},
		{
			name: "the crash reports of a crashed runtime are named",
			lease: endedLease{
				output: "Fatal error.\nInternal CLR error. (0x80131506)\n",
				result: farmwire.RunResult{Started: true, ExitCode: 134, CrashReports: []string{"dotnet-crash-7.crashreport.json", "dotnet-crash-9.crashreport.json"}},
			},
			check: func(t *testing.T, got tierResult, stderr string) {
				want := "gate test: tier6 on the farm machine septim: a crashed runtime of the run wrote crash reports, " +
					"copied into the run's output: dotnet-crash-7.crashreport.json, dotnet-crash-9.crashreport.json"
				if !strings.Contains(stderr, want+"\n") || !strings.Contains(string(got.log), want+"\n") || !slices.Contains(got.causes, want) {
					t.Errorf("stderr %q, log %q, causes %q; want each to hold %q", stderr, got.log, got.causes, want)
				}
			},
		},
		{
			name: "a budget re-run with no verdict that kept an edited file stays the farm's",
			lease: endedLease{
				result:  farmwire.RunResult{LowFreeSpace: true, Written: []string{"notes.txt"}},
				written: []farmwire.WrittenChunk{{Path: "notes.txt", Mode: 0o644, Data: []byte("the farm's"), Last: true}},
			},
			held:        map[string]string{"notes.txt": "mine"},
			budgetRerun: true,
			check: func(t *testing.T, got tierResult, stderr string) {
				checkNoVerdict(t, got, stderr, "septim", "the farm ran short of free space during the run")
				if !strings.Contains(got.editedLine, `"notes.txt"`) || !slices.Contains(got.causes, got.editedLine) {
					t.Errorf("editedLine = %q, causes %q; want a cause naming notes.txt", got.editedLine, got.causes)
				}
			},
		},
		{
			name:    "an exported variable that the tier's code mentions is named as left out, without its value",
			lease:   endedLease{result: farmwire.RunResult{Started: true, AllRan: true}},
			tierEnv: map[string]string{"TIER_SETS": "on"},
			exported: []string{"HUNT_SETTING=made-up-value", "HUNT=1", "ONLY_IN_PROSE=1", "TIER_SETS=on", "HOME=/home/user",
				"DISPLAY=:0", "GOPROXY=off", "GOTOOLCHAIN=auto", "DOTNET_NOLOGO=0"},
			held: map[string]string{
				"pkg/a_test.go": `package pkg; var read = []string{os.Getenv("HUNT_SETTING"), os.Getenv("TIER_SETS"), os.Getenv("HOME"),
					os.Getenv("DISPLAY"), os.Getenv("GOPROXY"), os.Getenv("GOTOOLCHAIN"), os.Getenv("DOTNET_NOLOGO")}`,
				"README.md": "Set ONLY_IN_PROSE.\n",
			},
			budgetRerun: true,
			check: func(t *testing.T, got tierResult, stderr string) {
				const want = "gate test: tier6 runs on the farm machine septim without HUNT_SETTING: "
				isNote := slices.ContainsFunc(got.notes, func(note string) bool { return strings.HasPrefix(note, want) })
				if !strings.Contains(stderr, want) || !strings.Contains(string(got.log), want) || !isNote {
					t.Errorf("stderr %q, log %q, notes %q; want each to hold %q", stderr, got.log, got.notes, want)
				}
				if strings.Contains(stderr, "made-up-value") {
					t.Errorf("stderr = %q; want it without the variable's value", stderr)
				}
			},
		},
		{
			name: "a written file under a kept-home name is held back, and the kept-home line is a note and no cause",
			lease: endedLease{
				result:  farmwire.RunResult{Started: true, Written: []string{"credentials.json"}},
				written: []farmwire.WrittenChunk{{Path: "credentials.json", Mode: 0o644, Data: []byte("x"), Last: true}},
			},
			tree: sourcedTree{
				sources:  map[farmwire.Language]farmcaller.DependencySource{"": {Language: farmwire.LanguageGo, Languages: gateslot.FarmFacts(langtable.Shipped())}},
				keptHome: []string{"credentials.json"},
			},
			check: func(t *testing.T, got tierResult, _ string) {
				if len(got.causes) != 1 || !strings.Contains(got.causes[0], `not copied back: "credentials.json"`) {
					t.Errorf("causes = %q; want one naming credentials.json as not copied back", got.causes)
				}
				if len(got.notes) != 1 || !strings.Contains(got.notes[0], `without "credentials.json"`) {
					t.Errorf("notes = %q; want the kept-home line", got.notes)
				}
			},
		},
		{
			name: "a data directory that cannot be sent refuses the run with no record",
			tree: sourcedTree{dataErr: errors.New(`the directory "~/recordings" cannot be sent`)},
			check: func(t *testing.T, got tierResult, _ string) {
				if !strings.Contains(got.refusal, "tier6") || !strings.Contains(got.refusal, "~/recordings") || got.record.Outcome != "" {
					t.Errorf("refusal = %q, record %+v; want a refusal naming the tier and the directory, and no record", got.refusal, got.record)
				}
			},
		},
		{
			name: "a farm of an earlier build, whose grant does not say it keeps data, gets no run that needs data",
			tree: sourcedTree{data: farmcaller.DataDirs{Dirs: []farmwire.DataDir{{Path: "recordings"}}}},
			check: func(t *testing.T, got tierResult, _ string) {
				checkFallback(t, got, "earlier build that knows no gate.tiers.tier6.farm_data")
			},
		},
		{
			name: "the extra toolchains the farm run had are kept for the carried-program check",
			lease: endedLease{
				result: farmwire.RunResult{Started: true, ExtraToolchains: []farmwire.Toolchain{{Language: "typescript", Version: "v22.12.0"}}},
			},
			check: func(t *testing.T, got tierResult, _ string) {
				want := []farmwire.Toolchain{{Language: "typescript", Version: "v22.12.0"}}
				if !slices.Equal(got.farmExtraToolchains, want) {
					t.Errorf("farmExtraToolchains = %v; want %v", got.farmExtraToolchains, want)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			// The farm names no missing dependency, so the source's archive is empty and starts no program.
			var tree farmTree = sourcedTree{sources: map[farmwire.Language]farmcaller.DependencySource{
				"": {Language: farmwire.LanguageGo, Languages: gateslot.FarmFacts(langtable.Shipped()), Dir: root, Env: append(os.Environ(), "GOMODCACHE="+root)},
			}}
			if tt.tree != nil {
				tree = tt.tree
			}
			var out, stderr bytes.Buffer
			run := tierRun{
				number:      6,
				tier:        gateslot.Tier{Command: "true; : {targets}", TimeoutMin: 1, Counter: counterGoJSON, Env: tt.tierEnv},
				invocations: []invocation{{targets: []string{"./pkg"}}},
			}
			if tt.junit {
				run.tier.Command, run.tier.Counter, run.tier.Results = "true; : {targets} {args}", counterPytest, resultsJUnit
			}
			run.tier.Counter, run.tier.Command = cmp.Or(tt.counter, run.tier.Counter), cmp.Or(tt.command, run.tier.Command)
			if tt.project != "" {
				// A farm call may have restored the project on this machine, while the farm's tree lacks the restore output.
				restored := filepath.ToSlash(filepath.Join(filepath.Dir(tt.project), "obj", "project.assets.json"))
				plankit.WriteTree(t, root, map[string]string{tt.project: "<Project />", restored: "{}"})
				run.invocations[0].targets = []string{tt.project}
			}
			unit := cmp.Or(tt.unit, time.Minute)
			request := testRequest{
				root: root, stderr: &stderr, sessionEnv: append([]string{"GOFLAGS=-v"}, tt.exported...),
				timeoutUnit: unit, farmGrace: unit, farmSetup: unit, farmDependencies: tt.farmDependencies, goNotices: true,
			}
			if tt.earlierMB != nil {
				run.tier.Command, run.tier.Parallel = "true; : {test_targets}", 2
				run.invocations[0].targets = []string{"./a", "./b"}
				request.tierTestsUnread, request.memoryGuarding = true, true
				request.earlierPeaks = func(int) map[string]int64 {
					earlier := map[string]int64{}
					for pkg, held := range tt.earlierMB {
						earlier[pkg] = held << 20
					}
					return earlier
				}
			}
			ctx, cancelCall := context.WithCancel(t.Context())
			t.Cleanup(cancelCall)
			lease := tt.lease
			if tt.end != nil {
				lease.end = func(runCtx context.Context) (farmwire.RunResult, bool, error) { return tt.end(runCtx, cancelCall) }
			}
			if tt.quiet != "" {
				request.quietAfter = 50 * time.Millisecond
				reported := make(chan struct{})
				var once sync.Once
				request.phase = func(phase runPhase) {
					if strings.HasSuffix(phase.Quiet, tt.quiet) {
						once.Do(func() { close(reported) })
					}
				}
				lease.end = func(context.Context) (farmwire.RunResult, bool, error) {
					select {
					case <-reported:
					case <-time.After(10 * time.Second):
						t.Errorf("no quiet line ended in %q", tt.quiet)
					}
					return farmwire.RunResult{Started: true, ExitCode: 1, TimedOut: true}, true, nil
				}
			}

			plankit.WriteTree(t, root, tt.held)
			var got tierResult
			if tt.budgetRerun {
				e := &execution{
					ctx: ctx, out: &out, env: slices.Concat(tt.env, tt.exported), request: request,
					cfg: gateslot.Config{Languages: langtable.Shipped(), Scoper: "go",
						Farm: gateslot.FarmConfig{Toolchains: []string{"dotnet"}}},
				}
				var cause string
				got, cause = e.rerunOnFarm(lease, tree, "septim", 1, false, func() { t.Error("the re-run gave the farm up") })(run)
				if cause != "" {
					t.Fatalf("the re-run could not run: %s", cause)
				}
			} else {
				got = runFarmAttempt(ctx, &out, run, tt.env, request, farmBuildStep{}, lease, tree)
			}

			if tt.quiet != "" {
				named := slices.ContainsFunc(got.causes, func(cause string) bool { return strings.HasSuffix(cause, tt.quiet) })
				if !strings.Contains(stderr.String(), tt.quiet+"\n") || !named {
					t.Errorf("stderr %q, causes %q; want a printed line and a cause that end in %q", stderr.String(), got.causes, tt.quiet)
				}
				return
			}
			tt.check(t, got, stderr.String())
		})
	}
}

func TestFarmRunRequest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := t.TempDir()
	const treeDir = "/farm/tree"
	other := t.TempDir()
	env := []string{
		"SESSION_ONLY=1",
		"X=" + filepath.Join(root, "a"),
		"Y=" + other,
		"XDG_RUNTIME_DIR=/run/user/1000",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"CLAUDE_CONFIG_DIR=/home/user/.claude-account2",
		"HUB_SAME=1",
		"SHADOW=b",
		"MSBUILDDISABLENODEREUSE=1",
		"LANG=nb_NO.UTF-8",
		"LC_NUMERIC=de_DE.UTF-8",
		"LC_TIME=nb_NO.UTF-8",
		"TZ=Asia/Tokyo",
	}
	identity := buildvcs.Identity{Revision: "abc123", Modified: true}
	run := tierRun{
		number: 1,
		tier: gateslot.Tier{
			Command: "go test {targets}", TimeoutMin: 2,
			Env: map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(root, "login"), "LYM_TEST_TIER": "0-1", "SHADOW": "a", "LC_TIME": "C"},
		},
		scopeForm:   scopeTargets,
		invocations: []invocation{{dir: "sub", targets: []string{"./a"}}},
	}
	request := testRequest{
		root: root, timeoutUnit: time.Minute, farmGrace: 30 * time.Second, watching: false,
		hubEnv: envconfig.Config{Vars: map[string]string{"HUB_SAME": "1", "SHADOW": "b"}},
		sessionEnv: []string{
			"SESSION_ONLY=1", "Y=/session", "HUB_SAME=1", "MSBUILDDISABLENODEREUSE=1", "LYM_TEST_TIER=0-1", "SHADOW=a",
			"LANG=nb_NO.UTF-8", "LC_NUMERIC=de_DE.UTF-8", "LC_TIME=nb_NO.UTF-8", "TZ=Asia/Tokyo",
		},
		machineZone: "Europe/Oslo",
	}

	got, commands, reason := farmRunRequest(context.Background(), run, env, request, farmBuildStep{}, treeDir, identity)

	if reason != "" || len(got.Commands) != 1 || len(commands) != 1 || got.BuildKey != "" {
		t.Fatalf("farmRunRequest() = %d commands, %q, reason %q, build key %q; want one command, no reason and no build key",
			len(got.Commands), commands, reason, got.BuildKey)
	}
	sent := got.Commands[0]
	if sent.Dir != "/farm/tree/sub" || sent.Line != commands[0] {
		t.Errorf("sent command = %q in %q; want %q in /farm/tree/sub", sent.Line, sent.Dir, commands[0])
	}
	wantEnv := []string{
		"X=/farm/tree/a", "Y=" + other, "HUB_SAME=1", "MSBUILDDISABLENODEREUSE=1", "LANG=nb_NO.UTF-8", "LC_NUMERIC=de_DE.UTF-8",
		"TZ=Asia/Tokyo", "CLAUDE_CONFIG_DIR=/farm/tree/login", "LC_TIME=C", "LYM_TEST_TIER=0-1", "SHADOW=a", "GOFLAGS=-count=1",
	}
	if !slices.Equal(got.Env, wantEnv) {
		t.Errorf("sent env = %q; want %q", got.Env, wantEnv)
	}
	withoutZone := slices.DeleteFunc(slices.Clone(env), func(entry string) bool { return strings.HasPrefix(entry, "TZ=") })
	zoned, _, _ := farmRunRequest(context.Background(), run, withoutZone, request, farmBuildStep{}, treeDir, identity)
	if !slices.Contains(zoned.Env, "TZ=Europe/Oslo") {
		t.Errorf("sent env of a call without TZ = %q; want it to hold this machine's zone, TZ=Europe/Oslo", zoned.Env)
	}
	ownZoneFile := append(slices.Clone(withoutZone), "TZ=:/etc/localtime")
	named, _, _ := farmRunRequest(context.Background(), run, ownZoneFile, request, farmBuildStep{}, treeDir, identity)
	if !slices.Contains(named.Env, "TZ=Europe/Oslo") || slices.Contains(named.Env, "TZ=:/etc/localtime") {
		t.Errorf("sent env of a call whose TZ names its own zone file = %q; want TZ=Europe/Oslo in its place", named.Env)
	}
	if got.Watching || got.Revision != "abc123" || !got.Modified || got.TimeoutSeconds != 120 || got.GraceSeconds != 30 || got.Tier != "tier1" || !got.KeepGoing {
		t.Errorf("request = %+v; want the watchdog off, the identity abc123 modified, timeout 120 s, grace 30 s, tier1 and one that keeps going", got)
	}

	cacheFlags := []struct {
		name     string
		manual   bool
		runsLive bool
		want     string
	}{
		{"a test_cache tier keeps its results under its own cache key", false, false, "GOFLAGS=-skip=^tier1$"},
		{"a test_cache tier in a call that must start its tests keeps no cache", false, true, "GOFLAGS=-count=1"},
		{"a manual test_cache tier keeps no cache", true, false, "GOFLAGS=-count=1"},
	}
	for _, tt := range cacheFlags {
		cached := run
		cached.tier.TestCache, cached.tier.Manual = true, tt.manual
		live := request
		live.runsLive = tt.runsLive
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, _, _ := farmRunRequest(context.Background(), cached, env, live, farmBuildStep{}, treeDir, identity)
			if len(got.Env) == 0 || got.Env[len(got.Env)-1] != tt.want {
				t.Errorf("farmRunRequest() sent env = %q; want one that ends with %s", got.Env, tt.want)
			}
		})
	}

	build := farmBuildStep{
		step: gateslot.BuildStep{Command: "dotnet build All.sln", Dir: "sln", Env: map[string]string{"OUT": filepath.Join(root, "out")}, TimeoutMin: 3},
		key:  "call",
	}
	got, commands, reason = farmRunRequest(context.Background(), run, env, request, build, treeDir, identity)
	wantCommands := []farmwire.TierCommand{
		{Line: "dotnet build All.sln", Dir: "/farm/tree/sln", Env: []string{"LC_TIME=nb_NO.UTF-8", "SHADOW=b", "OUT=/farm/tree/out"}},
		{Line: "go test './a'", Dir: "/farm/tree/sub"},
	}
	if reason != "" || !reflect.DeepEqual(got.Commands, wantCommands) || !slices.Equal(commands, []string{"dotnet build All.sln", "go test './a'"}) ||
		got.TimeoutSeconds != 300 || got.BuildKey != "call" {
		t.Errorf("farmRunRequest(with a build) = commands %+v, rendered %q, timeout %d s, build key %q, reason %q; want %+v, timeout 300 s, key call and no reason",
			got.Commands, commands, got.TimeoutSeconds, got.BuildKey, reason, wantCommands)
	}

	// A project that sets NuGetAudit itself outranks the variable of a farm run, so the farm's commands hold the property.
	shipped, _ := langtable.Shipped().Lookup("dotnet")
	for command, want := range map[string]string{
		"dotnet test All.sln -c Release":                                           "dotnet test -p:NuGetAudit=false All.sln -c Release",
		"dotnet build All.sln && dotnet test --no-build 'A.csproj' --filter 'A|B'": "dotnet build -p:NuGetAudit=false All.sln && dotnet test -p:NuGetAudit=false --no-build 'A.csproj' --filter 'A|B'",
		"dotnet test --filter 'A|B' 'out/A.dll'":                                   "dotnet test --filter 'A|B' 'out/A.dll'",
		"dotnet tool restore; dotnet build-server shutdown":                        "dotnet tool restore; dotnet build-server shutdown",
		"dotnet run --project App":                                                 "dotnet run -p:NuGetAudit=false --project App",
		`"/usr/bin/dotnet" test All.sln`:                                           `"/usr/bin/dotnet" test -p:NuGetAudit=false All.sln`,
		`grep -q "dotnet" build.log`:                                               `grep -q "dotnet" build.log`,
	} {
		dotnetRun := run
		dotnetRun.farm, dotnetRun.tier.Command = shipped.Farm, command
		got, commands, _ := farmRunRequest(context.Background(), dotnetRun, env, request, farmBuildStep{}, treeDir, identity)
		if len(got.Commands) != 1 || got.Commands[0].Line != want || !slices.Equal(commands, []string{command}) {
			t.Errorf("farmRunRequest(%q) = commands %+v, rendered %q; want %q sent and the command as it is rendered", command, got.Commands, commands, want)
		}
	}

	// A vstest run sends its TRX files back joined, with the exit code of the tests, unless its runner takes other words.
	const joinTRX = "\ngate_exit=$?\ncat \"$LYM_JUNIT_FILE.d\"/*.trx > \"$LYM_JUNIT_FILE\" 2>/dev/null\nexit $gate_exit"
	for _, tt := range []struct{ command, want, wantFormat string }{
		{
			"dotnet test {targets} --no-build",
			`dotnet test './a' --results-directory "$LYM_JUNIT_FILE.d" --logger 'trx;LogFilePrefix=gate' '-v' 'n' --no-build` + joinTRX, resultsJUnit,
		},
		{`dotnet test {targets} {args} --logger "trx;LogFileName=a.trx"`, `dotnet test './a' '-v' 'n' --logger "trx;LogFileName=a.trx"`, ""},
		{"sh -c 'dotnet test {targets} {args}'", "sh -c 'dotnet test './a' '-v' 'n''", ""},
		{"dotnet test {targets} && ./after.sh {args}", "dotnet test './a' && ./after.sh '-v' 'n'", ""},
		{"dotnet test {targets} --collect:Coverage {args}", "dotnet test './a' --collect:Coverage '-v' 'n'", ""},
		{"dotnet test {targets} --blame-crash {args}", "dotnet test './a' --blame-crash '-v' 'n'", ""},
		{
			"dotnet test {targets} -m:$(nproc) 2>&1 {args}",
			`dotnet test './a' -m:$(nproc) 2>&1 --results-directory "$LYM_JUNIT_FILE.d" --logger 'trx;LogFilePrefix=gate' '-v' 'n'` + joinTRX, resultsJUnit,
		},
		{
			"dotnet test {targets} --filter 'A&B' {args}",
			`dotnet test './a' --filter 'A&B' --results-directory "$LYM_JUNIT_FILE.d" --logger 'trx;LogFilePrefix=gate' '-v' 'n'` + joinTRX, resultsJUnit,
		},
		{"dotnet test {targets} -- {args}", "dotnet test './a' -- '-v' 'n'", ""},
		{"dotnet run --project {targets} {args}", "dotnet run --project './a' '-v' 'n'", ""},
	} {
		vstestRun := run
		vstestRun.tier.Command, vstestRun.tier.Counter, vstestRun.args = tt.command, counterVSTest, []string{"-v", "n"}
		got, commands, _ := farmRunRequest(context.Background(), vstestRun, env, request, farmBuildStep{}, treeDir, identity)
		if len(got.Commands) != 1 || got.Commands[0].Line != tt.want || got.ResultsFormat != tt.wantFormat || len(commands) != 1 || strings.Contains(commands[0], "LYM_JUNIT_FILE") {
			t.Errorf("farmRunRequest(vstest %q) = commands %+v, results format %q, rendered %q; want %q sent, format %q and a rendered command without the results file",
				tt.command, got.Commands, got.ResultsFormat, commands, tt.want, tt.wantFormat)
		}
	}

	junitRun := run
	junitRun.tier.Command, junitRun.tier.Counter, junitRun.tier.Results = "pytest {args}", counterPytest, resultsJUnit
	junitRun.args = []string{"-k", "a b"}
	got, _, reason = farmRunRequest(context.Background(), junitRun, env, request, build, treeDir, identity)
	wantJUnitCommands := []farmwire.TierCommand{
		{Line: "dotnet build All.sln", Dir: "/farm/tree/sln", Env: []string{"LC_TIME=nb_NO.UTF-8", "SHADOW=b", "OUT=/farm/tree/out"}},
		{Line: `pytest --junit-xml="$LYM_JUNIT_FILE" '-k' 'a b'`, Dir: "/farm/tree/sub"},
	}
	if reason != "" || !reflect.DeepEqual(got.Commands, wantJUnitCommands) || got.ResultsFormat != resultsJUnit {
		t.Errorf("farmRunRequest(junit tier with a build) = commands %+v, results format %q, reason %q; want %+v, results format junit and no reason",
			got.Commands, got.ResultsFormat, reason, wantJUnitCommands)
	}

	// A vitest tier's narrowed share also passes with no test, which a whole invocation never does.
	vitestRun := junitRun
	vitestRun.tier.Command, vitestRun.tier.Counter = "npx vitest run {args}", counterVitest
	vitestRun.invocations = []invocation{{dir: vitestRun.invocations[0].dir, share: true}}
	got, _, reason = farmRunRequest(context.Background(), vitestRun, env, request, farmBuildStep{}, treeDir, identity)
	wantVitestCommands := []farmwire.TierCommand{
		{Line: `npx vitest run --reporter=default --reporter=junit --outputFile.junit="$LYM_JUNIT_FILE" --allowOnly=false --passWithNoTests '-k' 'a b'`, Dir: "/farm/tree/sub"},
	}
	if reason != "" || !reflect.DeepEqual(got.Commands, wantVitestCommands) || got.ResultsFormat != resultsJUnit {
		t.Errorf("farmRunRequest(vitest share) = commands %+v, results format %q, reason %q; want %+v, results format junit and no reason",
			got.Commands, got.ResultsFormat, reason, wantVitestCommands)
	}

	nextestRun := junitRun
	nextestRun.tier.Command, nextestRun.tier.Counter = "cargo nextest run {args}", counterNextest
	got, _, reason = farmRunRequest(context.Background(), nextestRun, env, request, farmBuildStep{}, treeDir, identity)
	wantNextestCommands := []farmwire.TierCommand{
		{Line: `cargo nextest run --tool-config-file=lym:"$LYM_RESULTS_CONFIG_FILE" --profile=lym-gate '-k' 'a b'`, Dir: "/farm/tree/sub"},
	}
	wantNextestConfig := &farmwire.ResultsConfig{Name: "nextest-tool.toml", Text: "[profile.lym-gate.junit]\npath = '{junit_file}'\n"}
	if reason != "" || !reflect.DeepEqual(got.Commands, wantNextestCommands) || got.ResultsFormat != resultsJUnit ||
		!reflect.DeepEqual(got.ResultsConfig, wantNextestConfig) {
		t.Errorf("farmRunRequest(nextest tier) = commands %+v, results format %q, results config %+v, reason %q; want %+v, results format junit, %+v and no reason",
			got.Commands, got.ResultsFormat, got.ResultsConfig, reason, wantNextestCommands, wantNextestConfig)
	}

	run.invocations = []invocation{{dir: other}}
	got, _, reason = farmRunRequest(context.Background(), run, env, request, farmBuildStep{}, treeDir, identity)
	if !strings.Contains(reason, other) || len(got.Commands) != 0 {
		t.Errorf("farmRunRequest(dir outside the worktree) = %d commands, reason %q; want no command and a reason naming %s", len(got.Commands), reason, other)
	}
}

func TestToolchainCrash(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// compilerFault is the output of a tier whose compiler faulted on a farm machine while it built a test package.
	const compilerFault = "# example.com/m/a [example.com/m/b.test]\n" +
		"unexpected fault address 0x0\n" +
		"fatal error: fault\n" +
		"[signal SIGSEGV: segmentation violation code=0x80 addr=0x0 pc=0x59a15b]\n" +
		"runtime.sigpanic()\n" +
		"cmd/internal/obj.(*writer).StringTable.func1(...)\n" +
		"cmd/compile/internal/gc.dumpLinkerObj(...)\n"
	// testBinaryFault is the output of a test binary that faulted in the code under test.
	const testBinaryFault = "panic: runtime error: invalid memory address or nil pointer dereference\n" +
		"[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x4a1b2c]\n" +
		"example.com/m/a.Load(...)\n"
	tests := []struct {
		name   string
		result tierResult
		want   string
	}{
		{"a compiler fault with no failing test is a toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte(compilerFault)}, "unexpected fault address"},
		{"a linker's fatal signal is a toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte("fatal error: unexpected signal during runtime execution\ncmd/link/internal/ld.Main(...)\n")},
			"unexpected signal during runtime execution"},
		{"a compiler panic reported at a source position is a toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte("# example.com/m/a\n" +
				"a/sockets.go:49:6: internal compiler error: 'Dial': panic during prove while compiling Dial:\n\nruntime error: index out of range [5] with length 3\n")},
			"internal compiler error: 'Dial': panic"},
		{"a compiler panic with its own stack is a toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte("panic: runtime error: index out of range [5] with length 3\n\n" +
				"goroutine 1 [running]:\ncmd/compile/internal/noder.LoadPackage(...)\n")},
			"panic: "},
		{"a vet tool's fault in go/types is a toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte("# example.com/m/a\nfatal error: fault\n" +
				"[signal SIGSEGV: segmentation violation code=0x80 addr=0x0 pc=0x5d1c2a]\n\ngoroutine 1 [running]:\n" +
				"go/types.(*PkgName).Pkg(...)\ncmd/vendor/golang.org/x/tools/go/analysis/unitchecker.run(...)\n")},
			"fatal error: fault"},
		{"a test binary's fault in go/types under its own analysis module is no toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte("fatal error: fault\n" +
				"[signal SIGSEGV: segmentation violation code=0x80 addr=0x0 pc=0x5d1c2a]\n\ngoroutine 1 [running]:\n" +
				"go/types.(*PkgName).Pkg(...)\ngolang.org/x/tools/go/analysis/unitchecker.run(...)\nFAIL\texample.com/m/a\t0.01s\n")}, ""},
		{"a test binary's own fault is no toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte(testBinaryFault)}, ""},
		{"a compile error that names a toolchain frame but no fault is no toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte("internal compiler error: bad type\ncmd/compile/internal/types2.(*Checker).expr(...)\n")}, ""},
		{"a test binary's fault followed by another package's output quoting a toolchain frame is no toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte(
				"[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x4a1b2c]\nFAIL\texample.com/m/a\t0.01s\n" +
					"cmd/compile/internal/gc.Main(...)\nok  \texample.com/m/b\t0.01s\n")}, ""},
		{"a run with a failing test is no toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1, Failed: 1}, log: []byte(compilerFault)}, ""},
		{"a timed-out run is no toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1, TimedOut: true}, log: []byte(compilerFault)}, ""},
		{"a passing run is no toolchain crash",
			tierResult{log: []byte(compilerFault)}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := toolchainCrash(tt.result); got != tt.want {
				t.Errorf("toolchainCrash() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestSplitMissingDependencies(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	module := farmwire.Dependency{Name: "example.com/m", Version: "v1.0.0"}
	nunit := farmwire.Dependency{Name: "NUnit", Version: "4.3.2", Language: farmwire.Language("dotnet")}
	sdk := farmwire.Dependency{Name: "Microsoft.NET.Test.Sdk", Version: "17.14.1", Language: farmwire.Language("dotnet")}
	python := farmwire.Dependency{Name: "requests", Version: "2.0.0", Language: "python"}

	own, groups := splitMissingDependencies([]farmwire.Dependency{nunit, module, python, sdk})

	if want := []farmwire.Dependency{module}; !reflect.DeepEqual(own, want) {
		t.Errorf("splitMissingDependencies() own = %+v; want %+v", own, want)
	}
	wantGroups := []dependencyGroup{
		{language: farmwire.Language("dotnet"), missing: []farmwire.Dependency{nunit, sdk}},
		{language: "python", missing: []farmwire.Dependency{python}},
	}
	if !reflect.DeepEqual(groups, wantGroups) {
		t.Errorf("splitMissingDependencies() groups = %+v; want %+v", groups, wantGroups)
	}
}

func TestFarmTierRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// A farm that keeps a disk hub in RAM is named with why, and one that keeps the hub where it wants is not.
	for _, storage := range []struct {
		wanted, given farmwire.Storage
		want          string
	}{{"disk", "disk", ""}, {"ram", "ram", ""}, {"disk", "ram", "keeps no files on disk now"}, {"disk", "", "earlier build"}} {
		note := farmStorageNote(storage.wanted, farmwire.LeaseAnswer{Machine: "septim", Storage: storage.given})
		if (note == "") != (storage.want == "") || !strings.Contains(note, storage.want) {
			t.Errorf("farmStorageNote(%q, given %q) = %q; want it to hold %q", storage.wanted, storage.given, note, storage.want)
		}
	}
	pinned := map[string]string{"GOFLAGS": "-p={parallel}", "GOMAXPROCS": "4"}
	tests := []struct {
		name         string
		tierEnv      map[string]string
		tierParallel map[string]map[string]int
		threads      int
		// leased is how many CPUs the lease says its runs may use, 0 for a farm that names none.
		leased       int
		throttled    bool
		wantParallel int
		wantEnv      []string
	}{
		{"TheFarmsThreadsSetParallelAndGOMAXPROCS", pinned, nil, 16, 0, false, 16, []string{"GOFLAGS=-p=16", "GOMAXPROCS=16"}},
		{"TheCPUsOfTheLeaseBeatTheThreadsTheFarmConnectedWith", pinned, nil, 32, 16, false, 16, []string{"GOFLAGS=-p=16", "GOMAXPROCS=16"}},
		{"AnEntryForTheTierOnThisFarmBeatsTheThreads", pinned, map[string]map[string]int{"septim": {"tier1": 6}}, 32, 16, false, 6, []string{"GOFLAGS=-p=6", "GOMAXPROCS=6"}},
		{"AnEntryForAnotherTierLeavesTheThreads", pinned, map[string]map[string]int{"septim": {"tier2": 6}}, 16, 0, false, 16, []string{"GOFLAGS=-p=16", "GOMAXPROCS=16"}},
		{"AnEntryForAnotherFarmLeavesTheThreads", pinned, map[string]map[string]int{"octavia": {"tier1": 6}}, 16, 0, false, 16, []string{"GOFLAGS=-p=16", "GOMAXPROCS=16"}},
		{"AFarmThatNamesNoThreadsKeepsThisMachinesSettings", pinned, nil, 0, 0, false, 4, []string{"GOFLAGS=-p=4", "GOMAXPROCS=4"}},
		{"ATierThatSetsNoGOMAXPROCSIsGivenNone", map[string]string{"GOFLAGS": "-p={parallel}"}, nil, 16, 0, false, 16, []string{"GOFLAGS=-p=16"}},
		{"AThrottleBeatsTheTiersEntry", pinned, map[string]map[string]int{"septim": {"tier1": 6}}, 16, 0, true, 2, []string{"GOFLAGS=-p=2", "GOMAXPROCS=2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := tierRun{number: 1, tier: gateslot.Tier{Parallel: 4, Env: tt.tierEnv}}
			before := renderTierEnv(run.tier)

			threads := farmThreads(farmwire.LeaseAnswer{CPUs: farmwire.CPUs{Allowed: tt.leased, Online: tt.threads}}, tt.threads)
			got := farmTierRun(run, gateslot.FarmConfig{TierParallel: tt.tierParallel}, "septim", threads, tt.throttled)

			if env := renderTierEnv(got.tier); got.tier.Parallel != tt.wantParallel || !slices.Equal(env, tt.wantEnv) {
				t.Errorf("farmTierRun() = parallel %d, env %q; want parallel %d, env %q", got.tier.Parallel, env, tt.wantParallel, tt.wantEnv)
			}
			if after := renderTierEnv(run.tier); !slices.Equal(after, before) {
				t.Errorf("run's own env after farmTierRun() = %q; want %q, unchanged", after, before)
			}
		})
	}
}
