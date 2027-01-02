// farmrequest.go builds the request a farm runs a tier from: its commands, its build step and its bounds.
// It also holds the tier settings that the farm machine's size decides.

package gatecli

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/lymnet/farmwire"
)

// farmBuildStep is the build step of a run's tier as a farm run runs it before the tier's commands;
// the zero farmBuildStep runs none.
type farmBuildStep struct {
	step gateslot.BuildStep
	// key names the call's build on the farm, which keeps the tree a passing build left for the call's later runs.
	key string
}

// farmRunRequest renders the commands of run against the caller's worktree and builds the request a farm runs them from.
// env is the call's environment, and treeDir is the directory on the farm that the worktree is unpacked into.
// It returns the request and the commands as rendered for the caller.
// The request's commands also hold the option the farm block of run's language adds.
// A non-empty third result is why the tier must run on this machine, with no request.
// The request leaves the exclude patterns to the caller.
// A build with a command runs first, in its dir, and its timeout adds to the tier's.
// The farm keeps the tree the build left under the build's key and reuses it.
// The build gets the call's own value of each variable the tier's env sets and of GOFLAGS, then the build's own env.
// So, like a local build, it sees neither the tier's env nor its test cache flag.
// A variable the call's environment lacks keeps the tier's value, since a sent entry cannot unset a variable.
// In the request, a run directory and an env value under the worktree are rewritten under treeDir.
// No command gets a variable that reaches a user session bus.
// One that names a provider account goes only when it names a directory of the worktree.
// The commands of a tier with `results: junit` name the results file as `"$LYM_JUNIT_FILE"`.
// For a runner that reads the file's path from a config file alone, they name that config file instead.
// Its name there is `"$LYM_RESULTS_CONFIG_FILE"`, and the request carries it for the farm to write.
// The farm's shell expands either variable, and the build's line names neither.
// The command of a vstest tier without a results file also writes TRX files where it can.
// The farm sends them back joined as the results file, and the commands returned beside the request do not show it.
// A run of one .NET project asks whether the farm's tree lacks the file a restore of that project leaves.
func farmRunRequest(ctx context.Context, run tierRun, env []string, request testRequest, build farmBuildStep, treeDir string, identity buildvcs.Identity) (farmwire.RunRequest, []string, string) {
	commandEnv := tierCommandEnv(run, env, request)
	sentEnv := farmEnv(commandEnv, gateSetEnvNames(request.hubEnv.Entries(), renderTierEnv(run.tier)), request.sessionEnv, request.root, treeDir)
	var commands []string
	var sent []farmwire.TierCommand
	buildKey := ""
	if build.step.Command != "" {
		buildKey = build.key
		dir := resolveRunDir(request.root, build.step.Dir)
		farmDir, inside := pathOnFarm(request.root, treeDir, dir)
		if !inside {
			return farmwire.RunRequest{}, nil, fmt.Sprintf("the dir %s of the build lies outside the worktree %s", dir, request.root)
		}
		names := []string{"GOFLAGS"}
		for _, entry := range renderTierEnv(run.tier) {
			name, _, _ := strings.Cut(entry, "=")
			names = append(names, name)
		}
		var buildEnv []string
		for _, entry := range slices.Concat(callEnvEntries(env, names), renderBuildEnv(build.step)) {
			if staysOffFarm(entry, request.root) {
				continue
			}
			name, value, _ := strings.Cut(entry, "=")
			if farmPath, inside := pathOnFarm(request.root, treeDir, value); inside {
				entry = name + "=" + farmPath
			}
			buildEnv = append(buildEnv, entry)
		}
		commands = append(commands, build.step.Command)
		sent = append(sent, farmwire.TierCommand{Line: farmCommandLine(run.farm, build.step.Command), Dir: farmDir, Env: buildEnv})
	}
	kind, format := counterKindOf(run.tier), run.tier.ResultsFormat()
	sentFormat := format.String()
	trxTier, writesTRX := run.tier, false
	if kind.farmTRX != nil {
		trxTier, writesTRX = kind.farmTRX(run, request.root)
	}
	if writesTRX {
		// The farm sends back one file per run, and only for this format; it does not read what the file holds.
		sentFormat = farmwire.ResultsJUnit
	}
	var resultsWords []string
	var resultsConfig *farmwire.ResultsConfig
	switch {
	case format == langtable.ResultsJUnit && kind.farmResults != nil:
		words, config := kind.farmResults()
		resultsWords, resultsConfig = words, &config
	case format == langtable.ResultsJUnit && kind.resultsWords != nil:
		resultsWords = kind.resultsWords(farmResultsWord)
	}
	for _, invocation := range run.invocations {
		gateWords := resultsWords
		if invocation.share {
			gateWords = slices.Concat(resultsWords, kind.shareWords)
		}
		dir := resolveRunDir(request.root, invocation.dir)
		farmDir, inside := pathOnFarm(request.root, treeDir, dir)
		if !inside {
			return farmwire.RunRequest{}, nil, fmt.Sprintf("the dir %s of %s lies outside the worktree %s", dir, tierName(run.number), request.root)
		}
		own := gateShellText{argsFront: strings.Join(gateWords, " "), resultsFile: farmResultsWord}
		for _, step := range invocationSteps(ctx, run, invocation, dir, nil, env, commandEnv, request) {
			command, err := renderStepCommand(run, step, invocation, dir, own, run.args, request)
			if err != nil {
				return farmwire.RunRequest{}, nil, err.Error()
			}
			commands = append(commands, command)
			line := farmCommandLine(run.farm, command)
			if writesTRX {
				step.tier = trxTier
				if command, err = renderStepCommand(run, step, invocation, dir, gateShellText{argsFront: farmTRXWords}, run.args, request); err != nil {
					return farmwire.RunRequest{}, nil, err.Error()
				}
				line = joiningTRX(farmCommandLine(run.farm, command))
			}
			sent = append(sent, farmwire.TierCommand{Line: line, Dir: farmDir})
		}
	}
	askedFile := ""
	if len(run.invocations) == 1 {
		if project := targetProject(run, run.invocations[0], resolveRunDir(request.root, run.invocations[0].dir)); project != "" {
			askedFile, _ = pathOnFarm(request.root, "", restoredMarkerOf(project))
		}
	}
	return farmwire.RunRequest{
		Tier:             tierName(run.number),
		Commands:         sent,
		Env:              withTimeZone(sentEnv, request.machineZone),
		BusyQuitSeconds:  wholeSeconds(request.busyQuit),
		MemoryQuitBytes:  request.memoryQuit,
		SamplePeriod:     request.samplePeriod,
		Watching:         request.watching,
		MemoryGuarding:   request.memoryGuarding,
		PipeWaitDelay:    request.pipeWaitDelay,
		TimeoutSeconds:   wholeSeconds(farmTimeout(run, request, build.step)),
		GraceSeconds:     wholeSeconds(request.farmGrace),
		Prebuild:         needsPrebuiltLym(run, request),
		PrebuildParallel: run.tier.Parallel,
		Revision:         identity.Revision,
		Modified:         identity.Modified,
		BuildKey:         buildKey,
		ResultsFormat:    sentFormat,
		ResultsConfig:    resultsConfig,
		MeasuresLoad:     run.measuresLoad,
		KeepGoing:        goesOnPastFailure(run),
		AskedFile:        askedFile,
	}, commands, ""
}

// farmTimeout returns the bound on a farm run of run: the tier's timeout, plus build's when build has a command.
func farmTimeout(run tierRun, request testRequest, build gateslot.BuildStep) time.Duration {
	timeout := tierTimeout(run, request)
	if build.Command != "" {
		timeout += time.Duration(build.TimeoutMin) * request.timeoutUnit
	}
	return timeout
}

// wholeSeconds returns d in seconds, rounded up, so a short bound never reads as none.
func wholeSeconds(d time.Duration) int {
	return int((d + time.Second - 1) / time.Second)
}

// goMaxProcsEnv is the variable that bounds how many threads a Go program runs Go code on at once.
const goMaxProcsEnv = "GOMAXPROCS"

// farmThreads returns how many CPUs a run under the lease of answer may use, or else threads, the farm's thread count.
func farmThreads(answer farmwire.LeaseAnswer, threads int) int {
	return cmp.Or(answer.CPUs.Allowed, threads)
}

// farmStorageNote returns the words that say a farm keeps the files of a hub that wants disk in its RAM, and why.
// It is empty when the lease of answer gives the hub the storage it wants.
func farmStorageNote(wanted farmwire.Storage, answer farmwire.LeaseAnswer) string {
	if wanted != farmwire.StorageDisk || answer.Storage == farmwire.StorageDisk {
		return ""
	}
	if answer.Storage == "" {
		return fmt.Sprintf("runs in the RAM of %s, whose farm server is of an earlier build that keeps no files on disk", answer.Machine)
	}
	return fmt.Sprintf("runs in the RAM of %s, whose farm keeps no files on disk now", answer.Machine)
}

// farmTierRun returns run with the tier settings a farm runs it under, so the farm's size, not this machine's, bounds it.
// machine names the farm machine the run goes to, and threads is that machine's thread count.
// The farm's count is the fixed throttle count while throttled says the farm machine is throttled.
// Otherwise it is the tier's entry for machine in farm, or else threads.
// The count becomes the tier's parallel, which its {parallel} renders.
// It also replaces a GOMAXPROCS the tier's env sets; a tier that sets none keeps Go's default on the farm.
// A run with neither count keeps this machine's settings; run itself is left unchanged.
func farmTierRun(run tierRun, farm gateslot.FarmConfig, machine string, threads int, throttled bool) tierRun {
	count, named := farm.TierParallel[machine][tierName(run.number)]
	switch {
	case throttled:
		count = throttleParallel
	case !named:
		count = threads
	}
	if count < 1 {
		return run
	}
	tier := run.tier
	tier.Parallel = count
	if _, set := tier.Env[goMaxProcsEnv]; set {
		tier.Env = maps.Clone(tier.Env)
		tier.Env[goMaxProcsEnv] = strconv.Itoa(count)
	}
	run.tier = tier
	return run
}
