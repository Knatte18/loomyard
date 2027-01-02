// farmattempt.go runs one attempt of a tier on the farm from the caller's end.

package gatecli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmwire"
)

// farmDroppedEnv names the variables that reach a user session bus, which no farm command gets:
// a command that sees one starts in a scope of that bus, which rewrites `$$` in its line.
var farmDroppedEnv = []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"}

// staysOffFarm reports whether entry, a NAME=value entry of a command's environment, is one no farm command gets.
// That is a variable that reaches a user session bus, or one that names a provider account.
// An account directory under the worktree root travels with the tree, so its entry may go.
func staysOffFarm(entry, root string) bool {
	name, value, _ := strings.Cut(entry, "=")
	if slices.Contains(farmDroppedEnv, name) {
		return true
	}
	_, inside := pathOnFarm(root, "", value)
	return isAccountEntry(entry) && !inside
}

// farmLease is a grant of slots on the farm that runs a tree and its commands, and then any follow-up run.
type farmLease interface {
	// Run starts request under the lease with the tree that tree writes, and copies the run's output to output.
	// It reports false with no error for a run that ended with no result.
	// A run that ended with a result leaves the lease held for a follow-up Run.
	Run(ctx context.Context, request farmwire.RunRequest, tree func(io.Writer) error, output io.Writer) (farmwire.RunResult, bool, error)
	// Answer returns the grant: the slots, the farm's machine name and the directory on it the tree is unpacked into.
	Answer() farmwire.LeaseAnswer
	// Release gives the lease up, which ends a run still under it.
	Release() error
}

// farmTree is the caller's worktree as a farm attempt sends it.
type farmTree interface {
	// Identity returns the worktree's commit and whether it holds uncommitted changes.
	Identity() (buildvcs.Identity, error)
	// Excludes returns the patterns of the worktree's `info/exclude` and of its `core.excludesFile`.
	Excludes() (info, global []string, err error)
	// KeptHome returns the slash paths of the files that never travel:
	// those with a secret's name that the worktree's commit lacks and git does not ignore.
	// A worktreeStaysLocal error says why no farm can run without them.
	// It says so too for the files of a checked-out submodule, which never travel either.
	KeptHome() ([]string, error)
	// Delta returns the worktree as the tree of its commit and the files that differ from it, bar those kept home.
	// The result is for a farm whose store holds the trees held.
	// An error leaves the worktree to travel whole.
	Delta(held []string) (treeDelta, error)
	// Write writes delta to w: its pack and then a tar stream of its changed files.
	// For a delta that names no base tree, it writes the worktree's every file as a tar stream, bar those kept home.
	// It returns the regular files and symlinks the farm's tree then holds, each as it was sent.
	Write(w io.Writer, delta treeDelta) (sentFiles, error)
	// Dependencies returns the stream of the dependency cache files of missing, which are of language;
	// an empty language is the run's own.
	// This machine's dependency cache of that language holds them, or for Go `go mod download` fetches them into it.
	Dependencies(ctx context.Context, language farmwire.Language, missing []farmwire.Dependency) (*farmcaller.DependencyArchive, error)
	// Data returns what the run sends of the directories outside the worktree its tier lists.
	// An error says why they cannot be sent, with the way forward.
	Data() (farmcaller.DataDirs, error)
	// Toolchain returns this machine's toolchain as it resolves where the run's commands run, which the farm's run must use.
	Toolchain(ctx context.Context) (farmwire.Toolchain, error)
}

// treeDelta is the worktree as the tree of its commit and the files that differ.
// The zero treeDelta sends every file of the worktree instead, bar those kept home.
type treeDelta struct {
	// base is the tree of the worktree's commit.
	base string
	// pack holds the objects of base that none of the farm's held trees reaches; nil when they reach every one.
	pack []byte
	// files holds the files of base, bar those of removed.
	files sentFiles
	// changed holds the slash paths of the files to send that differ from base or that base lacks.
	// removed holds the slash paths of base's files that the worktree lacks.
	changed, removed []string
}

// dependencyGroup is the missing dependencies of one language other than the run's.
type dependencyGroup struct {
	language farmwire.Language
	missing  []farmwire.Dependency
}

// splitMissingDependencies returns the dependencies of missing that name no language of their own, which are the run's.
// It also returns those of each other language, grouped in the order each language first appears.
func splitMissingDependencies(missing []farmwire.Dependency) ([]farmwire.Dependency, []dependencyGroup) {
	var own []farmwire.Dependency
	var groups []dependencyGroup
	for _, dep := range missing {
		if dep.Language == "" {
			own = append(own, dep)
			continue
		}
		at := slices.IndexFunc(groups, func(group dependencyGroup) bool { return group.language == dep.Language })
		if at < 0 {
			at = len(groups)
			groups = append(groups, dependencyGroup{language: dep.Language})
		}
		groups[at].missing = append(groups[at].missing, dep)
	}
	return own, groups
}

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
// The build gets the call's own value of each variable the tier's env sets and of GOFLAGS, then the build's own env,
// so, like a local build, it sees neither the tier's env nor its test cache flag.
// A variable the call's environment lacks keeps the tier's value, since a sent entry cannot unset a variable.
// In the request, a run directory and an env value under the worktree are rewritten under treeDir.
// No command gets a variable that reaches a user session bus.
// One that names a provider account goes only when it names a directory of the worktree.
// The commands of a tier with `results: junit` name the results file as `"$LYM_JUNIT_FILE"`,
// or, for a runner that reads the file's path from a config file alone,
// name that config file as `"$LYM_RESULTS_CONFIG_FILE"`, and the request carries it for the farm to write.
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

// tierTimeout returns the bound gate.tiers.<tier>.timeout_min puts on run.
func tierTimeout(run tierRun, request testRequest) time.Duration {
	return time.Duration(run.tier.TimeoutMin) * request.timeoutUnit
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

// pathOnFarm returns where the absolute path file under root lies under treeDir on the farm.
// It reports false for a path outside root.
func pathOnFarm(root, treeDir, file string) (string, bool) {
	if !filepath.IsAbs(file) {
		return "", false
	}
	relative, err := filepath.Rel(root, file)
	if err != nil || !filepath.IsLocal(relative) {
		return "", false
	}
	return path.Join(treeDir, filepath.ToSlash(relative)), true
}

// gateSetEnvNames returns the names of the variables the gate sets for a command itself.
// They are those of hubEnv, the hub env module's entries, of ownEnv, the command's own, and the .NET switches.
// They are also the `GOFLAGS` a tier's test cache rewrites, the run marker and the prebuilt binary's.
func gateSetEnvNames(hubEnv, ownEnv []string) []string {
	names := []string{"GOFLAGS", enclosingGateEnv, gateslot.PrebuiltLymEnv}
	for _, dotnetSwitch := range dotnetSwitches {
		names = append(names, dotnetSwitch.Name)
	}
	for _, entry := range slices.Concat(hubEnv, ownEnv) {
		name, _, _ := strings.Cut(entry, "=")
		names = append(names, name)
	}
	return names
}

// callEnvEntries returns the last entry of env for each of names that env holds, in the order of names.
func callEnvEntries(env, names []string) []string {
	var entries []string
	for _, name := range names {
		for i := len(env) - 1; i >= 0; i-- {
			if key, _, _ := strings.Cut(env[i], "="); key == name {
				entries = append(entries, env[i])
				break
			}
		}
	}
	return entries
}

// isLocaleEnv reports whether name is a variable that a program takes its locale or its time zone from.
func isLocaleEnv(name string) bool {
	return name == "LANG" || name == timeZoneEnv || strings.HasPrefix(name, "LC_")
}

// farmEnv returns env as a farm command gets it.
// It sends the last entry of each name in gateSet and of each locale or time zone variable, whatever session holds.
// Of the other entries it leaves out those session holds unchanged.
// It leaves out every entry no farm command gets.
// It rewrites every value that names a path under root to sit under treeDir.
func farmEnv(env, gateSet, session []string, root, treeDir string) []string {
	inherited := make(map[string]bool, len(session))
	for _, entry := range session {
		inherited[entry] = true
	}
	last := make(map[string]int, len(env))
	for i, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		last[name] = i
	}
	sent := make([]string, 0, len(env))
	for i, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		if staysOffFarm(entry, root) {
			continue
		}
		if slices.Contains(gateSet, name) || isLocaleEnv(name) {
			if last[name] != i {
				continue
			}
		} else if inherited[entry] {
			continue
		}
		if farmPath, inside := pathOnFarm(root, treeDir, value); inside {
			entry = name + "=" + farmPath
		}
		sent = append(sent, entry)
	}
	return sent
}

// runFarmAttempt runs run once on the farm under lease, with the worktree that tree sends.
// env is the call's environment, and the output goes to out and the result's log as a local run's does.
// The caller releases the lease.
// A build with a command runs on the farm before the tier's commands, in the same run.
// A farm that keeps the build of its key starts the run from the tree that build left instead, and the log says so.
// The attempt is bounded by the tier's timeout and the build's, plus request.farmSetup and twice request.farmGrace,
// counted from when the tree has been sent.
// A result with fallback set says nothing ran, so the tier can still run on this machine; it carries no record.
// A toolchain of the run that the farm neither holds nor is provisioned with gives such a result before anything is sent.
// So does a source file of the tier's language that never travels, and a checked-out git submodule.
// So does gathering the run's own dependencies the farm lacks for longer than request.farmDependencies,
// a bound that keeps a stalled fetch from holding the lease.
// Each other language's dependencies are gathered within a bound of the same length of their own.
// A missing one that cannot be sent within it is left out with a warning, and the run goes ahead without it.
// A result with refusal set carries no record either, and the tier runs on neither machine.
// A NuGet package that the farm needs and this machine lacks gives such a result when no restore here fetches it.
// One still missing after a restore that succeeded gives a result with fallback and localOnly set.
// So does a data directory of the tier that cannot be sent, before anything is sent.
// A farm that does not keep the data directories the run sends gives a result with fallback set.
// A result with noVerdict set judged no code.
// Its run gave no result in time, ran short of free space or could not run on the farm.
// Or a build step read a damaged file of the farm's build cache, or a Go toolchain program crashed.
// A tier with `results: junit` has no verdict either when the farm sent no whole JUnit XML file,
// and a file over the farm's size cap is not whole.
// With a whole file, the run's exit code is the one judged from that file and the farm's exit code.
// A run that passed without a test fails when the farm says its .NET project was never restored there.
// The files the run's commands wrote in the farm's tree are copied into the worktree, as a run here leaves them.
// A line names those the farm dropped.
// Another names the files kept home, which the run's tests do not find on the farm.
// One more names the variables of the calling shell that the run is not sent and the tier's files mention.
// A file the run wrote under one of those names is not copied back.
// Neither is one edited in the worktree since the run's tree was sent, which fails a passing run.
func runFarmAttempt(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest, build farmBuildStep, lease farmLease, tree farmTree) tierResult {
	granted := time.Now()
	answer := lease.Answer()

	data, err := tree.Data()
	if err != nil {
		return tierResult{refusal: fmt.Sprintf("gate test: %s cannot run on the farm: %v", tierName(run.number), err)}
	}
	if len(data.Dirs) > 0 && !answer.KeepsData {
		return tierResult{fallback: fmt.Sprintf("the farm machine %s is of an earlier build that knows no %s, so the run would lack those files there; "+
			"way forward: let that machine take this machine's lym", answer.Machine, tierKeyName(tierName(run.number), tierFarmDataLeaf))}
	}
	sentData, err := data.Names(answer.MissingData)
	if err != nil {
		return tierResult{fallback: err.Error()}
	}
	identity, err := tree.Identity()
	if err != nil {
		return tierResult{fallback: err.Error()}
	}
	info, global, err := tree.Excludes()
	if err != nil {
		return tierResult{fallback: err.Error()}
	}
	var staysLocal worktreeStaysLocal
	keptHome, err := tree.KeptHome()
	if err != nil {
		return tierResult{fallback: err.Error(), localOnly: errors.As(err, &staysLocal)}
	}
	onFarm := request
	// The farm runs the commands under its own memory limit, and the tier's own limit holds on this machine alone.
	onFarm.memoryRoom = func(int64) int64 { return answer.MemoryRoomMB << 20 }
	farmRequest, commands, localReason := farmRunRequest(ctx, run, env, onFarm, build, answer.Tree, identity)
	if localReason != "" {
		return tierResult{fallback: localReason, localOnly: true}
	}
	farmRequest.InfoExclude, farmRequest.ExcludesFile = info, global
	farmRequest.SentData = answer.MissingData
	farmRequest.Toolchain, err = tree.Toolchain(ctx)
	switch {
	case errors.As(err, &staysLocal):
		return tierResult{fallback: staysLocal.Error(), localOnly: true}
	case err != nil:
		return tierResult{fallback: fmt.Sprintf("this machine's toolchain for the run is unknown: %v", err)}
	}
	ownMissing, extraGroups := splitMissingDependencies(answer.MissingDependencies)
	dependencyBound := cmp.Or(request.farmDependencies, defaultFarmDependencies)
	dependencyCtx, cancelDependencies := context.WithTimeout(ctx, dependencyBound)
	defer cancelDependencies()
	dependencies, err := tree.Dependencies(dependencyCtx, "", ownMissing)
	switch {
	case err == nil:
	case errors.Is(err, farmcaller.ErrOnlyHere):
		return tierResult{fallback: err.Error(), localOnly: true}
	case ctx.Err() == nil && errors.Is(dependencyCtx.Err(), context.DeadlineExceeded):
		return tierResult{fallback: fmt.Sprintf("gathering the dependencies the farm lacks took longer than %s: %v", dependencyBound, err)}
	case ctx.Err() == nil && errors.Is(err, farmcaller.ErrPackagesLacking):
		// A restore cannot clear every such package, such as one only a deleted project's obj directory still names.
		return tierResult{refusal: fmt.Sprintf("gate test: %s cannot run on the farm: %v; if a restore leaves the refusal standing, "+
			"remove the obj directory that still names the package, then re-run the same command", tierName(run.number), err)}
	default:
		return tierResult{fallback: fmt.Sprintf("the farm lacks dependencies this machine cannot send it: %v", err)}
	}
	farmRequest.DependencyBytes = dependencies.Size()
	sentMissing := ownMissing
	var extraArchives []*farmcaller.DependencyArchive
	for _, group := range extraGroups {
		// A bound of its own, so a stalled fetch of one language costs no other its dependencies.
		groupCtx, cancelGroup := context.WithTimeout(ctx, dependencyBound)
		archive, err := tree.Dependencies(groupCtx, group.language, group.missing)
		cancelGroup()
		if err != nil {
			logger.Warn("gate test: the farm is sent no dependency of a language besides the run's, since this machine cannot send them",
				"tier", tierName(run.number), "language", group.language, "cause", err)
			continue
		}
		extraArchives = append(extraArchives, archive)
		farmRequest.ExtraDependencies = append(farmRequest.ExtraDependencies,
			farmwire.DependencyStream{Language: group.language, Bytes: archive.Size()})
		sentMissing = append(sentMissing, group.missing...)
	}
	delta, err := tree.Delta(answer.Trees)
	if err != nil {
		logger.Warn("gate test: the worktree is sent to the farm whole", "tier", tierName(run.number), "cause", err)
		delta = treeDelta{}
	}
	if len(delta.pack) > farmwire.MaxPackBytes {
		// The farm refuses a pack over its bound, and a request that sends the whole tree carries none.
		logger.Warn("gate test: the worktree is sent to the farm whole, since its pack is over the farm's bound",
			"tier", tierName(run.number), "bytes", len(delta.pack))
		delta = treeDelta{}
	}
	farmRequest.BaseTree, farmRequest.PackBytes, farmRequest.Removed = delta.base, int64(len(delta.pack)), delta.removed
	// The request travels as one frame, so one over the cap could never reach the farm.
	size := encodedBytes(farmRequest)
	if size > farmwire.MaxFrameBytes && delta.base != "" {
		// The removed paths grow with the delta, and a request that sends the whole tree names none.
		delta = treeDelta{}
		farmRequest.BaseTree, farmRequest.PackBytes, farmRequest.Removed = "", 0, nil
		size = encodedBytes(farmRequest)
	}
	if size > farmwire.MaxFrameBytes {
		return tierResult{fallback: fmt.Sprintf("the run request of %d bytes is over the farm's cap of %d bytes", size, farmwire.MaxFrameBytes), localOnly: true}
	}

	var logBuffer bytes.Buffer
	counter, err := newCounter(run.tier.Counter, io.MultiWriter(out, &logBuffer))
	if err != nil {
		return tierResult{refusal: fmt.Sprintf("gate test: %v; way forward: fix the counter of %s with \"lym config gate\" from the prime%s", err, tierName(run.number), roleClause)}
	}
	var results *farmResultsFile
	kind := counterKindOf(run.tier)
	if run.tier.ResultsFormat() == langtable.ResultsJUnit && kind.readInvocation != nil {
		results, err = newFarmResultsFile(run.junitFile)
		if err != nil {
			return tierResult{fallback: err.Error()}
		}
		defer results.discard()
	}
	var joinedTRX *farmResultsFile
	if kind.farmTRX != nil {
		if _, writesTRX := kind.farmTRX(run, request.root); writesTRX {
			joinedTRX, err = newFarmResultsFile("")
			if err != nil {
				return tierResult{fallback: err.Error()}
			}
			defer joinedTRX.discard()
		}
	}
	written := &farmWrittenFiles{}
	slow := &repeatedTests{kind: kind}
	var repeats func(line []byte) bool
	if kind.repeatsRunning != nil {
		repeats = slow.judge
	}
	lastQuiet := ""
	// The processes run on the farm, so the watch names no command lines, only the tests the output tells of.
	quiet := quietWatch(request, tierName(run.number), counter, repeats,
		func([]string) string { return farmTestsClause(slow.latest()) },
		func(line string) { lastQuiet = line }).Over(counter)
	output := farmRunOutput{counter: counter, watched: quiet, results: cmp.Or(results, joinedTRX), written: written}
	tierEnv := slices.Concat(env, renderTierEnv(run.tier))
	envLine, trimpathNote := "", ""
	if len(run.invocations) > 0 {
		envLine = envOverrideLine(tierName(run.number), renderTierEnv(run.tier), request.sessionEnv)
		if run.getsGoNotices(request) {
			trimpathNote = trimpathLine(tierName(run.number), tierEnv)
		}
	}
	if envLine != "" {
		printLine(request.stderr, envLine)
		logBuffer.WriteString(envLine + "\n")
	}
	if trimpathNote != "" {
		logBuffer.WriteString(trimpathNote + "\n")
	}
	keptHomeNote := keptHomeLine(tierName(run.number), answer.Machine, slices.Concat(keptHome, data.KeptHome))
	if keptHomeNote != "" {
		printLine(request.stderr, keptHomeNote)
		logBuffer.WriteString(keptHomeNote + "\n")
	}
	leftOut := mentionedNames(leftOutNames(env, farmRequest.Env, request.root, run.farmSettings), commands, request.root, run.language)
	leftOutNote := unsentEnvLine(tierName(run.number), answer.Machine, leftOut)
	if leftOutNote != "" {
		printLine(request.stderr, leftOutNote)
		logBuffer.WriteString(leftOutNote + "\n")
	}

	timeout := farmTimeout(run, request, build.step)
	allowance := timeout + 2*request.farmGrace + request.farmSetup
	runCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var transfer time.Duration
	dependenciesSent, dataSent := false, false
	sendings := cmp.Or(request.farmSendings, &farmSendings{})
	var sent sentFiles
	sendTree := func(w io.Writer) error {
		sending := time.Now()
		for _, archive := range slices.Concat([]*farmcaller.DependencyArchive{dependencies}, extraArchives) {
			if err := archive.Write(w); err != nil {
				return fmt.Errorf("send the dependencies the farm lacks: %w", err)
			}
		}
		dependenciesSent = true
		if err := data.Write(w, farmRequest.SentData); err != nil {
			return fmt.Errorf("send the tier's data files to the farm: %w", err)
		}
		dataSent = true
		files, err := tree.Write(w, delta)
		if err != nil {
			return fmt.Errorf("send the worktree to the farm: %w", err)
		}
		sent = files
		sendings.add(farmRequest.BuildKey, files)
		transfer = time.Since(sending)
		// The deadline starts here, so the time the tree takes to send never eats into the run's.
		bounded, stopBound := withTimeoutMin(runCtx, allowance, elapsedSinceNow(), time.After)
		context.AfterFunc(bounded, func() {
			stopBound()
			if errors.Is(context.Cause(bounded), errTimeoutMinPassed) {
				cancel(errTimeoutMinPassed)
			}
		})
		// The silence counts from here too, so sending the tree is none.
		quiet.Start()
		return nil
	}

	outputStart := logBuffer.Len()
	result, finished, err := lease.Run(runCtx, farmRequest, sendTree, output)
	quiet.Stop()
	if flushErr := counter.Flush(); flushErr != nil {
		logger.Warn("gate test: could not flush the tier's output", "tier", tierName(run.number), "cause", flushErr)
	}
	lastLine := lastOutputLine(logBuffer.Bytes()[outputStart:])
	resultsWhole := results != nil && results.complete()
	expired := errors.Is(context.Cause(runCtx), errTimeoutMinPassed)
	reused := finished && result.BuildReused && build.step.Command != ""
	builds := 0
	if build.step.Command != "" && !reused {
		builds = 1
	}
	if reused {
		// The farm skipped the build, the first command, and started from the tree an earlier run of the call built.
		commands = commands[1:]
		if log := logBuffer.Bytes(); len(log) > 0 && log[len(log)-1] != '\n' {
			logBuffer.WriteByte('\n')
		}
		logBuffer.WriteString(fmt.Sprintf("gate test: %s on the farm reused the build an earlier run of this call left there\n", tierName(run.number)))
	}

	// noVerdict is why the end of the attempt judges no code, or "" when the farm's result judges it.
	var noVerdict string
	resultsMissing := false
	switch {
	case finished && result.LowFreeSpace:
		noVerdict = "the farm ran short of free space during the run"
	case finished && result.CacheFault != "":
		noVerdict = "a build step read a damaged file of the farm's own build cache: " + result.CacheFault
	case finished && result.Refusal != "":
		noVerdict = "the farm could not run it: " + result.Refusal
	case finished && results != nil && !resultsWhole:
		resultsMissing = true
		noVerdict = fmt.Sprintf("the farm sent back no JUnit XML file of at most %d MiB", farmwire.MaxResultsFileBytes>>20)
		if result.ExitCode != 0 {
			noVerdict += fmt.Sprintf(", and the run exited with code %d", result.ExitCode)
			if lastLine != "" {
				noVerdict += fmt.Sprintf("; the last line of its output: %q", lastLine)
			}
		}
	case finished:
	case expired:
		noVerdict = fmt.Sprintf("the farm sent no result within %s of the tree", allowance)
	case ctx.Err() != nil:
		noVerdict = "the call was cancelled"
	case err != nil:
		// The farm ran nothing, so the tier runs on this machine and the attempt keeps no record.
		return tierResult{fallback: err.Error()}
	default:
		noVerdict = "the farm run ended with no result"
	}

	var farm tierResult
	if noVerdict != "" {
		farm = noVerdictResult(run, request, counter, commands, granted, noVerdict, &logBuffer)
		farm.resultsMissing = resultsMissing && result.ExitCode != 0 && crashSignalOf(result.ExitCode) == "" &&
			!result.TimedOut && result.ProcessCap == "" && result.MemoryCap == "" && len(result.GuardKills) == 0
		farm.failedWithoutResults = resultsMissing && failedOfItsOwn(result, farm.log)
		if finished {
			farm.record.GuardKills = killedBinaries(farmGuardKills(result))
		}
		// A run either bound ended mid-silence names what was quiet, also when it left no results file.
		if lastQuiet != "" && (expired || result.TimedOut) {
			farm.log = append(farm.log, lastQuiet+"\n"...)
			farm.causes = append(farm.causes, lastQuiet)
		}
	} else {
		stops := gaterun.Stops{ProcessCap: result.ProcessCap, MemoryCap: result.MemoryCap, GuardKills: farmGuardKills(result)}
		for _, kill := range stops.GuardKills {
			// The kill's line is in the farm's output; a local guard also prints it here as it kills.
			printLine(request.stderr, kill.Line)
		}
		exit := result.ExitCode
		if results != nil {
			// A tier with a results file runs one invocation at most on the farm.
			exit = kind.readInvocation(counter, results.path, exit, func() bool {
				return holdsTestFile(run.tier, request.root, resolveRunDir(request.root, run.invocations[0].dir))
			})
		}
		if kind.readFarmSkips != nil {
			if line := kind.readFarmSkips(counter, run, joinedTRX, answer.Machine, logBuffer.Bytes()[outputStart:]); line != "" && exit == 0 {
				logBuffer.WriteString(line + "\n")
				printLine(request.stderr, line)
			}
		}
		// The counts of several invocations cannot be told apart, since the farm sends their output as one.
		var causes []string
		if exit == 0 && !result.TimedOut && !stops.Stopped() && len(run.invocations) == 1 {
			dir := resolveRunDir(request.root, run.invocations[0].dir)
			line, fails := judgeEmptyPass(run, run.invocations[0], dir, request.root, counter.Counts().discovered, counter.result(),
				func(string) bool { return result.AskedFileMissing })
			if line != "" {
				logBuffer.WriteString(line + "\n")
				printLine(request.stderr, line)
			}
			if fails {
				exit = gatecore.FailedExit
				causes = append(causes, line)
			}
		}
		var left []invocation
		if !result.AllRan {
			// The farm does not say which command failed, so only the first is known to have run.
			// Each invocation has at most one command there.
			left = run.invocations[min(1, len(run.invocations)):]
		}
		farm = finishTierRun(run, request, counter, tierEnd{
			started: granted, exit: exit, commands: commands, stops: stops, causes: causes,
			timedOut: result.TimedOut, timeout: timeout, trimpathNote: trimpathNote, lastQuiet: lastQuiet, left: left,
			peaks: farmPeaks(run, request, result, builds, len(commands)-builds),
		}, &logBuffer)
		if line := result.StrayFiles; line != "" {
			farm.failOnStrayFiles(request.stderr, line)
		}
		if marker := toolchainCrash(farm); marker != "" {
			logger.Warn("gate test: a Go toolchain program crashed on the farm machine", "tier", runLabel(run), "machine", answer.Machine,
				"toolchain", farmRequest.Toolchain.Version, "marker", marker)
			markToolchainCrash(&farm, request.stderr, runLabel(run), answer.Machine, farmRequest.Toolchain, marker)
		}
	}
	if len(result.CrashReports) > 0 {
		line := fmt.Sprintf("gate test: %s on the farm machine %s: a crashed runtime of the run wrote crash reports, "+
			"copied into the run's output: %s", tierName(run.number), answer.Machine, strings.Join(result.CrashReports, ", "))
		printLine(request.stderr, line)
		farm.log = append(farm.log, line+"\n"...)
		farm.causes = append(farm.causes, line)
	}
	if keptHomeNote != "" {
		farm.notes = append(farm.notes, keptHomeNote)
	}
	if leftOutNote != "" {
		farm.notes = append(farm.notes, leftOutNote)
	}
	if finished {
		base := farmBase{files: []sentFiles{sent}, sendings: sendings}
		if reused {
			// The kept build's tree is one an earlier run was sent, and the farm does not say which.
			base.files = sendings.ofBuild(farmRequest.BuildKey)
		}
		copyBackWritten(&farm, request.stderr, request.root, tierName(run.number), answer.Machine, written, result, keptHome, base)
	}
	farm.record.Host, farm.record.FarmCPUs = answer.Machine, result.CPUs
	farm.record.FarmAlone = finished && answer.Alone
	farm.record.TransferSec = transfer.Seconds()
	farm.farmExtraToolchains, farm.farmBusyShare = result.ExtraToolchains, result.BusyShare
	if dependenciesSent {
		for _, dep := range sentMissing {
			farm.record.SentDependencies = append(farm.record.SentDependencies, dep.Name+"@"+dep.Version)
		}
	}
	if dataSent {
		farm.record.SentData = sentData
	}
	// A run from a kept build dropped the tree it was sent, so its store took none of the pack.
	if finished && !reused {
		farm.sentBase = delta.base
	}
	return farm
}

// farmGuardKills returns the test binaries the farm's memory guard killed in the run of result.
func farmGuardKills(result farmwire.RunResult) []gaterun.GuardKill {
	var kills []gaterun.GuardKill
	for _, kill := range result.GuardKills {
		kills = append(kills, gaterun.GuardKill{Line: kill.Line, Killed: gateslot.GuardKill{
			Binary: kill.Binary, PID: kill.PID, Dir: kill.Dir, Filter: kill.Filter, HeldMB: kill.HeldMB, SlicePressure: kill.SlicePressure,
		}})
	}
	return kills
}

// lastOutputLine returns the last line of output that is not blank, without the space around it.
// It returns "" when every line is blank.
func lastOutputLine(output []byte) string {
	trimmed := bytes.TrimSpace(output)
	return string(bytes.TrimSpace(trimmed[bytes.LastIndexByte(trimmed, '\n')+1:]))
}

// followUpLease is a farmLease whose answer says what its earlier run left on the farm.
// The farm kept the dependencies and data files that run sent, and it lists the tree of that run as held.
type followUpLease struct {
	farmLease
	// sentBase is the base tree the earlier run sent; empty when it sent the whole tree.
	sentBase string
}

// Answer implements farmLease with the lease's first answer, changed in two ways.
// It names no missing dependency or data file, and it lists sentBase as held.
func (l followUpLease) Answer() farmwire.LeaseAnswer {
	answer := l.farmLease.Answer()
	answer.MissingDependencies, answer.MissingData = nil, nil
	if l.sentBase != "" {
		trees := slices.DeleteFunc(slices.Clone(answer.Trees), func(tree string) bool { return tree == l.sentBase })
		answer.Trees = slices.Insert(trees, 0, l.sentBase)
	}
	return answer
}

// encodedBytes returns the length of request as the JSON it travels as.
func encodedBytes(request farmwire.RunRequest) int {
	encoded, err := json.Marshal(request)
	if err != nil {
		panic(err)
	}
	return len(encoded)
}

// goFaultMarkers are the lines the Go runtime prints as a program it runs dies on a fault or a fatal signal.
var goFaultMarkers = []string{
	"unexpected fault address",
	"fatal error: fault",
	"unexpected signal during runtime execution",
	"[signal SIGSEGV",
	"[signal SIGBUS",
	"panic: ",
}

// compilerPanic finds the error the Go compiler reports at a source position when it panicked while compiling there.
// An internal compiler error that names no panic is the compiler's own refusal of the code.
var compilerPanic = regexp.MustCompile(`internal compiler error: [^\n]*\bpanic\b`)

// toolchainFrames are fragments of the stack frames of the Go compiler, linker, assembler and vet tool.
// Their packages are internal to the Go distribution, so no frame of the code under test holds one.
// The vet tool's is the distribution's vendored copy of the analysis packages:
// code under test may import `go/types` and the analysis module itself, whose frames lack the `cmd/vendor/` prefix.
var toolchainFrames = []string{
	"cmd/compile/internal/", "cmd/link/internal/", "cmd/asm/internal/", "cmd/internal/obj",
	"cmd/vendor/golang.org/x/tools/go/analysis/",
}

// toolchainCrash returns the fault marker of a run that failed because a Go toolchain program crashed.
// Such a run failed without timing out and failed no test,
// and its log holds a panic the compiler reports of itself,
// or a Go runtime fault or panic line whose own trace holds a stack frame of the compiler, linker, assembler or vet tool.
// Such a crash on one machine says nothing of the code under test.
// It returns "" for any other result, a test binary's own fault included.
func toolchainCrash(result tierResult) string {
	if result.refusal != "" || result.record.ExitCode == 0 || result.record.TimedOut || result.record.Failed > 0 || len(result.record.Failures) > 0 {
		return ""
	}
	log := string(result.log)
	if panicked := compilerPanic.FindString(log); panicked != "" {
		return panicked
	}
	for _, marker := range goFaultMarkers {
		for offset := 0; ; {
			found := strings.Index(log[offset:], marker)
			if found < 0 {
				break
			}
			start := offset + found
			trace := faultTrace(log[start:])
			if slices.ContainsFunc(toolchainFrames, func(frame string) bool { return strings.Contains(trace, frame) }) {
				return marker
			}
			offset = start + len(marker)
		}
	}
	return ""
}

// faultTrace returns the start of text, up to the first line that opens a package header or a package result.
// A package header is a go build "# " line, and a package result is a go test "FAIL" or "ok" line.
// It returns all of text when no such line follows.
func faultTrace(text string) string {
	end := len(text)
	for _, opener := range []string{"\n# ", "\nFAIL\t", "\nok  "} {
		if at := strings.Index(text, opener); at >= 0 && at < end {
			end = at
		}
	}
	return text[:end]
}

// markToolchainCrash turns farm into a result that judged no code, whose record carries ToolchainCrash and no test count.
// farm is a run of tier on the farm machine machine in which a program of the Go toolchain toolchain crashed.
// An empty toolchain version is the machine's own.
// marker is the crash line its log holds.
// The line naming the machine and the toolchain goes to stderr, the log and the causes.
func markToolchainCrash(farm *tierResult, stderr io.Writer, tier, machine string, toolchain farmwire.Toolchain, marker string) {
	line := fmt.Sprintf("gate test: %s on the farm has no verdict: a Go toolchain program crashed on the farm machine %s under the toolchain %s (%q in its output), "+
		"which one machine alone does not show to be a fault of the code under test", tier, machine, cmp.Or(toolchain.Version, "that machine has on its PATH"), marker)
	printLine(stderr, line)
	farm.log = append(farm.log, line+"\n"...)
	farm.causes = append(farm.causes, line)
	farm.noVerdict = line
	farm.record.Outcome = gateslot.OutcomeNoVerdict
	farm.record.ToolchainCrash = true
	farm.record.Discovered, farm.record.Passed, farm.record.Failed, farm.record.Skipped = 0, 0, 0, 0
	farm.record.Launches, farm.record.PackagePeaks = nil, nil
	farm.record.MissingPeaks = []gateslot.MissingPeaks{{Reason: peakNoVerdict}}
}

// failedOfItsOwn reports whether result holds a failed command that the farm's own state does not explain:
// no crash signal ended it, no guard or cap stopped it, and log holds no resource-shortage marker.
// Nor does log name a dependency the farm lacked.
func failedOfItsOwn(result farmwire.RunResult, log []byte) bool {
	return result.ExitCode != 0 && crashSignalOf(result.ExitCode) == "" && resourceShortage(log) == "" && len(lackedDependencies(string(log))) == 0 &&
		len(result.GuardKills) == 0 && result.ProcessCap == "" && result.MemoryCap == ""
}

// noVerdictResult returns the result of a farm attempt of run that judged no code, for the cause given.
// Its record holds no test count and no failed test, and its exit code is 1, so it never reads as a pass.
// granted is when the attempt's lease was granted, and logBuffer holds the output so far.
func noVerdictResult(run tierRun, request testRequest, counter counter, commands []string, granted time.Time, cause string, logBuffer *bytes.Buffer) tierResult {
	if err := counter.Flush(); err != nil {
		logger.Warn("gate test: could not flush the tier's output", "tier", tierName(run.number), "cause", err)
	}
	line := fmt.Sprintf("gate test: %s on the farm has no verdict: %s", tierName(run.number), cause)
	logBuffer.WriteString(line + "\n")
	printLine(request.stderr, line)
	end := time.Now()
	record := gateslot.RunRecord{
		Tier: run.number, ScopeForm: run.scopeForm, Slots: run.tier.Slots, GuardStep: run.guardStep,
		Command: strings.Join(commands, "; "), Start: granted, End: end, WallSec: end.Sub(granted).Seconds(),
		ExitCode: 1, Outcome: gateslot.OutcomeNoVerdict, Uncounted: run.tier.CountsNoTests(),
		MissingPeaks: []gateslot.MissingPeaks{{Reason: peakNoVerdict}},
	}
	if len(run.invocations) > 0 {
		record.RunDir = resolveRunDir(request.root, run.invocations[0].dir)
	}
	return tierResult{record: record, log: logBuffer.Bytes(), noVerdict: line, causes: []string{line}}
}
