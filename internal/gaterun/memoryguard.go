// memoryguard.go samples the memory of the Go test binaries under a process and kills a runaway one whole.
// Its line for a kill gives the package directory, test filter and any over-limit split of binary and subprocess memory.
// It tells a memory limit other load filled apart from the run's own growth, naming the other holders.

package gaterun

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// memoryGuardPeriod is how often the memory guard samples its tree.
// A runaway test binary grows by a gigabyte or more a second, so the guard samples at the one-second floor.
const memoryGuardPeriod = time.Second

// pressureHeadroomDivisor sets the pressure trigger:
// the memory limit the guarding process sits under has less than its Max divided by this left.
const pressureHeadroomDivisor = 10

// pressureKillFloor is the least memory a test binary's tree holds for the pressure trigger to kill it.
// A smaller tree is not what drives the limit, so killing it would fail a healthy test and free little.
const pressureKillFloor = 1 << 30

// pressureOwnShareDivisor sets when a pressure kill is a slice-pressure kill:
// the processes of the guarding gate call hold less than the limit's use divided by this.
// The rest of the use then lies with other processes, which no change to the code under test frees.
const pressureOwnShareDivisor = 2

// pressureHoldersShown caps the other holders of memory a slice-pressure kill's line names.
const pressureHoldersShown = 3

// startedHoldersShown caps the executables an over-limit kill's line names among the processes the binary started.
const startedHoldersShown = 3

// testRunFlagPrefix opens the argument that tells a test binary which tests to run.
const testRunFlagPrefix = "-test.run="

// memoryGuard kills the tree of a Go test binary that holds more than limit,
// or the largest one when the memory limit the calling process sits under runs short.
type memoryGuard struct {
	// limit is the bytes one test binary's tree may hold.
	limit int64
	// floor is the least bytes a tree holds for the pressure trigger to kill it.
	floor  int64
	period time.Duration
	// sample returns the process tree under root.
	sample func(root int) ([]proc.ProcessSample, error)
	// own returns every process of the calling gate call, those outside the guarded tree included.
	own func() ([]proc.ProcessSample, error)
	// pressure reads the memory limit the calling process sits under; found is false where none is set.
	pressure func() (limit proc.MemoryLimit, found bool)
	// holders reads every process under a cgroup with the memory it holds resident.
	holders func(cgroup string) ([]proc.ProcessSample, error)
	// describe reads a process's working directory and command line; ok is false once it is gone.
	describe func(pid int) (process proc.Process, ok bool)
	// kill sends SIGKILL to pid.
	kill  func(pid int) error
	after func(time.Duration) <-chan time.Time
	// out receives the line of each kill as it happens; nil prints none.
	out io.Writer
}

// newMemoryGuard returns the production memory guard over trees past limit bytes, printing each kill's line to out.
func newMemoryGuard(limit int64, out io.Writer) memoryGuard {
	return memoryGuard{
		limit:    limit,
		floor:    pressureKillFloor,
		period:   memoryGuardPeriod,
		sample:   new(proc.TreeSampler).Sample,
		own:      func() ([]proc.ProcessSample, error) { return proc.TreeSample(os.Getpid()) },
		pressure: proc.ReadMemoryLimit,
		holders:  proc.ResidentInCgroup,
		describe: proc.ReadProcess,
		kill:     func(pid int) error { return proc.SignalProcess(pid, true) },
		after:    time.After,
		out:      out,
	}
}

// testTree is one Go test binary of a sample with every process it started.
type testTree struct {
	binary proc.ProcessSample
	// pids are the binary's pid followed by its descendants'.
	pids []int
	// started are the binary's descendants at any depth.
	started []proc.ProcessSample
	// held is the resident memory of the binary and its descendants together.
	held int64
}

// memoryKill is one tree the guard kills, with the reason its line gives.
type memoryKill struct {
	tree   testTree
	reason string
	// slicePressure is set when the kill is a slice-pressure kill: other load filled the memory limit.
	slicePressure bool
}

// GuardKill is one kill the memory guard made: the line it printed and the kill as a run record lists it.
type GuardKill struct {
	Line   string
	Killed gateslot.GuardKill
}

// run guards the test binaries under root until ctx ends, and returns each kill.
// It kills whole a binary's tree, itself and every process it started, that holds more than limit,
// or the largest one when the memory limit the calling process sits under is nearly spent.
// Each binary is killed once.
// The report also holds the most memory the tree held in the samples taken, those that led to a kill included.
// On a platform that cannot sample a process tree it logs one line and returns.
func (g memoryGuard) run(ctx context.Context, root int) GuardReport {
	logger.Info("gate: memory guard started", "limit_mb", g.limit>>20, "period", g.period)
	var kills []GuardKill
	killed := map[int]bool{}
	recorder := peakRecorder{describe: g.describe, peaks: MemoryPeaks{Missing: peaksUnread}}
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return GuardReport{Kills: kills, Peaks: recorder.peaks}
		case <-g.after(g.period):
		}
		tree, err := g.sample(root)
		if errors.Is(err, errors.ErrUnsupported) {
			logger.Info("gate: no memory guard applies on this platform")
			return GuardReport{Kills: kills, Peaks: MemoryPeaks{Missing: peaksUnsupported}}
		}
		if err != nil {
			logger.Warn("gate: the memory guard could not sample the process tree", "cause", err)
			if recorder.peaks.Missing != "" {
				recorder.peaks.Missing = peaksUnsampled
			}
			continue
		}
		recorder.read(tree)
		for _, kill := range g.kills(testTrees(tree), killed) {
			killed[kill.tree.binary.PID] = true
			kills = append(kills, g.killTree(kill))
		}
	}
	return GuardReport{Kills: kills, Peaks: recorder.peaks}
}

// testTrees returns each Go test binary of tree with its descendants and the memory they hold together.
func testTrees(tree []proc.ProcessSample) []testTree {
	children := map[int][]proc.ProcessSample{}
	for _, process := range tree {
		children[process.Parent] = append(children[process.Parent], process)
	}
	var trees []testTree
	for _, process := range tree {
		if !strings.HasSuffix(process.Path, testBinarySuffix) {
			continue
		}
		found := testTree{binary: process}
		pending := []proc.ProcessSample{process}
		for len(pending) > 0 {
			next := pending[0]
			pending = pending[1:]
			found.pids = append(found.pids, next.PID)
			found.held += next.RSS
			if next.PID != process.PID {
				found.started = append(found.started, next)
			}
			pending = append(pending, children[next.PID]...)
		}
		trees = append(trees, found)
	}
	return trees
}

// kills returns the trees of one sample to kill, leaving out a binary in killed.
// Every tree over limit is one, bar a tree that holds another tree over limit: the inner binary is the runaway.
// With none over limit and less than a tenth of the memory limit's Max left,
// the largest tree holding at least floor is the one.
// That kill is a slice-pressure kill when the calling gate call's processes hold less than half the limit's use.
// Its reason then names the other holders.
// A call whose processes cannot be sampled counts as holding the use itself.
func (g memoryGuard) kills(trees []testTree, killed map[int]bool) []memoryKill {
	var over []testTree
	for _, tree := range trees {
		if !killed[tree.binary.PID] && tree.held > g.limit {
			over = append(over, tree)
		}
	}
	var kills []memoryKill
	for _, tree := range over {
		holdsInner := false
		for _, other := range over {
			if other.binary.PID != tree.binary.PID && slices.Contains(tree.pids, other.binary.PID) {
				holdsInner = true
			}
		}
		if !holdsInner {
			reason := fmt.Sprintf("it held %d MB, over %s's %d MB, a limit the processes a test binary starts count toward: %s",
				tree.held>>20, keyName(MemoryQuitMBKey), g.limit>>20, treeSplit(tree))
			kills = append(kills, memoryKill{tree: tree, reason: reason})
		}
	}
	if len(kills) > 0 {
		return kills
	}
	limit, found := g.pressure()
	if !found || limit.Headroom() >= limit.Max/pressureHeadroomDivisor {
		return nil
	}
	var largest *testTree
	for i, tree := range trees {
		if !killed[tree.binary.PID] && tree.held >= g.floor && (largest == nil || tree.held > largest.held) {
			largest = &trees[i]
		}
	}
	if largest == nil {
		return nil
	}
	headroom := max(limit.Headroom(), 0) >> 20
	ordinary := []memoryKill{{tree: *largest, reason: fmt.Sprintf("the memory limit of %s had %d MB left of %d MB, and it was the largest test binary at %d MB",
		limit.Cgroup, headroom, limit.Max>>20, largest.held>>20)}}
	call, err := g.own()
	if err != nil {
		logger.Warn("gate: the memory guard could not sample the gate call's processes, so the kill counts as the run's own", "cause", err)
		return ordinary
	}
	var own int64
	for _, process := range call {
		own += process.RSS
	}
	if own*pressureOwnShareDivisor >= limit.Used {
		return ordinary
	}
	reason := fmt.Sprintf("the memory limit of %s had %d MB left of %d MB, and this run's processes held only %d MB of the %d MB in use; %s; it was the largest test binary at %d MB",
		limit.Cgroup, headroom, limit.Max>>20, own>>20, limit.Used>>20, g.otherHolders(limit.Cgroup, call), largest.held>>20)
	return []memoryKill{{tree: *largest, reason: reason, slicePressure: true}}
}

// treeSplit returns the clause splitting the memory tree holds between its binary and the processes the binary started.
// It names only the largest few of those by executable, each with its process count.
func treeSplit(tree testTree) string {
	if len(tree.started) == 0 {
		return fmt.Sprintf("the binary held %d MB itself and started no process", tree.binary.RSS>>20)
	}
	type executable struct {
		name      string
		processes int
		held      int64
	}
	var executables []*executable
	byName := map[string]*executable{}
	var startedHeld int64
	for _, process := range tree.started {
		startedHeld += process.RSS
		name := "an executable that could not be read"
		if process.Path != "" {
			name = filepath.Base(process.Path)
		}
		found := byName[name]
		if found == nil {
			found = &executable{name: name}
			byName[name] = found
			executables = append(executables, found)
		}
		found.processes++
		found.held += process.RSS
	}
	slices.SortStableFunc(executables, func(a, b *executable) int {
		return cmp.Or(cmp.Compare(b.held, a.held), strings.Compare(a.name, b.name))
	})
	named := make([]string, 0, startedHoldersShown)
	for _, shown := range executables[:min(len(executables), startedHoldersShown)] {
		named = append(named, fmt.Sprintf("%s (%s) at %d MB", shown.name, processCount(shown.processes), shown.held>>20))
	}
	return fmt.Sprintf("the binary held %d MB itself and the %s it started %d MB; by executable: %s",
		tree.binary.RSS>>20, processCount(len(tree.started)), startedHeld>>20, strings.Join(named, ", "))
}

// processCount renders count processes, such as `1 process` or `3 processes`.
func processCount(count int) string {
	if count == 1 {
		return "1 process"
	}
	return fmt.Sprintf("%d processes", count)
}

// otherHolders returns the clause naming the processes under cgroup, outside call, that hold the most memory resident.
// It names only a few of them, largest first.
func (g memoryGuard) otherHolders(cgroup string, call []proc.ProcessSample) string {
	listed, err := g.holders(cgroup)
	if err != nil {
		logger.Warn("gate: the memory guard could not read the processes of the memory limit's cgroup", "cgroup", cgroup, "cause", err)
		return "the other holders of its memory could not be read"
	}
	own := make(map[int]bool, len(call))
	for _, process := range call {
		own[process.PID] = true
	}
	others := slices.DeleteFunc(slices.Clone(listed), func(process proc.ProcessSample) bool {
		return own[process.PID] || process.RSS == 0
	})
	if len(others) == 0 {
		return "no other process under it holds memory the guard could read"
	}
	slices.SortStableFunc(others, func(a, b proc.ProcessSample) int { return cmp.Compare(b.RSS, a.RSS) })
	named := make([]string, 0, pressureHoldersShown)
	for _, process := range others[:min(len(others), pressureHoldersShown)] {
		name := "a process whose executable could not be read"
		if process.Path != "" {
			name = filepath.Base(process.Path)
		}
		named = append(named, fmt.Sprintf("%s (pid %d) at %d MB", name, process.PID, process.RSS>>20))
	}
	return "its largest other holders are " + strings.Join(named, ", ")
}

// killTree reads the binary's package directory and test filter.
// It sends SIGKILL to every process of the tree.
// It returns the kill with the line naming it, which it also logs and prints to out.
// A process already gone is no failure.
func (g memoryGuard) killTree(kill memoryKill) GuardKill {
	binary := kill.tree.binary
	dir, filter := "", ""
	if process, ok := g.describe(binary.PID); ok {
		dir = process.Cwd
		for _, arg := range process.Argv {
			if value, found := strings.CutPrefix(arg, testRunFlagPrefix); found {
				filter = value
			}
		}
	}
	for _, pid := range kill.tree.pids {
		if err := g.kill(pid); err != nil {
			logger.Debug("gate: the memory guard could not kill a process", "pid", pid, "cause", err)
		}
	}
	name := filepath.Base(binary.Path)
	line := memoryGuardLine(name, binary.PID, dir, filter, kill.reason, kill.slicePressure)
	logger.Warn("gate: the memory guard killed a test binary and every process it started", "binary", binary.Path, "pid", binary.PID, "dir", dir, "filter", filter, "held_mb", kill.tree.held>>20, "reason", kill.reason, "slice_pressure", kill.slicePressure)
	printLine(g.out, line)
	return GuardKill{Line: line, Killed: gateslot.GuardKill{
		Binary: name, PID: binary.PID, Dir: dir, Filter: filter, HeldMB: kill.tree.held >> 20, SlicePressure: kill.slicePressure,
	}}
}

// memoryGuardLine is the line a memory guard kill prints and logs.
// dir is the binary's working directory, the package's own under go test, empty when it could not be read;
// filter is its -test.run value, empty when it was given none.
// A slice-pressure kill's line calls it an infrastructure stop and gives the way forward of waiting for the other load;
// any other kill's line says its tests fail and points at the test that holds the memory.
func memoryGuardLine(binary string, pid int, dir, filter, reason string, slicePressure bool) string {
	where := "of a package whose directory could not be read"
	if dir != "" {
		where = "of the package in " + dir
	}
	tests := ""
	if filter != "" {
		tests = ", running the tests -test.run=" + filter + " selects"
	}
	outcome := fmt.Sprintf("its tests fail; way forward: find the test that holds memory without bound, in the binary or in the processes it starts, fix it and re-run the same command; "+
		"raise %s through \"lym config gate\" from the prime only for a package whose tests need that much", keyName(MemoryQuitMBKey))
	if slicePressure {
		outcome = "an infrastructure stop, not a test failure: other load filled the memory limit, and no change to the code under test frees it; " +
			"way forward: wait for that load to end, then re-run the same command"
	}
	return fmt.Sprintf("lym gate: memory guard: killed the test binary %s (pid %d) %s%s, with every process it started: %s; %s",
		binary, pid, where, tests, reason, outcome)
}

// MemoryGuardApplies reports whether the memory guard runs, and returns the reason to log.
// It does not run with a limit of 0.
// It also does not run when enclosing names a live ancestor `lym gate test`.
// That ancestor's own guard already sees these test binaries.
// An empty, unparsable or non-ancestor enclosing value is ignored.
func MemoryGuardApplies(limit int64, enclosing string, isAncestor func(pid int) bool) (bool, string) {
	if limit <= 0 {
		return false, keyName(MemoryQuitMBKey) + " is 0"
	}
	if pid, err := strconv.Atoi(enclosing); err == nil && isAncestor(pid) {
		return false, fmt.Sprintf("an enclosing lym gate test (pid %d) already guards this run's memory", pid)
	}
	return true, keyName(MemoryQuitMBKey) + " is set and no enclosing lym gate test guards this run"
}
