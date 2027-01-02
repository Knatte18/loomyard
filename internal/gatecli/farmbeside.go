// farmbeside.go runs, on this machine and beside a farm attempt, the tests that farm is expected to skip.
// The expected tests are those the same farm machine skipped in its passing runs of the last day.

package gatecli

import (
	"bytes"
	"context"
	"fmt"
	"go/build"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
)

// besideRun is a run on this machine beside a farm attempt, of the tests the farm is expected to skip.
// It begins at the first `start`, and never after `wait` has been called.
// It is safe for concurrent use.
type besideRun struct {
	// cancel ends the run, and one that waits for its slots.
	cancel context.CancelFunc
	// body runs the tests and reports whether they ran; nil for an attempt that has no such run.
	body func() (tierResult, bool)

	mu sync.Mutex
	// closed keeps a later start from beginning the run.
	closed bool
	// done is closed once the body has returned; nil for a run that has not begun.
	done chan struct{}
	// result and ran are what the body returned, valid once done is closed.
	result tierResult
	ran    bool
	// out and stderr hold what the run printed, so its lines never mix with the farm attempt's.
	out, stderr bytes.Buffer
}

// start begins the run unless it has begun or was waited for, and returns at once.
func (b *besideRun) start() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.done != nil || b.body == nil {
		return
	}
	done := make(chan struct{})
	b.done = done
	go func() {
		defer close(done)
		b.result, b.ran = b.body()
	}()
}

// wait returns the run's result once it has ended, and whether the tests ran.
// A run that never began gives false.
// Once `wait` has been called, `start` never begins the run.
func (b *besideRun) wait() (tierResult, bool) {
	b.mu.Lock()
	b.closed = true
	done := b.done
	b.mu.Unlock()
	if done == nil {
		return tierResult{}, false
	}
	<-done
	return b.result, b.ran
}

// stop ends the run and returns once its processes are gone and its slots released.
func (b *besideRun) stop() {
	b.cancel()
	b.wait()
}

// passOutput writes what the run printed to out and stderr, either of which may be nil.
// Call it only after `wait` has returned.
func (b *besideRun) passOutput(out, stderr io.Writer) {
	for _, printed := range []struct {
		to   io.Writer
		held *bytes.Buffer
	}{{out, &b.out}, {stderr, &b.stderr}} {
		if printed.to == nil {
			continue
		}
		if _, err := printed.held.WriteTo(printed.to); err != nil {
			logger.Warn("gate test: could not pass on the output of the local run beside the farm's", "cause", err)
		}
	}
}

// announcedTree is a farm tree that calls sent each time the worktree has been sent whole.
type announcedTree struct {
	farmTree
	sent func()
}

// Write writes the tree to w for delta, and calls `sent` once the write has succeeded.
func (t announcedTree) Write(w io.Writer, delta treeDelta) (sentFiles, error) {
	files, err := t.farmTree.Write(w, delta)
	if err != nil {
		return nil, err
	}
	t.sent()
	return files, nil
}

// besideFarm returns the run, not yet started, of the tests the farm machine is expected to skip of run.
// The run takes slots of its own, waits for them as long as it must, and changes nothing of e but its record reader.
// It does nothing for an upkeep call, whose farm skips stand, and when the farm's skips of run are not listed.
// Nor does it for a run that needs its tier's build first.
func (e *execution) besideFarm(run tierRun, machine string) *besideRun {
	ctx, cancel := context.WithCancel(e.ctx)
	beside := &besideRun{cancel: cancel}
	_, built := e.buildOutcome(run)
	if upkeepOnFarm(e.request) || !listsFarmSkips(run, e.request.args) || buildsFirst(run) && !built {
		return beside
	}
	request := e.request
	request.phase, request.stderr = nil, &lockedWriter{w: &beside.stderr}
	request.siteNote = "(tests the farm skips)"
	unlock := e.shared.hold()
	builds := maps.Clone(e.builds)
	unlock()
	local := &execution{
		ctx: ctx, out: &beside.out, env: e.env, tentEnv: e.tentEnv, request: request, cfg: e.cfg, location: e.location,
		pool: e.pool, priority: e.priority, builds: builds, executor: e.executor, listUntracked: e.listUntracked,
	}
	beside.body = func() (tierResult, bool) {
		records, err := e.recentRecords()
		if err != nil {
			logger.Warn("gate test: could not read the run records, so no test runs beside the farm's", "dir", e.runLogDir, "cause", err)
			return tierResult{}, false
		}
		return local.runExpectedSkips(run, machine, expectedFarmSkips(records, machine, run.number))
	}
	return beside
}

// runExpectedSkips runs the tests of expected that run still holds in slots of its own.
// machine names the farm machine that is expected to skip them.
// It reports whether the tests ran.
func (e *execution) runExpectedSkips(run tierRun, machine string, expected []toolSkip) (tierResult, bool) {
	modules := runModules(run, e.request.root)
	expected = slices.DeleteFunc(expected, func(skip toolSkip) bool {
		top, _, _ := strings.Cut(skip.test, "/")
		return slices.Contains(run.skip, top) || !runsPackage(run, e.request.root, modules, skip.pkg)
	})
	narrowed, ok := skippedTestsRun(run, e.request.root, expected)
	if !ok {
		return tierResult{}, false
	}
	// An expected test may be gone from its package, and a filter among the call's words lets a package run no test.
	e.request.args = narrowed.args
	line := fmt.Sprintf("gate test: %s runs on this machine, beside the farm run, the tests the farm machine %s skipped before: %s",
		runLabel(run), machine, nameToolSkips(expected))
	printLine(e.request.stderr, line)
	result, cause := e.rerunOnLocalSlots(narrowed)
	if cause != "" {
		logger.Info("gate test: the tests the farm is expected to skip did not run beside it", "tier", runLabel(run), "cause", cause)
		return tierResult{}, false
	}
	result.log = append([]byte(line+"\n"), result.log...)
	return result, true
}

// listsFarmSkips reports whether a farm attempt of run tells which tests the farm skips of the run's whole packages.
// args are the call's own words after `--`.
func listsFarmSkips(run tierRun, args []string) bool {
	return !run.vetStep && counterKindOf(run.tier).selectTests != nil && !slices.ContainsFunc(args, isFilterFlag) &&
		!slices.ContainsFunc(run.args, func(arg string) bool { return testFlagName(arg) == "run" })
}

// farmSkipsOf returns one entry per skip, as a run record keeps them, never nil.
func farmSkipsOf(skips []toolSkip) []gateslot.SkippedTest {
	kept := make([]gateslot.SkippedTest, len(skips))
	for i, skip := range skips {
		kept[i] = gateslot.SkippedTest{Package: skip.pkg, Test: skip.test}
	}
	return kept
}

// expectedFarmSkips returns the tests of tier the farm machine skipped, per package in its newest passing run of it.
// A top-level test that run held back, subtests included, comes from the newest such run that did not hold it back.
// records are in start order, and only those that list their farm skips count.
func expectedFarmSkips(records []gateslot.RunRecord, machine string, tier int) []toolSkip {
	var expected []toolSkip
	// open holds, per package a record named, the top-level tests that every such record so far held back.
	open := map[string][]string{}
	for _, record := range slices.Backward(records) {
		if record.Host != machine || record.Tier != tier || record.ExitCode != 0 || record.Abandoned || record.FarmSkips == nil {
			continue
		}
		var packages []string
		for _, skip := range record.FarmSkips {
			packages = append(packages, skip.Package)
			top, _, _ := strings.Cut(skip.Test, "/")
			if held, named := open[skip.Package]; !named || slices.Contains(held, top) {
				expected = append(expected, toolSkip{pkg: skip.Package, test: skip.Test})
			}
		}
		for _, launch := range record.Launches {
			packages = append(packages, launch.Package)
		}
		slices.Sort(packages)
		for _, pkg := range slices.Compact(packages) {
			held, named := open[pkg]
			if !named {
				held = record.HeldTests
			}
			open[pkg] = slices.DeleteFunc(slices.Clone(held), func(test string) bool { return !slices.Contains(record.HeldTests, test) })
		}
	}
	return expected
}

// runsPackage reports whether run, whose modules are modules, targets the package with import path pkg by directory,
// and the package still holds a test of the run's tier.
// root is the worktree root the invocation directories resolve against.
func runsPackage(run tierRun, root string, modules map[string]string, pkg string) bool {
	dir, moduleDir := packageDir(modules, pkg), filepath.Clean(modules[moduleOf(modules, pkg)])
	if dir == "" {
		return false
	}
	// A package of a module nested in moduleDir is none of the run's, though its import path may open with the module's.
	for inner := dir; inner != moduleDir; inner = filepath.Dir(inner) {
		if impactset.ModulePath(inner) != "" {
			return false
		}
	}
	tagged := build.Default
	tagged.BuildTags = []string{tierName(run.number)}
	if !holdsTierTest(tagged, dir, run.skip) {
		return false
	}
	return slices.ContainsFunc(run.invocations, func(inv invocation) bool {
		invocationDir := filepath.Clean(resolveRunDir(root, inv.dir))
		return invocationDir == moduleDir && slices.ContainsFunc(inv.targets, func(target string) bool {
			return targetHoldsDir(invocationDir, target, dir)
		})
	})
}

// targetHoldsDir reports whether target, a go package argument given in base, names the package directory dir.
// A target that is no directory, with or without a closing `...`, names none.
func targetHoldsDir(base, target, dir string) bool {
	if !isDirectoryTarget(target) {
		return false
	}
	parent, whole := strings.CutSuffix(target, "/...")
	rel, err := filepath.Rel(resolveRunDir(base, parent), dir)
	return err == nil && (rel == "." || whole && filepath.IsLocal(rel))
}
