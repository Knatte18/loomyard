// memorypeaks.go keeps the most memory the test processes of a command held, from the samples the memory guard takes.
// It also tells how much memory a run that starts now may take.

package gaterun

import (
	"regexp"
	"strings"

	"github.com/Knatte18/loomyard/internal/proc"
)

// Why a command has no memory reading.
const (
	// PeaksUnguarded is the reason for a command the memory guard is off for.
	PeaksUnguarded   = "no memory guard ran over the command"
	peaksUnsupported = "this platform cannot sample a process tree"
	peaksUnread      = "the command ended before the memory guard's first reading"
	peaksUnsampled   = "the memory guard could not sample the process tree"
)

// cargoTestBinary matches the path of a test binary that Cargo built: a crate's name and a hash in a `deps` directory.
var cargoTestBinary = regexp.MustCompile(`[/\\]deps[/\\][^/\\]+-[0-9a-f]{16}(\.exe)?$`)

// MemoryPeaks is the most resident memory the processes of one command held at one reading, in bytes.
// The zero value says nothing of any command.
type MemoryPeaks struct {
	// Dirs holds, by the working directory a test binary was first read in, the most that directory's binaries held at once.
	// The processes a binary started count with it, and a test binary among them counts with the outermost one.
	// Under go test and cargo-nextest that directory is the package's own.
	Dirs map[string]int64
	// Tree is the most the command and every process it started held together.
	Tree int64
	// Missing says why the command has no reading, empty for one that has.
	Missing string
}

// GuardReport is what the memory guard did and read while one command ran.
type GuardReport struct {
	Kills []GuardKill
	Peaks MemoryPeaks
}

// peakRecorder gathers the MemoryPeaks of one command from the samples of its process tree.
type peakRecorder struct {
	// describe reads a process's working directory; ok is false once it is gone.
	describe func(pid int) (process proc.Process, ok bool)
	// dirs holds the directory of each outermost test binary of the latest sample.
	dirs  map[int]string
	peaks MemoryPeaks
}

// read adds one sample of the command's process tree, in which every process follows its parent.
// An empty sample, as of a tree whose root has ended, adds nothing.
func (r *peakRecorder) read(tree []proc.ProcessSample) {
	if len(tree) == 0 {
		return
	}
	r.peaks.Missing = ""
	dirs := map[int]string{}
	// owner holds the outermost test binary of each process at or below one.
	owner := map[int]int{}
	held := map[string]int64{}
	var whole int64
	for _, process := range tree {
		whole += process.RSS
		binary, inside := owner[process.Parent]
		if !inside {
			if !isTestBinary(process.Path) {
				continue
			}
			binary = process.PID
			dir, seen := r.dirs[binary]
			if !seen {
				if described, ok := r.describe(binary); ok {
					dir = described.Cwd
				}
			}
			dirs[binary] = dir
		}
		owner[process.PID] = binary
		if dir := dirs[binary]; dir != "" {
			held[dir] += process.RSS
		}
	}
	r.dirs = dirs
	r.peaks.Tree = max(r.peaks.Tree, whole)
	for dir, bytes := range held {
		if r.peaks.Dirs == nil {
			r.peaks.Dirs = map[string]int64{}
		}
		r.peaks.Dirs[dir] = max(r.peaks.Dirs[dir], bytes)
	}
}

// WholeMB returns bytes in MB, rounded up.
func WholeMB(bytes int64) int64 {
	return (bytes + 1<<20 - 1) >> 20
}

// isTestBinary reports whether the executable at path is a test binary that go test or Cargo built.
func isTestBinary(path string) bool {
	return strings.HasSuffix(path, testBinarySuffix) || cargoTestBinary.MatchString(path)
}

// MemoryRoom returns the bytes a run that starts now may take before a limit the gate already keeps stops it.
// tierLimit is the run's own memory limit in bytes, 0 for none.
// The other limit is the one this process sits under, less the part whose loss makes the memory guard kill.
// It returns 0 when there is neither.
func MemoryRoom(tierLimit int64) int64 {
	limit, found := proc.ReadMemoryLimit()
	if !found {
		return tierLimit
	}
	left := max(limit.Headroom()-limit.Max/pressureHeadroomDivisor, 1)
	if tierLimit > 0 {
		return min(left, tierLimit)
	}
	return left
}
