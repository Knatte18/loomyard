// copies.go runs the concurrent copies of one tier and merges their results.
// It also sizes the slot lease that the copies take from the pool.

package gatecli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
)

// copyLabel names copy number index, counted from 1, of the run labelled run.
func copyLabel(run string, index int) string {
	return fmt.Sprintf("%s copy %d", run, index)
}

// copyLease returns the slot count a call of asked copies of a tier holding tierSlots slots takes of the pool.
// It also returns how many copies run: the asked copies that fit in poolSlots, and at least one.
// A tier with a slot count of 0 needs every slot per copy, so the count is 0 and one copy runs.
func copyLease(asked, tierSlots, poolSlots int) (count, ran int) {
	if tierSlots == 0 {
		return 0, 1
	}
	count = asked * tierSlots
	return count, max(1, min(count, poolSlots)/tierSlots)
}

// copiesClampLine returns the notice for a tier when the pool's slots hold fewer copies than were asked for,
// naming the tier and both copy counts.
func copiesClampLine(asked, ran int, tier string) string {
	return fmt.Sprintf("gate test: --copies asked for %d copies of %s and %d ran, as the pool's slots hold no more", asked, tier, ran)
}

// lockedWriter wraps an io.Writer so that concurrent Write calls run one at a time.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// Write implements io.Writer.
func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// copyMemoryRoom returns the room of one of copies that start at once, as a function of the tier's own memory limit.
// read gives the room for a tier's limit, and nil means the production reading.
// A copy gets an equal share of the room the copies have in common, and never more than the tier's limit.
func copyMemoryRoom(read func(tierLimit int64) int64, copies int) func(tierLimit int64) int64 {
	if read == nil {
		read = gaterun.MemoryRoom
	}
	return func(tierLimit int64) int64 {
		// The tier's limit caps each copy's command by itself, so it is not divided.
		room := read(0)
		if room <= 0 {
			return tierLimit
		}
		share := max(room/int64(copies), 1)
		if tierLimit > 0 {
			return min(share, tierLimit)
		}
		return share
	}
}

// runTierCopies runs request.copiesRun copies of run side by side, each a tier run, and returns the merged result.
// Each copy runs under the tier's own counter, timeout, CPU watchdog and memory guard.
// A tier that asks for a prebuilt `lym` builds it once for all the copies, when a test they run may use it.
// Each copy's stdout is kept in its log only, so the copies never interleave their output.
// Once the copies end, a notice goes to stderr and the log when the prebuilt binary is gone after a failed run.
func runTierCopies(ctx context.Context, run tierRun, env []string, request testRequest) tierResult {
	var bin string
	if len(run.invocations) > 0 && needsPrebuiltLym(run, request) {
		prebuildCtx, cancel := withTimeoutMin(ctx, time.Duration(run.tier.TimeoutMin)*request.timeoutUnit, elapsedSinceNow(), time.After)
		built, cleanup, err := gaterun.PrebuildLym(prebuildCtx, lymBuild(run, request))
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				now := time.Now()
				return tierResult{record: gateslot.RunRecord{Tier: run.number, ScopeForm: run.scopeForm, Start: now, End: now, ExitCode: 1, Outcome: "failed", Uncounted: run.tier.CountsNoTests()}}
			}
			refusal, tentRefused := lymBuildRefusal(run, err)
			return tierResult{refusal: refusal, tentRefused: tentRefused}
		}
		defer cleanup()
		bin = built
		if bin != "" {
			env = append(slices.Clone(env), gateslot.PrebuiltLymEnv+"="+bin)
		}
	}
	run.tier.PrebuiltLym = false

	copyRequest := request
	copyRequest.copiesRun = 0
	copyRequest.memoryRoom = copyMemoryRoom(request.memoryRoom, request.copiesRun)
	if request.stderr != nil {
		copyRequest.stderr = &lockedWriter{w: request.stderr}
	}
	results := make([]tierResult, request.copiesRun)
	var running sync.WaitGroup
	for i := range results {
		running.Add(1)
		go func() {
			defer running.Done()
			results[i] = runTierCommands(ctx, io.Discard, run, env, copyRequest)
		}()
	}
	running.Wait()
	merged := mergeCopies(results)
	if bin != "" && merged.record.ExitCode != 0 {
		if line := gaterun.LostPrebuiltLine(tierName(run.number), bin); line != "" {
			printLine(request.stderr, line)
			merged.log = append(merged.log, line+"\n"...)
			merged.prebuiltLost = true
		}
	}
	return merged
}

// mergeCopies folds the results of the copies of one tier run into the tier run's result.
// The merged record sums the copies' counts, joins their launches, and takes the first failing exit code.
// The merged result takes that copy's runtime crash too.
// It lists every copy's guard kills, copy by copy, and the most memory each package held in any copy.
// The merged result keeps each copy's own result.
// It is a slice-pressure stop when a copy hit slice pressure and no copy failed otherwise.
func mergeCopies(results []tierResult) tierResult {
	merged := tierResult{record: results[0].record, runtimeCrash: results[0].runtimeCrash, copies: results}
	// Every copy runs the same tests, so the first speaks for all.
	merged.selectedNothing = results[0].selectedNothing
	merged.record.Launches = slices.Clone(merged.record.Launches)
	merged.record.Failures = slices.Clone(merged.record.Failures)
	merged.record.GuardKills = slices.Clone(merged.record.GuardKills)
	merged.record.PackagePeaks, merged.record.MissingPeaks = mergedPeaks(results)
	var log bytes.Buffer
	pressured, failedOtherwise := false, false
	for i, result := range results {
		if result.slicePressure {
			pressured = true
		} else if result.record.ExitCode != 0 {
			failedOtherwise = true
		}
		merged.slicePressure = pressured && !failedOtherwise
		fmt.Fprintf(&log, "copy %d:\n", i+1)
		log.Write(result.log)
		if merged.refusal == "" {
			merged.refusal, merged.tentRefused = result.refusal, result.tentRefused
		}
		if merged.trimpathNote == "" {
			merged.trimpathNote = result.trimpathNote
		}
		if merged.editedLine == "" {
			merged.editedLine = result.editedLine
		}
		merged.cutShort = append(merged.cutShort, result.cutShort...)
		merged.processCapped = merged.processCapped || result.processCapped
		merged.memoryStopped = merged.memoryStopped || result.memoryStopped
		merged.failures = append(merged.failures, result.failures...)
		merged.causes = append(merged.causes, result.causes...)
		merged.unrun = append(merged.unrun, result.unrun...)
		merged.notes = append(merged.notes, result.notes...)
		merged.unparsed = append(merged.unparsed, result.unparsed...)
		merged.buildErrors = append(merged.buildErrors, result.buildErrors...)
		merged.toolSkips = append(merged.toolSkips, result.toolSkips...)
		if i == 0 {
			continue
		}
		record, other := &merged.record, result.record
		if other.Start.Before(record.Start) {
			record.Start = other.Start
		}
		if other.End.After(record.End) {
			record.End = other.End
		}
		record.WallSec = max(record.WallSec, other.WallSec)
		record.Discovered += other.Discovered
		record.Passed += other.Passed
		record.Failed += other.Failed
		record.Skipped += other.Skipped
		record.TimedOut = record.TimedOut || other.TimedOut
		record.Launches = append(record.Launches, other.Launches...)
		record.Failures = append(record.Failures, other.Failures...)
		record.GuardKills = append(record.GuardKills, other.GuardKills...)
		if record.ExitCode == 0 {
			record.ExitCode = other.ExitCode
			merged.runtimeCrash = result.runtimeCrash
		}
	}
	merged.log = log.Bytes()
	merged.record.Outcome = "passed"
	if merged.record.ExitCode != 0 {
		merged.record.Outcome = "failed"
	}
	return merged
}

// printStartedLines prints the started line of the run that ended as result: one line, or one per copy.
func (e *execution) printStartedLines(run tierRun, result tierResult) {
	if len(result.copies) == 0 {
		printLine(e.request.stderr, gateslot.FormatStartedLine(runLabel(run), len(result.record.Launches)))
		return
	}
	for i, one := range result.copies {
		printLine(e.request.stderr, gateslot.FormatStartedLine(copyLabel(runLabel(run), i+1), len(one.record.Launches)))
	}
}

// addFailedRuns adds the failed run of the tier run that ended red as result
// to the execution's failed runs, one per red copy.
// A copies run adds its stray-file failure once, under the run's own label, rather than once per copy.
func (e *execution) addFailedRuns(run tierRun, result tierResult, logPath string) {
	if len(result.copies) == 0 {
		e.failed = append(e.failed, tierFailedRun(run, result, logPath, e.request.root, e.cfg.LanguageOf(run.tier)))
		return
	}
	for i, one := range result.copies {
		if one.record.ExitCode == 0 {
			continue
		}
		failed := tierFailedRun(run, one, logPath, e.request.root, e.cfg.LanguageOf(run.tier))
		failed.label = copyLabel(runLabel(run), i+1)
		e.failed = append(e.failed, failed)
	}
	if result.strayLine != "" {
		e.failed = append(e.failed, failedRun{label: runLabel(run), outcome: "exit 1", log: logPath, causes: []string{result.strayLine}})
	}
}
