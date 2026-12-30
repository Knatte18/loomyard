// farmjob.go runs the jobs of a farm's runs as gate attempts, the farm server's side of the job interface.

package main

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/farmjob"
	"github.com/Knatte18/lymnet/farmwire"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/gaterun"
)

var _ farmjob.Jobs = gateJobs{}

// gateJobs runs a farm's jobs under the gate's guards and prebuild, and keeps their prebuilt binaries the gate's way.
type gateJobs struct{}

// Run implements farmjob.Jobs.
// The job's logs name its tier alone, and no directory, path or command line.
// The result names the files the commands wrote in the tree up to the bounds of its Written, and counts the rest.
func (gateJobs) Run(ctx context.Context, job farmjob.Job, output io.Writer) farmwire.RunResult {
	commands := make([]gaterun.Command, len(job.Commands))
	for i, command := range job.Commands {
		commands[i] = gaterun.Command{Line: command.Line, Dir: command.Dir, Env: command.Env}
	}
	attempt := gaterun.Attempt{
		Tier:     job.Tier,
		Commands: commands,
		Guards: gaterun.Guards{
			PipeWaitDelay:  job.Guards.PipeWaitDelay,
			SamplePeriod:   job.Guards.SamplePeriod,
			BusyQuit:       job.Guards.BusyQuit,
			Watching:       job.Guards.Watching,
			MemoryQuit:     job.Guards.MemoryQuit,
			MemoryGuarding: job.Guards.MemoryGuarding,
		},
		Timeout:      job.Timeout,
		Root:         job.Tree,
		ListWritten:  true,
		Final:        gaterun.FinalEnv{Set: job.Final.Set, Unset: job.Final.Unset, GoFlags: job.Final.GoFlags},
		TierOnlyLogs: true,
		FirstPassed:  job.FirstPassed,
		KeepGoing:    job.KeepGoing,
	}
	if prebuild := job.Prebuild; prebuild != nil {
		attempt.BuildRoot = job.Tree
		attempt.GoBinary = job.Toolchain
		attempt.Parallel = prebuild.Parallel
		attempt.StoreDir = prebuild.StoreDir
		attempt.BuildEnv = prebuild.Env
		attempt.BuildFlags = buildvcs.StampFlags(buildvcs.Identity{Revision: prebuild.Revision, Modified: prebuild.Modified})
	}

	ran := gaterun.RunAttempt(ctx, attempt, output)
	var kills []farmwire.GuardKill
	for _, kill := range ran.Stops.GuardKills {
		kills = append(kills, farmwire.GuardKill{
			Line: kill.Line, SlicePressure: kill.Killed.SlicePressure,
			Binary: kill.Killed.Binary, PID: kill.Killed.PID, Dir: kill.Killed.Dir, Filter: kill.Killed.Filter, HeldMB: kill.Killed.HeldMB,
		})
	}
	var peaks []farmwire.MemoryPeaks
	if job.Guards.MemoryGuarding {
		peaks = wirePeaks(ran.Peaks, job.Tree)
	}
	named := countNamedWritten(ran.Written)
	return farmwire.RunResult{
		Started:          ran.Started,
		ExitCode:         ran.ExitCode,
		GuardKills:       kills,
		ProcessCap:       ran.Stops.ProcessCap,
		MemoryCap:        ran.Stops.MemoryCap,
		TimedOut:         ran.TimedOut,
		StrayFiles:       ran.StrayLine,
		Refusal:          ran.Refusal,
		PrebuildSeconds:  ran.PrebuildSeconds,
		CommandSeconds:   ran.CommandSeconds,
		Written:          ran.Written[:named],
		WrittenUnnamed:   len(ran.Written) - named,
		WrittenUncarried: ran.WrittenUncarried,
		WrittenUnknown:   ran.WrittenUnknown,
		AllRan:           ran.AllRan,
		MemoryPeaks:      peaks,
	}
}

// wirePeaks returns the peaks of a run's commands as its result carries them, with each directory's path below tree.
// A directory outside tree is left out.
// The directories that held the most are named first, up to the bound on their bytes, and the rest are counted.
func wirePeaks(peaks []gaterun.MemoryPeaks, tree string) []farmwire.MemoryPeaks {
	if resolved, err := filepath.EvalSymlinks(tree); err == nil {
		// A process's working directory reads with its links resolved.
		tree = resolved
	}
	size := 0
	sent := make([]farmwire.MemoryPeaks, len(peaks))
	for i, command := range peaks {
		sent[i] = farmwire.MemoryPeaks{TreeMB: gaterun.WholeMB(command.Tree), Missing: command.Missing}
		heaviest := slices.SortedFunc(maps.Keys(command.Dirs), func(a, b string) int {
			return cmp.Or(cmp.Compare(command.Dirs[b], command.Dirs[a]), strings.Compare(a, b))
		})
		for _, dir := range heaviest {
			below, err := filepath.Rel(tree, dir)
			if err != nil || !filepath.IsLocal(below) {
				continue
			}
			below, held := filepath.ToSlash(below), gaterun.WholeMB(command.Dirs[dir])
			// A map of a string and a number always marshals.
			encoded, _ := json.Marshal(map[string]int64{below: held})
			if size+len(encoded) > farmwire.MaxPeakDirBytes {
				sent[i].Unnamed++
				continue
			}
			size += len(encoded)
			if sent[i].DirsMB == nil {
				sent[i].DirsMB = map[string]int64{}
			}
			sent[i].DirsMB[below] = held
		}
	}
	return sent
}

// countNamedWritten returns how many of written, from the first, a run's result can name.
func countNamedWritten(written []string) int {
	size := 0
	for i, name := range written {
		// A string always marshals.
		encoded, _ := json.Marshal(name)
		size += len(encoded) + 1
		if i == farmwire.MaxWrittenNamed || size > farmwire.MaxWrittenNamedBytes {
			return i
		}
	}
	return len(written)
}

// RemovePrebuilt implements farmjob.Jobs.
func (gateJobs) RemovePrebuilt(path string) bool {
	return gaterun.RemoveUnheldPrebuilt(path)
}

// IsPrebuiltHold implements farmjob.Jobs.
func (gateJobs) IsPrebuiltHold(path string) bool {
	return strings.HasSuffix(path, gaterun.PrebuiltHoldSuffix)
}
