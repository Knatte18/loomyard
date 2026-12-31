// farmattempt_integration_linux_test.go covers the result a farm attempt makes of what a real farm sends back,
// and the data an attempt sends under its lease.
// The rows of runAttemptRows run in turn on one live farm, with short timing periods instead of production durations.

package gatecli

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
)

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
	// The restores of the two projects used a packages folder each, and dotnet prints a third.
	// The printed folder holds another copy of a package that the first project's restore read from its own.
	solution, unlockedPackages, lockedPackages := t.TempDir(), t.TempDir(), t.TempDir()
	for path, content := range map[string]string{
		filepath.Join(modules, "cache", "download", moduleFile):              "{}",
		filepath.Join(packages, packageMarker):                               "{}",
		filepath.Join(packages, "fixture.top/1.0.0/.nupkg.metadata"):         "{}",
		filepath.Join(packages, "fixture.top/1.0.0/printed.txt"):             "",
		filepath.Join(unlockedPackages, "fixture.top/1.0.0/.nupkg.metadata"): "{}",
		filepath.Join(unlockedPackages, "fixture.top/1.0.0/fixture.top.nuspec"): `<package><metadata><dependencies>` +
			`<dependency id="Fixture.Deep" version="1.0.0" /></dependencies></metadata></package>`,
		filepath.Join(unlockedPackages, "fixture.deep/1.0.0/.nupkg.metadata"): "{}",
		filepath.Join(lockedPackages, "fixture.locked/1.0.0/.nupkg.metadata"): "{}",
		filepath.Join(solution, "Unlocked/obj/project.assets.json"): `{"libraries":{"Fixture.Top/1.0.0":{"type":"package"}},` +
			`"project":{"restore":{"packagesPath":"` + unlockedPackages + `"}}}`,
		filepath.Join(solution, "Locked/packages.lock.json"): `{"version":1,"dependencies":{"net8.0":{` +
			`"Fixture.Locked":{"type":"Direct","resolved":"1.0.0"}}}}`,
		filepath.Join(solution, "Locked/obj/project.assets.json"): `{"project":{"restore":{"packagesPath":"` + lockedPackages + `"}}}`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// The fake dotnet stands in for the real one, which an archive asks only for its global packages folder.
	script := filepath.Join(programs, "script")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'global-packages: "+packages+"'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dotnet := filepath.Join(programs, "dotnet")
	lymbin.CopyExecutable(t, script, dotnet)
	tree := sourcedTree{sources: map[farmwire.Language]farmcaller.DependencySource{
		"":       {Language: farmwire.LanguageGo, Languages: gateslot.FarmFacts(langtable.Shipped()), Dir: programs, Env: append(os.Environ(), "GOMODCACHE="+modules)},
		"dotnet": {Language: "dotnet", Languages: gateslot.FarmFacts(langtable.Shipped()), Program: dotnet, Dir: solution},
	}}
	// The extra language's dependency is named first, so only the attempt's own ordering puts the run's stream ahead.
	lease := &keepingLease{answer: farmwire.LeaseAnswer{Tree: "/farm/tree", MissingDependencies: []farmwire.Dependency{
		{Name: "fixture.words", Version: "1.0.0", Language: farmwire.Language("dotnet")},
		{Name: "Fixture.Top", Version: "1.0.0", Language: farmwire.Language("dotnet")},
		{Name: "Fixture.Deep", Version: "1.0.0", Language: farmwire.Language("dotnet")},
		{Name: "Fixture.Locked", Version: "1.0.0", Language: farmwire.Language("dotnet")},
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
	wantPackages := []string{
		packageMarker,
		"fixture.top/1.0.0/fixture.top.nuspec", "fixture.top/1.0.0/.nupkg.metadata",
		"fixture.deep/1.0.0/.nupkg.metadata",
		"fixture.locked/1.0.0/.nupkg.metadata",
	}
	if names := tarNames(t, sent[own:own+extras[0].Bytes]); !slices.Equal(names, wantPackages) {
		t.Errorf("the second stream holds %q; want %q", names, wantPackages)
	}
	if rest := string(sent[own+extras[0].Bytes:]); rest != "tree" {
		t.Errorf("the data after the streams = %q; want the tree", rest)
	}
}

// hookedTree is a `worktreeTree` that calls `after`, when it is set, after each successful write.
type hookedTree struct {
	worktreeTree
	after func()
}

// Write implements farmTree.
func (h hookedTree) Write(w io.Writer, delta treeDelta) (sentFiles, error) {
	files, err := h.worktreeTree.Write(w, delta)
	if err != nil {
		return nil, err
	}
	if h.after != nil {
		h.after()
	}
	return files, nil
}

// attemptCase is what one farm attempt runs with.
type attemptCase struct {
	rig     *farmRig
	run     tierRun
	request testRequest
	env     []string
	tree    hookedTree
	// build is the hub's build the attempt runs first; its zero value runs no build.
	build farmBuildStep
	// ctx is the call's context, and cancel cancels the call.
	ctx    context.Context
	cancel context.CancelFunc
}

// attempt runs the case's tier once on the farm under a lease of its own, which it releases once the attempt ends.
func (c *attemptCase) attempt(t *testing.T, out io.Writer) tierResult {
	t.Helper()
	lease, err := farmlisten.RequestFarmLease(c.ctx, c.rig.paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: tierName(c.run.number)})
	if err != nil {
		t.Fatalf("RequestFarmLease() error = %v", err)
	}
	defer func() { _ = lease.Release() }()
	return runFarmAttempt(c.ctx, out, c.run, c.env, c.request, c.build, lease, c.tree)
}

// command sets the tier's command to the shell piece, whose run ignores the targets.
func (c *attemptCase) command(piece string) {
	c.run.tier.Command = piece + "; : {targets}"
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
				c.run.tier.Counter, c.run.tier.Results = counterPytest, resultsJUnit
				c.command(`cp passed.xml "$LYM_JUNIT_FILE"`)
			},
			check: func(t *testing.T, _ *attemptCase, got tierResult, _ string) {
				record := got.record
				if record.Outcome != "passed" || record.ExitCode != 0 || record.Discovered != 3 || record.Passed != 2 || record.Skipped != 1 {
					t.Errorf("record = %+v; want a pass of 3 tests, 2 passed and 1 skipped, as the recording counts locally", record)
				}
				if cpus := record.FarmCPUs; cpus.Allowed < 1 || cpus.Online < cpus.Allowed {
					t.Errorf("FarmCPUs = %+v; want the CPUs the farm's server read, at most those online", cpus)
				}
			},
		},
		{
			// The command stands in for vitest, so the row needs no Node.
			name: "a vitest tier's JUnit file comes back over the request's results format and counts as a local one",
			prepare: func(t *testing.T, c *attemptCase) {
				recording, err := os.ReadFile(filepath.Join("testdata", "junit", "vitest-failed.xml"))
				if err != nil {
					t.Fatal(err)
				}
				c.rig.write(t, "vitest-failed.xml", string(recording))
				t.Cleanup(func() {
					if err := os.Remove(filepath.Join(c.rig.prime, "vitest-failed.xml")); err != nil {
						t.Error(err)
					}
				})
				c.run.tier.Counter, c.run.tier.Results = counterVitest, resultsJUnit
				c.command(`for a in {args}; do case "$a" in --outputFile.junit=*) cp vitest-failed.xml "${a#--outputFile.junit=}";; esac; done; exit 1`)
			},
			check: func(t *testing.T, _ *attemptCase, got tierResult, _ string) {
				record := got.record
				if record.Outcome != "failed" || record.ExitCode != 1 || record.Discovered != 2 || record.Passed != 1 || record.Failed != 1 ||
					len(record.Failures) != 1 || record.Failures[0].Test != "src/failing.test.ts.halves > breaks" {
					t.Errorf("record = %+v; want a failure of 2 tests, 1 passed and src/failing.test.ts.halves > breaks failed, as the recording counts locally", record)
				}
			},
		},
		{
			name: "a pytest tier that writes no JUnit file is no verdict",
			prepare: func(_ *testing.T, c *attemptCase) {
				c.run.tier.Counter, c.run.tier.Results = counterPytest, resultsJUnit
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
			name:    "a tree that cannot be written falls back with no record",
			prepare: func(t *testing.T, c *attemptCase) { c.rig.makeUnreadable(t) },
			check:   fallback("send the worktree to the farm"),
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
			name: "a file the run rewrites in the tree comes back to the worktree",
			prepare: func(t *testing.T, c *attemptCase) {
				c.rig.write(t, "golden.txt", "old\n")
				t.Cleanup(func() {
					if err := os.Remove(filepath.Join(c.rig.prime, "golden.txt")); err != nil {
						t.Error(err)
					}
				})
				c.command("echo regenerated > golden.txt")
			},
			check: func(t *testing.T, c *attemptCase, got tierResult, stderr string) {
				content, err := os.ReadFile(filepath.Join(c.rig.prime, "golden.txt"))
				if err != nil || string(content) != "regenerated\n" || got.record.Outcome != "passed" {
					t.Errorf("golden.txt = %q, %v, record %+v; want the farm's rewrite in a passing run", content, err, got.record)
				}
				if !strings.Contains(stderr, `copied back to the worktree: "golden.txt"`) {
					t.Errorf("stderr %q; want the line naming the file copied back", stderr)
				}
			},
		},
		{
			name: "a file edited after the tree was sent keeps the edit and fails a passing run",
			prepare: func(t *testing.T, c *attemptCase) {
				for _, name := range []string{"tracked.txt", "rewritten.txt"} {
					gitkit.CommitFile(t, c.rig.prime, name, "old\n", "add "+name)
				}
				c.rig.write(t, "golden.txt", "old\n")
				t.Cleanup(func() {
					if err := os.Remove(filepath.Join(c.rig.prime, "golden.txt")); err != nil {
						t.Error(err)
					}
				})
				c.tree.after = func() {
					for _, name := range []string{"golden.txt", "tracked.txt"} {
						if err := os.WriteFile(filepath.Join(c.rig.prime, name), []byte("mine\n"), 0o644); err != nil {
							t.Error(err)
						}
					}
				}
				c.command("for f in golden.txt tracked.txt rewritten.txt; do echo farm > $f; done")
			},
			check: func(t *testing.T, c *attemptCase, got tierResult, stderr string) {
				for name, want := range map[string]string{"golden.txt": "mine\n", "tracked.txt": "mine\n", "rewritten.txt": "farm\n"} {
					if content, err := os.ReadFile(filepath.Join(c.rig.prime, name)); err != nil || string(content) != want {
						t.Errorf("%s = %q, %v; want %q", name, content, err, want)
					}
				}
				named := slices.ContainsFunc(got.causes, func(cause string) bool {
					return strings.Contains(cause, `not copied back: "golden.txt", "tracked.txt"; way forward: re-run the same command`)
				})
				if !named || got.record.ExitCode != 1 || got.record.Outcome != "failed" {
					t.Errorf("causes %q, exit %d, %q; want a failed run naming the two edited files; stderr:\n%s",
						got.causes, got.record.ExitCode, got.record.Outcome, stderr)
				}
			},
		},
		{
			name: "a run from a kept build keeps an edit made since the build's tree was sent",
			prepare: func(t *testing.T, c *attemptCase) {
				for _, name := range []string{"golden.txt", "report.txt"} {
					c.rig.write(t, name, "old\n")
					t.Cleanup(func() {
						if err := os.Remove(filepath.Join(c.rig.prime, name)); err != nil {
							t.Error(err)
						}
					})
				}
				c.request.farmSendings = &farmSendings{}
				c.build = farmBuildStep{step: gateslot.BuildStep{Command: "true", TimeoutMin: 1}, key: "edited-call"}
				c.command("echo first > report.txt")
				if first := c.attempt(t, io.Discard); first.record.Outcome != "passed" {
					t.Fatalf("first run = %+v; want a pass", first.record)
				}
				c.rig.write(t, "golden.txt", "mine\n")
				c.command("echo second > report.txt; echo farm > golden.txt")
			},
			check: func(t *testing.T, c *attemptCase, got tierResult, _ string) {
				if !strings.Contains(string(got.log), "tier6 on the farm reused the build") {
					t.Errorf("log %q; want a run from the kept build", got.log)
				}
				// The first run's report is a farm run's own, so the second run's replaces it.
				for name, want := range map[string]string{"golden.txt": "mine\n", "report.txt": "second\n"} {
					if content, err := os.ReadFile(filepath.Join(c.rig.prime, name)); err != nil || string(content) != want {
						t.Errorf("%s = %q, %v; want %q", name, content, err, want)
					}
				}
			},
		},
		{
			name: "a stray file fails a passing run and comes back to the worktree",
			prepare: func(t *testing.T, c *attemptCase) {
				t.Cleanup(func() {
					if err := os.Remove(filepath.Join(c.rig.prime, "left.txt")); err != nil && !errors.Is(err, os.ErrNotExist) {
						t.Error(err)
					}
				})
				c.command(": > left.txt")
			},
			check: func(t *testing.T, c *attemptCase, got tierResult, stderr string) {
				line := got.strayLine
				if got.record.ExitCode != 1 || got.record.Outcome != "failed" || !strings.Contains(line, `"left.txt"`) {
					t.Fatalf("result = exit %d, %q, stray %q; want a failed run with the stray line", got.record.ExitCode, got.record.Outcome, line)
				}
				if _, err := os.Stat(filepath.Join(c.rig.prime, "left.txt")); err != nil {
					t.Errorf("stat of the stray file in the worktree = %v; want it copied back, as a run on this machine leaves it", err)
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
			name:    "no result is no verdict",
			prepare: func(_ *testing.T, c *attemptCase) { c.command(c.rig.onFarm("kill -9 $PPID")) },
			check:   noVerdict("ended with no result"),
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
