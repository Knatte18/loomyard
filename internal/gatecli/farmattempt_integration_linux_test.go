// farmattempt_integration_linux_test.go covers the result a farm attempt makes of what a real farm sends back,
// and the data an attempt sends under its lease.
// Each result row has a command or a file in the worktree that provokes its outcome on a real listener and farm server.
// The rows run in turn on the one live farm the shared farm flows start.
// The attempts sample and wait out a command's pipes at short periods, so no row waits a production duration.

package gatecli

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// sourcedTree is a farm tree whose dependency streams come from a source per language, and whose worktree is one word.
type sourcedTree struct {
	// sources holds the source of each language, the run's own under the empty language.
	sources map[farmwire.Language]farmlisten.DependencySource
}

// Identity implements farmTree.
func (sourcedTree) Identity() (buildvcs.Identity, error) { return buildvcs.Identity{}, nil }

// Excludes implements farmTree.
func (sourcedTree) Excludes() (info, global []string, err error) { return nil, nil, nil }

// Delta implements farmTree.
func (sourcedTree) Delta([]string) (treeDelta, error) { return treeDelta{}, nil }

// Write implements farmTree.
func (sourcedTree) Write(w io.Writer, _ treeDelta) error {
	_, err := io.WriteString(w, "tree")
	return err
}

// Dependencies implements farmTree.
func (s sourcedTree) Dependencies(ctx context.Context, language farmwire.Language, missing []farmwire.Dependency) (*farmlisten.DependencyArchive, error) {
	return s.sources[language].Archive(ctx, missing)
}

// Toolchain implements farmTree.
func (sourcedTree) Toolchain(context.Context) (farmwire.Toolchain, error) {
	return farmwire.Toolchain{Language: farmwire.LanguageGo}, nil
}

// keepingLease is a lease of a farm that keeps the request and the data of its run, which ends with no result.
type keepingLease struct {
	answer  farmwire.LeaseAnswer
	request farmwire.RunRequest
	sent    bytes.Buffer
}

// Run implements farmLease.
func (l *keepingLease) Run(_ context.Context, request farmwire.RunRequest, tree func(io.Writer) error, _ io.Writer) (farmwire.RunResult, bool, error) {
	l.request = request
	return farmwire.RunResult{}, false, tree(&l.sent)
}

// Answer implements farmLease.
func (l *keepingLease) Answer() farmwire.LeaseAnswer { return l.answer }

// Release implements farmLease.
func (*keepingLease) Release() error { return nil }

// tarNames returns the entry names of the tar stream.
func tarNames(t *testing.T, stream []byte) []string {
	t.Helper()
	var names []string
	reader := tar.NewReader(bytes.NewReader(stream))
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return names
		}
		if err != nil {
			t.Fatalf("read the tar stream: %v", err)
		}
		names = append(names, header.Name)
	}
}

func TestRunFarmAttemptSendsTheDependencyStreamsAheadOfTheTree(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	const (
		moduleFile    = "example.com/m/@v/v1.0.0.mod"
		packageMarker = "fixture.words/1.0.0/.nupkg.metadata"
	)
	modules, packages, programs := t.TempDir(), t.TempDir(), t.TempDir()
	for _, path := range []string{filepath.Join(modules, "cache", "download", moduleFile), filepath.Join(packages, packageMarker)} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// The dotnet source's program answers the one question an archive asks it, where the global packages folder is.
	script := filepath.Join(programs, "script")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'global-packages: "+packages+"'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dotnet := filepath.Join(programs, "dotnet")
	lymbin.CopyExecutable(t, script, dotnet)
	tree := sourcedTree{sources: map[farmwire.Language]farmlisten.DependencySource{
		"":       {Language: farmwire.LanguageGo, Languages: langtable.Shipped(), Dir: programs, Env: append(os.Environ(), "GOMODCACHE="+modules)},
		"dotnet": {Language: "dotnet", Languages: langtable.Shipped(), Program: dotnet, Dir: programs},
	}}
	// The extra language's dependency is named first, so only the attempt's own ordering puts the run's stream ahead.
	lease := &keepingLease{answer: farmwire.LeaseAnswer{Tree: "/farm/tree", MissingDependencies: []farmwire.Dependency{
		{Name: "fixture.words", Version: "1.0.0", Language: farmwire.Language("dotnet")},
		{Name: "example.com/m", Version: "v1.0.0", MetadataOnly: true},
	}}}
	var out, stderr bytes.Buffer
	run := tierRun{
		number:      6,
		tier:        gateslot.Tier{Command: "true; : {targets}", TimeoutMin: 1, Counter: counterGoJSON},
		invocations: []invocation{{targets: []string{"./pkg"}}},
	}
	request := testRequest{
		root: programs, stderr: &stderr, goBinary: defaultGoBinary,
		timeoutUnit: time.Minute, farmGrace: time.Minute, farmSetup: time.Minute,
	}
	ctx, cancel := context.WithTimeout(context.Background(), farmCallBound)
	defer cancel()

	got := runFarmAttempt(ctx, &out, run, os.Environ(), request, farmBuildStep{}, lease, tree)

	own, extras := lease.request.DependencyBytes, lease.request.ExtraDependencies
	if len(extras) != 1 || extras[0].Language != farmwire.Language("dotnet") || int64(lease.sent.Len()) < own+extras[0].Bytes {
		t.Fatalf("request names %d bytes and %+v of %d sent; result %+v; want one dotnet stream within the data", own, extras, lease.sent.Len(), got)
	}
	sent := lease.sent.Bytes()
	if names := tarNames(t, sent[:own]); !slices.Equal(names, []string{moduleFile}) {
		t.Errorf("the first stream holds %q; want %q", names, moduleFile)
	}
	if names := tarNames(t, sent[own:own+extras[0].Bytes]); !slices.Equal(names, []string{packageMarker}) {
		t.Errorf("the second stream holds %q; want %q", names, packageMarker)
	}
	if rest := string(sent[own+extras[0].Bytes:]); rest != "tree" {
		t.Errorf("the data after the streams = %q; want the tree", rest)
	}
}

// onFarm returns a shell piece that runs then on the farm alone, whose runs lie under the rig's test root.
func (r *farmRig) onFarm(then string) string {
	return fmt.Sprintf(`case "$PWD" in %s/*) %s ;; esac`, r.testRoot, then)
}

// shrinkRAMRootSource is a program that leaves the RAM root named by its first argument short of free space for a while.
const shrinkRAMRootSource = `package main

import (
	"os"
	"strconv"
	"syscall"
	"time"
)

func main() {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(os.Args[1], &stat); err != nil {
		panic(err)
	}
	resize := func(size string) {
		if err := syscall.Mount("tmpfs", os.Args[1], "tmpfs", syscall.MS_REMOUNT, "size="+size); err != nil {
			panic(err)
		}
	}
	// 64 MB stay free, under the 256 MB the farm flags a run at.
	resize(strconv.FormatUint((stat.Blocks-stat.Bfree)*uint64(stat.Bsize)+64<<20, 10))
	// The farm reads the free space once a second.
	time.Sleep(3 * time.Second)
	resize("16g")
}
`

// shrinkRAMRoot returns a shell piece that holds a run on the farm while the test shrinks the farm's RAM root.
// The RAM root is short of free space for a while.
// The test remounts it from the server's own user and mount namespaces, which hold the capabilities the remount needs.
func (r *farmRig) shrinkRAMRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	if err := os.WriteFile(source, []byte(shrinkRAMRootSource), 0o644); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "shrink")
	if out, err := exec.Command("go", "build", "-o", program, source).CombinedOutput(); err != nil {
		t.Fatalf("build the shrink program: %v\n%s", err, out)
	}
	reached, resume := filepath.Join(dir, "reached"), filepath.Join(dir, "resume")
	stop, done := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		<-done
	})
	pid := strconv.Itoa(r.server.Process.Pid)
	go func() {
		defer close(done)
		// The run is released whatever happens here.
		defer func() {
			if err := os.WriteFile(resume, nil, 0o644); err != nil {
				t.Errorf("write the resume marker: %v", err)
			}
		}()
		for {
			if _, err := os.Stat(reached); err == nil {
				break
			}
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
		out, err := exec.Command("nsenter", "--target", pid, "--user", "--mount", "--preserve-credentials", "--keep-caps",
			program, r.ramRoot).CombinedOutput()
		if err != nil {
			t.Errorf("shrink the RAM root from the server's namespaces: %v\n%s", err, out)
		}
	}()
	return r.onFarm(fmt.Sprintf(": > '%s'; until [ -e '%s' ]; do sleep 0.1; done", reached, resume))
}

// makeUnreadable writes a file into the worktree that nothing can read, so the worktree cannot be sent.
func (r *farmRig) makeUnreadable(t *testing.T) {
	t.Helper()
	r.write(t, "unreadable.txt", "secret\n")
	path := filepath.Join(r.prime, "unreadable.txt")
	t.Cleanup(func() {
		if err := os.Remove(path); err != nil {
			t.Error(err)
		}
	})
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
}

// hookedTree is the worktree's tree with a call after it is written.
// It passes every call to the real tree.
type hookedTree struct {
	worktreeTree
	after func()
}

// Write implements farmTree.
func (h hookedTree) Write(w io.Writer, delta treeDelta) error {
	if err := h.worktreeTree.Write(w, delta); err != nil {
		return err
	}
	if h.after != nil {
		h.after()
	}
	return nil
}

// attemptCase is what one farm attempt runs with.
type attemptCase struct {
	rig     *farmRig
	run     tierRun
	request testRequest
	env     []string
	tree    hookedTree
	// build is the hub's build the attempt runs first; the zero farmBuildStep runs none.
	build farmBuildStep
	// ctx is the call's context, and cancel cancels the call.
	ctx    context.Context
	cancel context.CancelFunc
}

// attempt runs the case's tier once on the farm under a lease of its own, which it releases once the attempt ends.
func (c *attemptCase) attempt(t *testing.T, out io.Writer) tierResult {
	t.Helper()
	lease, err := gateslot.RequestFarmLease(c.ctx, c.rig.paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: tierName(c.run.number)})
	if err != nil {
		t.Fatalf("RequestFarmLease() error = %v", err)
	}
	defer func() { _ = lease.Release() }()
	return runFarmAttempt(c.ctx, out, c.run, c.env, c.request, c.build, lease, c.tree)
}

// command replaces the tier's command with the shell piece, which the targets follow as no words of it.
func (c *attemptCase) command(piece string) {
	c.run.tier.Command = piece + "; : {targets}"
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

// runAttemptRows runs a farm attempt for each row on the rig's live farm and checks the result it makes.
func runAttemptRows(t *testing.T, rig *farmRig) {
	t.Helper()
	noVerdict := func(cause string) func(*testing.T, *attemptCase, tierResult, string) {
		return func(t *testing.T, c *attemptCase, got tierResult, stderr string) {
			checkNoVerdict(t, got, stderr, c.rig.machine, cause)
		}
	}
	fallback := func(cause string) func(*testing.T, *attemptCase, tierResult, string) {
		return func(t *testing.T, _ *attemptCase, got tierResult, _ string) { checkFallback(t, got, cause) }
	}
	tests := []struct {
		name    string
		prepare func(t *testing.T, c *attemptCase)
		check   func(t *testing.T, c *attemptCase, got tierResult, stderr string)
	}{
		{
			name: "a pytest tier's JUnit file comes back and counts as a local one",
			prepare: func(t *testing.T, c *attemptCase) {
				recording, err := os.ReadFile(filepath.Join("testdata", "junit", "passed.xml"))
				if err != nil {
					t.Fatal(err)
				}
				c.rig.write(t, "passed.xml", string(recording))
				t.Cleanup(func() {
					if err := os.Remove(filepath.Join(c.rig.prime, "passed.xml")); err != nil {
						t.Error(err)
					}
				})
				c.run.tier.Counter, c.run.tier.Results = gateslot.CounterPytest, gateslot.ResultsJUnit
				c.command(`cp passed.xml "$LYM_JUNIT_FILE"`)
			},
			check: func(t *testing.T, _ *attemptCase, got tierResult, _ string) {
				record := got.record
				if record.Outcome != "passed" || record.ExitCode != 0 || record.Discovered != 3 || record.Passed != 2 || record.Skipped != 1 {
					t.Errorf("record = %+v; want a pass of 3 tests, 2 passed and 1 skipped, as the recording counts locally", record)
				}
			},
		},
		{
			name: "a pytest tier that writes no JUnit file is no verdict",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.run.tier.Counter, c.run.tier.Results = gateslot.CounterPytest, gateslot.ResultsJUnit
				c.command("true")
			},
			check: noVerdict("no JUnit XML file of at most 32 MiB"),
		},
		{
			name: "a memory guard kill is printed and marks the result",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.command(`cp /bin/sh "$TMPDIR/m.test"; "$TMPDIR/m.test" -c 'sleep 60; true'`)
				c.request.memoryGuarding, c.request.memoryQuit = true, 1
			},
			check: func(t *testing.T, _ *attemptCase, got tierResult, stderr string) {
				if !got.memoryStopped || got.slicePressure || !strings.Contains(stderr, "killed the test binary m.test") {
					t.Errorf("memoryStopped = %v, slicePressure %v, stderr %q; want a memory-stopped run with the kill's line", got.memoryStopped, got.slicePressure, stderr)
				}
			},
		},
		{
			name: "a call cancelled mid-run is no verdict",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.command("sleep 600")
				c.tree.after = func() { c.cancel() }
			},
			check: noVerdict("the call was cancelled"),
		},
		{
			name: "a run request over the frame cap falls back with no record",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.env = append(c.env, "BIG="+strings.Repeat("x", farmwire.MaxFrameBytes))
			},
			check: fallback("over the farm's cap"),
		},
		{
			name:    "a tree that cannot be written falls back with no record",
			prepare: func(t *testing.T, c *attemptCase) { c.rig.makeUnreadable(t) },
			check:   fallback("send the worktree to the farm"),
		},
		{
			name: "a tier env that overrides the session's and sets -trimpath is named",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.run.tier.Env = map[string]string{"GOFLAGS": "-trimpath"}
				c.request.sessionEnv = []string{"GOFLAGS=-v"}
			},
			check: func(t *testing.T, _ *attemptCase, got tierResult, stderr string) {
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
			name: "a later run of the call's build starts from the tree the first one kept",
			prepare: func(t *testing.T, c *attemptCase) {
				// The build writes into an ignored directory, as a .NET build writes bin and obj.
				c.rig.write(t, "built/.gitignore", "*\n!.gitignore\n")
				t.Cleanup(func() {
					if err := os.RemoveAll(filepath.Join(c.rig.prime, "built")); err != nil {
						t.Error(err)
					}
				})
				// A build that fails keeps nothing, so the next run of its key builds.
				c.build = farmBuildStep{step: gateslot.BuildStep{Command: ": > built/output; exit 1", TimeoutMin: 1}, key: "failed-call"}
				if failed := c.attempt(t, io.Discard); failed.record.Outcome != "failed" {
					t.Fatalf("run of a failing build = %+v; want a failed run", failed.record)
				}
				c.build.step.Command = "echo the build ran"
				var rebuilt bytes.Buffer
				if next := c.attempt(t, &rebuilt); next.record.Outcome != "passed" || !strings.Contains(rebuilt.String(), "the build ran") {
					t.Fatalf("run after a failed build = %+v, output %q; want a pass that ran the build", next.record, rebuilt.String())
				}
				c.build = farmBuildStep{step: gateslot.BuildStep{Command: "echo the build ran; : > built/output", TimeoutMin: 1}, key: "kept-call"}
				c.command("test -f built/output || exit 1")
				var out bytes.Buffer
				if first := c.attempt(t, &out); first.record.Outcome != "passed" || !strings.Contains(out.String(), "the build ran") {
					t.Fatalf("first run = %+v, output %q; want a pass that ran the build", first.record, out.String())
				}
			},
			check: func(t *testing.T, _ *attemptCase, got tierResult, _ string) {
				log := string(got.log)
				if got.record.Outcome != "passed" || strings.Contains(log, "the build ran") || !strings.Contains(log, "tier6 on the farm reused the build") ||
					strings.Contains(got.record.Command, "the build ran") {
					t.Errorf("second run = %+v, log %q; want a pass that ran no build and names the reuse", got.record, log)
				}
			},
		},
		{
			name:    "a stray file fails a passing run",
			prepare: func(_ *testing.T, c *attemptCase) { c.command(": > left.txt") },
			check: func(t *testing.T, _ *attemptCase, got tierResult, stderr string) {
				line := got.strayLine
				if got.record.ExitCode != 1 || got.record.Outcome != "failed" || !strings.Contains(line, `"left.txt"`) {
					t.Fatalf("result = exit %d, %q, stray %q; want a failed run with the stray line", got.record.ExitCode, got.record.Outcome, line)
				}
				if !strings.Contains(stderr, line) || !strings.Contains(string(got.log), line) || !slices.Contains(got.causes, line) {
					t.Errorf("stderr %q, causes %q; want the stray line in stderr, log and causes", stderr, got.causes)
				}
			},
		},
		{
			name: "the farm's timeout flag gives the tier timeout line",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.command("sleep 600")
				c.request.timeoutUnit, c.request.farmGrace = time.Second, time.Second
			},
			check: func(t *testing.T, _ *attemptCase, got tierResult, stderr string) {
				if line := gateslot.TierTimeoutLine("tier6", time.Second); !got.record.TimedOut || !strings.Contains(stderr, line) {
					t.Errorf("TimedOut = %v, stderr %q; want true and %q", got.record.TimedOut, stderr, line)
				}
			},
		},
		{
			name:    "a 134 exit with no failing test reads as a runner crash",
			prepare: func(_ *testing.T, c *attemptCase) { c.command("exit 134") },
			check: func(t *testing.T, _ *attemptCase, got tierResult, _ string) {
				if crash := runnerCrash(got); crash != "SIGABRT" {
					t.Errorf("runnerCrash() = %q; want SIGABRT", crash)
				}
			},
		},
		{
			name:    "no result is no verdict",
			prepare: func(_ *testing.T, c *attemptCase) { c.command(c.rig.onFarm("kill -9 $PPID")) },
			check:   noVerdict("ended with no result"),
		},
		{
			name: "a Go toolchain crash is no verdict and names the machine",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.command(`printf '%s\n' '{"Action":"pass","Package":"example.com/m/a","Test":"TestA"}'; ` +
					`printf 'unexpected fault address 0x0\nfatal error: fault\ncmd/compile/internal/gc.dumpLinkerObj(...)\n'; exit 1`)
			},
			check: func(t *testing.T, c *attemptCase, got tierResult, stderr string) {
				checkNoVerdict(t, got, stderr, c.rig.machine, "a Go toolchain program crashed")
				record := got.record
				if !record.ToolchainCrash || record.Discovered != 0 || record.Passed != 0 || record.Skipped != 0 || record.Launches != nil {
					t.Errorf("record = %+v; want a toolchain crash with no test count and no launches", record)
				}
			},
		},
		{
			name:    "a farm refusal is no verdict",
			prepare: func(_ *testing.T, c *attemptCase) { c.run.invocations[0].dir = "absent" },
			check:   noVerdict("could not start the shell"),
		},
		{
			name: "a run past the caller's deadline is no verdict",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.command("sleep 600")
				c.request.timeoutUnit, c.request.farmGrace, c.request.farmSetup = 5*time.Millisecond, 5*time.Millisecond, 5*time.Millisecond
			},
			check: noVerdict("sent no result within"),
		},
	}
	for _, tt := range tests {
		// The rows are not parallel: they share one farm and its worktree.
		t.Run(tt.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			ctx, cancel := context.WithTimeout(context.Background(), farmCallBound)
			defer cancel()
			ctx, cancelCall := context.WithCancel(ctx)
			defer cancelCall()
			c := &attemptCase{
				rig: rig,
				run: tierRun{
					number:      6,
					tier:        gateslot.Tier{TimeoutMin: 1, Counter: counterGoJSON},
					invocations: []invocation{{targets: []string{"./pkg"}}},
				},
				request: testRequest{
					root: rig.prime, stderr: &stderr, goBinary: defaultGoBinary,
					timeoutUnit: time.Minute, farmGrace: time.Minute, farmSetup: time.Minute,
					samplePeriod: 50 * time.Millisecond, pipeWaitDelay: 200 * time.Millisecond,
				},
				env:    os.Environ(),
				tree:   hookedTree{worktreeTree: worktreeTree{root: rig.prime, language: farmwire.LanguageGo, languages: langtable.Shipped()}},
				ctx:    ctx,
				cancel: cancelCall,
			}
			c.command("true")
			tt.prepare(t, c)

			got := c.attempt(t, &out)

			tt.check(t, c, got, stderr.String())
		})
	}
}
