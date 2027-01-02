// packagepeaks.go lists in a tier run's record the most memory each package or project held.
// It also says why any of them has no value.

package gatecli

import (
	"maps"
	"path"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/lymnet/farmwire"
)

// Why packages of a run have no peak, beside the reasons a command's own reading gives.
const (
	peakNotRead     = "no memory reading found the test binary running, as when it ends within a second"
	peakNotNamed    = "no memory reading found the test binary running, or the farm's result had no room to name it"
	peakNotTold     = "the test runner does not tell which of its processes run which package or project"
	peakEarlierFarm = "the farm machine's lym is of an earlier build, which reports no memory"
	peakCached      = "the test cache answered the package, so no test binary ran"
	peakNotBuilt    = "the package's build failed, so no test binary ran"
	peakNoVerdict   = "the farm run has no verdict, so its memory readings are not kept"
)

// holdsPartialPeaks reports whether the peaks of run in a call of request may fall short of what its whole packages hold:
// it runs guard tests alone, or the call picks its tests by hand or changes their cost.
// Neither copies nor words that only shape the output pick a test.
func holdsPartialPeaks(run tierRun, request testRequest) bool {
	cost := changesCost(request.args)
	request.copies = 0
	if !counterKindOf(run.tier).picksByArgs(request.args) {
		request.args = nil
	}
	return run.guardStep || cost || picksTests(run.tier, request)
}

// commandPeaks is the most memory one command of a tier run held.
type commandPeaks struct {
	// project is the absolute path of the one project file the command tests, empty for any other command.
	project string
	peaks   gaterun.MemoryPeaks
	// unnamed says the command's test binaries ran in directories that peaks leaves out.
	unnamed bool
}

// recordPeaks fills the peaks of record, and the reasons for those that are missing, from commands, the commands of run.
// root is the worktree, and counted is what the run's counter read.
func recordPeaks(record *gateslot.RunRecord, run tierRun, root string, commands []commandPeaks, counted counterResult) {
	tally := newPeakTally()
	root = resolvedDir(root)
	kind := counterKindOf(run.tier)
	nameOf := kind.peakName
	read, notRead := false, peakNotRead
	for _, command := range commands {
		switch {
		case command.peaks.Missing != "":
			tally.miss(command.peaks.Missing, nil)
		case command.project != "":
			tally.hold(pathBelow(root, resolvedDir(command.project)), gaterun.WholeMB(command.peaks.Tree))
		case nameOf == nil:
			tally.miss(peakNotTold, nil)
		default:
			read = true
			if command.unnamed {
				notRead = peakNotNamed
			}
			for dir, held := range command.peaks.Dirs {
				tally.hold(nameOf(root, dir), gaterun.WholeMB(held))
			}
		}
	}
	// A reason with no package stands for every package with no peak, so an empty list is passed only for that.
	if read {
		if len(counted.started) > 0 {
			tally.miss(notRead, counted.started)
		}
		if len(counted.cached) > 0 {
			tally.miss(peakCached, counted.cached)
		}
		if len(counted.unbuilt) > 0 {
			tally.miss(peakNotBuilt, counted.unbuilt)
		}
		if !kind.namesPackages || len(counted.started)+len(counted.cached)+len(counted.unbuilt)+len(tally.held) == 0 {
			tally.miss(notRead, nil)
		}
	}
	// A run that cannot tell which packages hold its skipped tests marks none.
	for pkg := range tally.held {
		if run.skipPackages != nil && run.skipsWatchedIn(pkg) {
			tally.partial[pkg] = true
		}
	}
	record.PackagePeaks, record.MissingPeaks = tally.lists()
}

// farmPeaks returns the most memory the tier's own commands of run held on a farm, as result tells it.
// builds is how many commands the farm ran ahead of them, and own is how many of them were sent.
func farmPeaks(run tierRun, request testRequest, result farmwire.RunResult, builds, own int) []commandPeaks {
	if !result.Started || own == 0 {
		return nil
	}
	if len(result.MemoryPeaks) == 0 {
		reason := peakEarlierFarm
		if !request.memoryGuarding {
			reason = gaterun.PeaksUnguarded
		}
		return []commandPeaks{{peaks: gaterun.MemoryPeaks{Missing: reason}}}
	}
	root := resolvedDir(request.root)
	var commands []commandPeaks
	for i, sent := range result.MemoryPeaks[min(builds, len(result.MemoryPeaks)):] {
		command := commandPeaks{unnamed: sent.Unnamed > 0, peaks: gaterun.MemoryPeaks{Tree: sent.TreeMB << 20, Missing: sent.Missing, Dirs: map[string]int64{}}}
		for dir, held := range sent.DirsMB {
			command.peaks.Dirs[filepath.Join(root, filepath.FromSlash(dir))] = held << 20
		}
		// An invocation may send no command, so the two match one to one only when they are as many.
		if own == len(run.invocations) && i < own {
			command.project = targetProject(run, run.invocations[i], resolveRunDir(request.root, run.invocations[i].dir))
		}
		commands = append(commands, command)
	}
	return commands
}

// peakTally gathers the peaks of packages, and the reasons for missing ones, from several commands or records.
type peakTally struct {
	// held is the highest peak of each package, in MB.
	held map[string]int64
	// partial holds the packages of held whose peak may fall short of what the whole package holds.
	partial map[string]bool
	// missing holds the packages of each reason; a reason that names none stands for every package with no peak.
	missing map[string][]string
}

func newPeakTally() *peakTally {
	return &peakTally{held: map[string]int64{}, partial: map[string]bool{}, missing: map[string][]string{}}
}

// hold adds a peak of pkg, in MB; an empty name and a peak of 0 add nothing.
func (t *peakTally) hold(pkg string, heldMB int64) {
	if pkg != "" && heldMB > 0 {
		t.held[pkg] = max(t.held[pkg], heldMB)
	}
}

// miss adds reason for packages, or for every package with no peak when it is given none.
func (t *peakTally) miss(reason string, packages []string) {
	earlier, seen := t.missing[reason]
	if len(packages) == 0 || seen && len(earlier) == 0 {
		t.missing[reason] = nil
		return
	}
	t.missing[reason] = append(earlier, packages...)
}

// lists returns the tally as a run record holds it, leaving out of the missing packages those that have a peak.
func (t *peakTally) lists() ([]gateslot.PackagePeak, []gateslot.MissingPeaks) {
	var peaks []gateslot.PackagePeak
	for _, pkg := range slices.Sorted(maps.Keys(t.held)) {
		peaks = append(peaks, gateslot.PackagePeak{Package: pkg, PeakMB: t.held[pkg], Partial: t.partial[pkg]})
	}
	var missing []gateslot.MissingPeaks
	for _, reason := range slices.Sorted(maps.Keys(t.missing)) {
		named := t.missing[reason]
		packages := slices.DeleteFunc(slices.Clone(named), func(pkg string) bool { return t.held[pkg] > 0 })
		if len(named) > 0 && len(packages) == 0 {
			continue
		}
		slices.Sort(packages)
		missing = append(missing, gateslot.MissingPeaks{Reason: reason, Packages: slices.Compact(packages)})
	}
	return peaks, missing
}

// mergedPeaks returns the highest peak of each package over results, and the reasons for those with none in any.
func mergedPeaks(results []tierResult) ([]gateslot.PackagePeak, []gateslot.MissingPeaks) {
	tally := newPeakTally()
	for _, result := range results {
		for _, peak := range result.record.PackagePeaks {
			tally.hold(peak.Package, peak.PeakMB)
			tally.partial[peak.Package] = tally.partial[peak.Package] || peak.Partial
		}
		for _, missing := range result.record.MissingPeaks {
			tally.miss(missing.Reason, missing.Packages)
		}
	}
	return tally.lists()
}

// goPackageOfDir returns the import path of the Go package in dir, a directory of the worktree at root.
// In a tree without a go.mod above dir it is dir's slash path below root, and it is empty for a dir outside root.
func goPackageOfDir(root, dir string) string {
	below := pathBelow(root, dir)
	if below == "" {
		return ""
	}
	for module := dir; ; module = filepath.Dir(module) {
		if name := impactset.ModulePath(module); name != "" {
			return path.Join(name, pathBelow(module, dir))
		}
		if module == filepath.Clean(root) {
			return below
		}
	}
}

// pathBelow returns the slash path of file below root, `.` for root itself and empty for a file outside it.
func pathBelow(root, file string) string {
	below, err := filepath.Rel(root, file)
	if err != nil || !filepath.IsLocal(below) {
		return ""
	}
	return filepath.ToSlash(below)
}

// resolvedDir returns file with its links resolved, as a process reads its own working directory.
// It returns file as it is when it cannot be resolved.
func resolvedDir(file string) string {
	if resolved, err := filepath.EvalSymlinks(file); err == nil {
		return resolved
	}
	return file
}
