// memorysplit.go renders the command of one step of a tier run.
// It splits the command when the heaviest packages of earlier runs would together pass the memory the run may take.

package gatecli

import (
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
)

// joinedCommandBudget bounds the shell line that runs a command's parts, in bytes.
// It stays below the frame a run request travels in and the cap an operating system puts on one argument.
const joinedCommandBudget = 32 << 10

// renderStepCommand returns the shell command of step for invocation inv of run, which runs in dir.
// own and args fill the command's placeholders as they are given.
// It is the tier's command over every test target of the step while the heaviest packages fit in the run's memory.
// Otherwise it runs that command over a part of the step's packages at a time, and a line on request.stderr says so.
// A line of parts longer than joinedCommandBudget gives way to the one command, which a line there says too.
func renderStepCommand(run tierRun, step commandStep, inv invocation, dir string, own gateShellText, args []string, request testRequest) (string, error) {
	render := func(testTargets []string) (string, error) {
		return renderTierCommand(step.number, step.tier, step.targets, testTargets, inv.terms, own, args)
	}
	parts, room := memoryParts(run, step, dir, args, request)
	if len(parts) < 2 {
		return render(step.testTargets)
	}
	commands := make([]string, len(parts))
	for i, part := range parts {
		command, err := render(part)
		if err != nil {
			return "", err
		}
		commands[i] = command
	}
	line := joinPartCommands(commands, stopsAtFirstFailedTest(run))
	heaviest := fmt.Sprintf("the heaviest of them by earlier runs would together pass the %d MB of memory the run may take", gaterun.WholeMB(room))
	if len(line) > joinedCommandBudget {
		printLine(request.stderr, fmt.Sprintf("gate test: %s runs its packages in one command, since the command of their parts would pass %d bytes, although %s",
			tierName(run.number), joinedCommandBudget, heaviest))
		return render(step.testTargets)
	}
	printLine(request.stderr, fmt.Sprintf("gate test: %s runs its %d packages in %d parts, one after another, since %s",
		tierName(run.number), len(step.packages()), len(parts), heaviest))
	return line, nil
}

// packages returns the packages the step's command runs, as far as they were listed.
func (s commandStep) packages() []string {
	if s.listed != nil {
		return s.listed
	}
	return s.testTargets
}

// writesCoverProfile reports whether the tier's command, its GOFLAGS or args name a coverage profile.
func writesCoverProfile(tier gateslot.Tier, args []string) bool {
	words := slices.Concat(strings.Fields(tier.Command), strings.Fields(tier.Env["GOFLAGS"]), args)
	return slices.ContainsFunc(words, func(word string) bool { return testFlagName(word) == "coverprofile" })
}

// memoryParts returns the packages of step as the parts to run one after another, and the bytes the run may take.
// It returns no parts for a step whose command cannot be split or whose run has no known memory limit.
func memoryParts(run tierRun, step commandStep, dir string, args []string, request testRequest) (parts [][]string, room int64) {
	command, packages := step.tier.Command, step.packages()
	switch {
	// The parts are joined as POSIX shell text.
	case request.earlierPeaks == nil, len(packages) < 2, runtime.GOOS == "windows",
		step.tier.Counter != langtable.CounterGoJSON.String(), !strings.Contains(command, gateslot.TestTargetsPlaceholder),
		// A comment or a line break would swallow the text that closes a part.
		strings.ContainsAny(command, "#\n"),
		// Each part would write the one file anew.
		writesCoverProfile(step.tier, args):
		return nil, 0
	}
	readRoom := request.memoryRoom
	if readRoom == nil {
		readRoom = gaterun.MemoryRoom
	}
	if room = readRoom(run.tier.MemoryLimit()); room <= 0 {
		return nil, 0
	}
	earlier := request.earlierPeaks(run.number)
	if len(earlier) == 0 {
		return nil, room
	}
	peaks := make(map[string]int64, len(packages))
	for _, target := range packages {
		if isDirectoryTarget(target) {
			peaks[target] = earlier[goPackageOfDir(request.root, resolveRunDir(dir, target))]
		} else {
			peaks[target] = earlier[target]
		}
	}
	return gatecore.MemoryParts(gatecore.MemoryFacts{Packages: packages, Peaks: peaks, Parallel: step.tier.Parallel, Room: room}), room
}

// joinPartCommands returns the shell line that runs commands one after another and exits with the first failure's code.
// A failed command ends the line when stopsAtFailure is set.
func joinPartCommands(commands []string, stopsAtFailure bool) string {
	var line strings.Builder
	line.WriteString("gate_exit=0; ")
	for _, command := range commands {
		// The subshell stands alone, since a list with && or || would switch off a `set -e` inside it.
		fmt.Fprintf(&line, "( %s ); gate_part=$?; [ $gate_exit != 0 ] || gate_exit=$gate_part; ", command)
		if stopsAtFailure {
			line.WriteString("[ $gate_exit = 0 ] || exit $gate_exit; ")
		}
	}
	line.WriteString("exit $gate_exit")
	return line.String()
}

// earlierPeaks returns the most memory, in bytes, each package held in the runs of tier number of the last day.
// It is safe for concurrent use.
func (e *execution) earlierPeaks(number int) map[string]int64 {
	records, err := e.recentRecords()
	if err != nil {
		logger.Warn("gate test: could not read the run records, so no package is held back for its memory", "dir", e.runLogDir, "cause", err)
	}
	peaks := map[string]int64{}
	for _, record := range records {
		if record.Tier != number {
			continue
		}
		for _, peak := range record.PackagePeaks {
			peaks[peak.Package] = max(peaks[peak.Package], peak.PeakMB<<20)
		}
	}
	return peaks
}
