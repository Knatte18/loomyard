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
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmlisten"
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
	// Delta returns the worktree as the tree of its commit and the files that differ from it.
	// The result is for a farm whose store holds the trees held.
	// An error leaves the worktree to travel whole.
	Delta(held []string) (treeDelta, error)
	// Write writes delta to w: its pack and then a tar stream of its changed files,
	// or the worktree's every file as a tar stream for a delta that names no base tree.
	Write(w io.Writer, delta treeDelta) error
	// Dependencies returns the stream of the dependency cache files of missing, which are of language;
	// an empty language is the run's own.
	// This machine's dependency cache of that language holds them, or for Go `go mod download` fetches them into it.
	Dependencies(ctx context.Context, language farmwire.Language, missing []farmwire.Dependency) (*farmcaller.DependencyArchive, error)
	// Toolchain returns this machine's toolchain as it resolves for the worktree, which the farm's run must use.
	Toolchain(ctx context.Context) (farmwire.Toolchain, error)
}

// treeDelta is the worktree as the tree of its commit and the files that differ.
// The zero treeDelta sends every file of the worktree instead.
type treeDelta struct {
	// base is the tree of the worktree's commit.
	base string
	// pack holds the objects of base that none of the farm's held trees reaches; nil when they reach every one.
	pack []byte
	// changed holds the slash paths of the files that differ from base or that base lacks.
	// removed holds the slash paths of base's files that the worktree lacks.
	changed, removed []string
}

// worktreeTree is the farmTree of the git worktree at root.
type worktreeTree struct {
	root string
	// language is the farm language of the run's tier, whose toolchain and dependencies the worktree sends.
	language farmwire.Language
	// languages is the language table whose farm blocks say how the worktree's toolchain and dependencies are read.
	languages langtable.Table
	// goBinary is the call's own go binary, which finds and fetches Go dependencies.
	goBinary string
	// env is the environment of the toolchain program that finds and fetches dependencies; nil means this process's.
	env []string
	// toolchains returns the reader of the worktree's toolchain of the language given.
	// Nil reads that of the run's own language at each call and gives any other no version.
	toolchains func(language farmwire.Language) farmcaller.ToolchainReader
	// commands returns the commands whose directories name the lock files of the language given that hold for the run.
	// Nil takes those at root.
	commands func(language farmwire.Language) []farmcaller.RunCommand
	// listener names the farm listener's state record, whose toolchains decide whether the worktree's may go to the farm.
	listener farmlisten.Paths
	// fetchRoot is this machine's fetch root, which keeps the dependencies fetched for the farm.
	// Its parent may still hold the retired fetch root, which Dependencies removes before it fetches.
	fetchRoot string
	// build is the build command of the run's language.
	// A toolchain cause names it when the build makes the toolchain's source.
	build string
}

// toolchainStaysLocal is why the farm can run no attempt with the worktree's toolchain, with the way forward.
type toolchainStaysLocal string

// Error implements error.
func (c toolchainStaysLocal) Error() string {
	return string(c)
}

// Identity implements farmTree.
func (t worktreeTree) Identity() (buildvcs.Identity, error) {
	repo := gitrepo.New(t.root)
	revision, err := repo.CurrentSHA()
	if err != nil {
		return buildvcs.Identity{}, fmt.Errorf("read the commit of %s: %w", t.root, err)
	}
	modified, err := repo.HasUncommittedChanges()
	if err != nil {
		return buildvcs.Identity{}, fmt.Errorf("read the changes of %s: %w", t.root, err)
	}
	return buildvcs.Identity{Revision: revision, Modified: modified}, nil
}

// Excludes implements farmTree.
func (t worktreeTree) Excludes() (info, global []string, err error) {
	return gitrepo.New(t.root).ExcludePatterns()
}

// Delta implements farmTree.
func (t worktreeTree) Delta(held []string) (treeDelta, error) {
	repo := gitrepo.New(t.root)
	base, err := repo.HeadTree()
	if err != nil {
		return treeDelta{}, err
	}
	present, err := repo.PresentTrees(held)
	if err != nil {
		return treeDelta{}, err
	}
	pack, err := repo.TreePack(base, present)
	if err != nil {
		return treeDelta{}, err
	}
	changed, removed, err := repo.WorktreeChanges(base)
	if err != nil {
		return treeDelta{}, err
	}
	return treeDelta{base: base, pack: pack, changed: changed, removed: removed}, nil
}

// Write implements farmTree.
func (t worktreeTree) Write(w io.Writer, delta treeDelta) error {
	repo := gitrepo.New(t.root)
	if delta.base == "" {
		return repo.WriteWorktreeTar(w)
	}
	if _, err := w.Write(delta.pack); err != nil {
		return err
	}
	return repo.WriteFilesTar(w, delta.changed)
}

// dependencyHeaderTimeout bounds the wait for a server's response headers to a fetch of a dependency file the farm lacks.
// A caching proxy may hold the headers while it pulls a large file upstream, so the bound allows a few minutes.
const dependencyHeaderTimeout = 3 * time.Minute

// dependencyFetchClient fetches the dependency files the farm lacks.
// A server that sends no response headers within its bound is cut off,
// and a body still arriving is never cut short, so a large download completes.
var dependencyFetchClient = newDependencyFetchClient()

// newDependencyFetchClient returns a client on the default transport that bounds the wait for response headers.
func newDependencyFetchClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = dependencyHeaderTimeout
	return &http.Client{Transport: transport}
}

// Dependencies implements farmTree.
func (t worktreeTree) Dependencies(ctx context.Context, language farmwire.Language, missing []farmwire.Dependency) (*farmcaller.DependencyArchive, error) {
	if language == "" {
		language = t.language
	}
	facts := gateslot.FarmFacts(t.languages)
	program := farmcaller.DependencyProgram(facts, language, t.goBinary)
	toolchain := t.toolchainReader(ctx, language)
	if language == t.language {
		toolchain = func() (farmwire.Toolchain, error) { return t.Toolchain(ctx) }
	}
	if t.fetchRoot != "" {
		retired := filepath.Join(filepath.Dir(t.fetchRoot), lymdirs.FarmRetiredFetchRootName)
		if err := os.RemoveAll(retired); err != nil {
			logger.Warn("gate test: could not remove the retired fetch root of the farm's dependencies", "dir", retired, "cause", err)
		}
	}
	source := farmcaller.DependencySource{
		Language: language, Languages: facts, Program: program, Dir: t.root, Env: t.env, Toolchain: toolchain, FetchRoot: t.fetchRoot,
		Client: dependencyFetchClient,
	}
	if t.commands != nil {
		source.Commands = t.commands(language)
	}
	return source.Archive(ctx, missing)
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

// toolchainReader returns the reader of the worktree's toolchain of language.
func (t worktreeTree) toolchainReader(ctx context.Context, language farmwire.Language) farmcaller.ToolchainReader {
	switch {
	case t.toolchains != nil:
		return t.toolchains(language)
	case language != t.language:
		return unversionedToolchain(language)
	}
	return func() (farmwire.Toolchain, error) {
		toolchain, _, err := farmcaller.CallerToolchain(ctx, gateslot.FarmFacts(t.languages), language, t.root)
		return toolchain, err
	}
}

// Toolchain implements farmTree.
// It returns a toolchainStaysLocal naming why for a toolchain the farm neither holds nor is provisioned with.
// The farm listener's state record names those.
// A record that cannot be read leaves the farm to judge the toolchain.
func (t worktreeTree) Toolchain(ctx context.Context) (farmwire.Toolchain, error) {
	toolchain, err := t.toolchainReader(ctx, t.language)()
	if err != nil {
		return farmwire.Toolchain{}, err
	}
	if t.listener.State == "" {
		return toolchain, nil
	}
	record, found, err := farmlisten.ReadState(t.listener)
	if err != nil || !found {
		return toolchain, nil
	}
	if cause := farmcaller.ToolchainCause(record, gateslot.FarmFacts(t.languages), toolchain, t.build); cause != "" {
		return farmwire.Toolchain{}, toolchainStaysLocal(cause)
	}
	return toolchain, nil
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
		sent = append(sent, farmwire.TierCommand{Line: build.step.Command, Dir: farmDir, Env: buildEnv})
	}
	kind, format := counterKindOf(run.tier), run.tier.ResultsFormat()
	const farmResultsFile = `"$` + farmwire.JUnitFileEnv + `"`
	var resultsWords []string
	var resultsConfig *farmwire.ResultsConfig
	switch {
	case format == langtable.ResultsJUnit && kind.farmResults != nil:
		words, config := kind.farmResults()
		resultsWords, resultsConfig = words, &config
	case format == langtable.ResultsJUnit && kind.resultsWords != nil:
		resultsWords = kind.resultsWords(farmResultsFile)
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
		own := gateShellText{argsFront: strings.Join(gateWords, " "), resultsFile: farmResultsFile}
		for _, step := range invocationSteps(ctx, run, invocation, dir, nil, env, commandEnv, request) {
			command, err := renderTierCommand(step.number, step.tier, step.targets, step.testTargets, invocation.terms, own, run.args)
			if err != nil {
				return farmwire.RunRequest{}, nil, err.Error()
			}
			commands = append(commands, command)
			sent = append(sent, farmwire.TierCommand{Line: command, Dir: farmDir})
		}
	}
	return farmwire.RunRequest{
		Tier:             tierName(run.number),
		Commands:         sent,
		Env:              sentEnv,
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
		ResultsFormat:    format.String(),
		ResultsConfig:    resultsConfig,
		MeasuresLoad:     run.measuresLoad,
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

// farmEnv returns env as a farm command gets it.
// It sends the last entry of each name in gateSet, whatever session holds.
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
		if slices.Contains(gateSet, name) {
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
// A worktree toolchain the farm neither holds nor is provisioned with gives such a result before anything is sent.
// So does gathering the run's own dependencies the farm lacks for longer than request.farmDependencies,
// a bound that keeps a stalled fetch from holding the lease.
// Each other language's dependencies are gathered within a bound of the same length of their own.
// A missing one that cannot be sent within it is left out with a warning, and the run goes ahead without it.
// A result with refusal set carries no record either, and the tier runs on neither machine.
// A NuGet package that the farm needs and this machine lacks gives such a result.
// A result with noVerdict set judged no code.
// Its run gave no result in time, ran short of free space or could not run on the farm.
// Or a build step read a damaged file of the farm's build cache, or a Go toolchain program crashed.
// A tier with `results: junit` has no verdict either when the farm sent no whole JUnit XML file,
// and a file over the farm's size cap is not whole.
// With a whole file, the run's exit code is the one judged from that file and the farm's exit code.
// The files the run's commands wrote in the farm's tree are copied into the worktree, as a run here leaves them.
// A line names those the farm dropped.
func runFarmAttempt(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest, build farmBuildStep, lease farmLease, tree farmTree) tierResult {
	granted := time.Now()
	answer := lease.Answer()

	identity, err := tree.Identity()
	if err != nil {
		return tierResult{fallback: err.Error()}
	}
	info, global, err := tree.Excludes()
	if err != nil {
		return tierResult{fallback: err.Error()}
	}
	farmRequest, commands, localReason := farmRunRequest(ctx, run, env, request, build, answer.Tree, identity)
	if localReason != "" {
		return tierResult{fallback: localReason, localOnly: true}
	}
	farmRequest.InfoExclude, farmRequest.ExcludesFile = info, global
	farmRequest.Toolchain, err = tree.Toolchain(ctx)
	var staysLocal toolchainStaysLocal
	switch {
	case errors.As(err, &staysLocal):
		return tierResult{fallback: staysLocal.Error(), localOnly: true}
	case err != nil:
		return tierResult{fallback: fmt.Sprintf("this machine's toolchain for the worktree is unknown: %v", err)}
	}
	ownMissing, extraGroups := splitMissingDependencies(answer.MissingDependencies)
	dependencyBound := cmp.Or(request.farmDependencies, defaultFarmDependencies)
	dependencyCtx, cancelDependencies := context.WithTimeout(ctx, dependencyBound)
	defer cancelDependencies()
	dependencies, err := tree.Dependencies(dependencyCtx, "", ownMissing)
	if errors.Is(err, farmcaller.ErrPackagesLacking) {
		// A restore cannot clear every such package, such as one only a deleted project's obj directory still names.
		return tierResult{refusal: fmt.Sprintf("gate test: %s cannot run on the farm: %v; if a restore leaves the refusal standing, "+
			"remove the obj directory that still names the package, then re-run the same command", tierName(run.number), err)}
	}
	if err != nil && ctx.Err() == nil && errors.Is(dependencyCtx.Err(), context.DeadlineExceeded) {
		return tierResult{fallback: fmt.Sprintf("gathering the dependencies the farm lacks took longer than %s: %v", dependencyBound, err)}
	}
	if err != nil {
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
	output := farmRunOutput{counter: counter, watched: quiet, results: results, written: written}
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

	timeout := farmTimeout(run, request, build.step)
	allowance := timeout + 2*request.farmGrace + request.farmSetup
	runCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var transfer time.Duration
	dependenciesSent := false
	sendTree := func(w io.Writer) error {
		sending := time.Now()
		for _, archive := range slices.Concat([]*farmcaller.DependencyArchive{dependencies}, extraArchives) {
			if err := archive.Write(w); err != nil {
				return fmt.Errorf("send the dependencies the farm lacks: %w", err)
			}
		}
		dependenciesSent = true
		if err := tree.Write(w, delta); err != nil {
			return fmt.Errorf("send the worktree to the farm: %w", err)
		}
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
			exit = kind.readInvocation(counter, results.path, exit)
		}
		farm = finishTierRun(run, request, counter, tierEnd{
			started: granted, exit: exit, commands: commands, stops: stops,
			timedOut: result.TimedOut, timeout: timeout, trimpathNote: trimpathNote, lastQuiet: lastQuiet,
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
	if finished {
		copyBackWritten(&farm, request.stderr, request.root, tierName(run.number), answer.Machine, written, result)
	}
	farm.record.Host, farm.record.FarmCPUs = answer.Machine, result.CPUs
	farm.record.TransferSec = transfer.Seconds()
	farm.farmExtraToolchains, farm.farmBusyShare = result.ExtraToolchains, result.BusyShare
	if dependenciesSent {
		for _, dep := range sentMissing {
			farm.record.SentDependencies = append(farm.record.SentDependencies, dep.Name+"@"+dep.Version)
		}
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
// The farm kept the dependencies that run sent, and it lists the tree of that run as held.
type followUpLease struct {
	farmLease
	// sentBase is the base tree the earlier run sent; empty when it sent the whole tree.
	sentBase string
}

// Answer implements farmLease with the lease's first answer, changed in two ways.
// It names no missing dependency, and it lists sentBase as held.
func (l followUpLease) Answer() farmwire.LeaseAnswer {
	answer := l.farmLease.Answer()
	answer.MissingDependencies = nil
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
	farm.record.Launches = nil
}

// failedOfItsOwn reports whether result holds a failed command that the farm's own state does not explain:
// no crash signal ended it, log holds no resource-shortage marker, and no guard or cap stopped it.
func failedOfItsOwn(result farmwire.RunResult, log []byte) bool {
	return result.ExitCode != 0 && crashSignalOf(result.ExitCode) == "" && resourceShortage(log) == "" &&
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
	}
	if len(run.invocations) > 0 {
		record.RunDir = resolveRunDir(request.root, run.invocations[0].dir)
	}
	return tierResult{record: record, log: logBuffer.Bytes(), noVerdict: line, causes: []string{line}}
}
