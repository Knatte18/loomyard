// farmlanguage.go reads what a tier's language decides of its farm run:
// the toolchain and the dependencies the worktree names in it, and those of the hub's other languages beside them.
// Each language is read apart, so one that cannot be read keeps no tier of another here.

package gatecli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmwire"
)

// farmReads holds what a call has read for the farm: of its worktree by farm language, and of data directories by tier.
// The zero value has read nothing and is ready for use, also by several goroutines at once.
type farmReads struct {
	// mu guards the maps, and not what their values hold.
	mu         sync.Mutex
	byLanguage map[farmwire.Language]*languageReads
	dataByTier map[int]*dataReads
}

// languageReads holds what a call has read of its worktree for one farm language.
type languageReads struct {
	// toolchainMu guards toolchains, which holds the one read of this machine's toolchain in each directory.
	toolchainMu sync.Mutex
	toolchains  map[string]toolchainRead
	// readToolchain returns this machine's toolchain as it resolves in dir; nil starts the toolchain's own programs.
	readToolchain func(dir string) (farmwire.Toolchain, error)
	// dependencyMu guards dependencyBars and ignoredLockBars.
	// The first holds why the worktree's dependencies cannot be sent.
	// The second holds why an ignored lock file keeps a run here.
	// Each holds "" when there is no cause.
	// Their key is the directories and words of the commands the dependencies are for.
	dependencyMu    sync.Mutex
	dependencyBars  map[string]string
	ignoredLockBars map[string]string
	// restoreErr is why a restore of the call's projects failed, nil while none has.
	restoreErr error
	// restored holds the projects the call has restored.
	restored farmcaller.RestoreRecord
	// configuredMu guards configured, which holds the reads of configuredDependencies by commandsKey.
	configuredMu sync.Mutex
	configured   map[string]configuredRead
}

// toolchainRead is what one read of this machine's toolchain in a directory gave.
type toolchainRead struct {
	toolchain farmwire.Toolchain
	err       error
}

// configuredRead is what the restores with the build configurations and properties of a run's commands gave.
type configuredRead struct {
	dependencies []farmwire.Dependency
	err          error
}

// of returns the reads of language, the same ones at every call.
func (r *farmReads) of(language farmwire.Language) *languageReads {
	r.mu.Lock()
	defer r.mu.Unlock()
	reads, found := r.byLanguage[language]
	if !found {
		if r.byLanguage == nil {
			r.byLanguage = map[farmwire.Language]*languageReads{}
		}
		reads = &languageReads{}
		r.byLanguage[language] = reads
	}
	return reads
}

// restoredProjects returns the record of the projects of language that the call has restored.
func (e *execution) restoredProjects(language farmwire.Language) *farmcaller.RestoreRecord {
	return &e.farmReads.of(language).restored
}

// farmLanguage returns the language of the farm runs of tier, which the tier's language row names.
// It is empty for a row whose runs the farm does not take.
func farmLanguage(cfg gateslot.Config, tier gateslot.Tier) farmwire.Language {
	return farmwire.Language(cfg.LanguageOf(tier).Gate.FarmLanguage)
}

// farmLanguageBuildLine returns the POSIX shell line of the first build step of the hub's rows of a farm language.
// It is empty when no such row has a build.
// anchorRel is the hub's anchor directory relative to a worktree root.
// from is the directory the user runs the line in, relative to the worktree root too.
func farmLanguageBuildLine(cfg gateslot.Config, language farmwire.Language, anchorRel, from string) string {
	for _, name := range cfg.HubLanguages() {
		row, _ := cfg.Languages.Lookup(name)
		if farmwire.Language(row.Gate.FarmLanguage) != language {
			continue
		}
		if line := languageBuildLine(cfg, name, anchorRel, from); line != "" {
			return line
		}
	}
	return ""
}

// leaseRequest returns the request for the slots of run on a farm, which names dependencies.
// It lists the data directories of run's tier, or none when they cannot be read.
func (e *execution) leaseRequest(run tierRun, dependencies []farmwire.Dependency) farmwire.LeaseRequest {
	// The run may still go to this machine, where it reads the directories itself, so their error is the attempt's to give.
	data, _ := e.farmData(run)
	return farmwire.LeaseRequest{
		Slots: run.tier.Slots, Worktree: e.request.root, Tier: tierName(run.number),
		Language: farmLanguage(e.cfg, run.tier), Row: e.cfg.LanguageOf(run.tier).Name,
		Dependencies: dependencies, Storage: e.cfg.Farm.Storage, Data: data.Dirs,
	}
}

// leaseRequestBytes returns the length of run's lease request naming dependencies, as the JSON it travels as.
func (e *execution) leaseRequestBytes(run tierRun, dependencies []farmwire.Dependency) int {
	encoded, err := json.Marshal(e.leaseRequest(run, dependencies))
	if err != nil {
		panic(err)
	}
	return len(encoded)
}

// farmCommands returns the commands a farm run of run starts: its tier's build when it runs one, then one per invocation.
func (e *execution) farmCommands(run tierRun) []farmcaller.RunCommand {
	var commands []farmcaller.RunCommand
	if build := e.farmBuild(run).step; build.Command != "" {
		commands = append(commands, farmcaller.RunCommand{Dir: resolveRunDir(e.request.root, build.Dir), Words: commandWords(build.Command)})
	}
	for _, call := range run.invocations {
		words := commandWords(run.tier.Command)
		shellText := len(words)
		if gateslot.HoldsTargets(run.tier.Command) {
			words = append(words, call.targets...)
		}
		words = append(words, run.args...)
		commands = append(commands, farmcaller.RunCommand{
			Dir: resolveRunDir(e.request.root, call.dir), Words: words, RawWords: len(words) - shellText,
		})
	}
	return commands
}

// dependencyCommands returns the commands that tell which dependencies of the farm language language run needs.
// For the language of run's own tier they are the commands a farm run of run starts.
// For another they name the directories the hub's tiers of that language and their builds run in, and no words.
// Run's own commands do not tell what its tests need of another language.
// A tier of another language whose dependencies cannot be read is left out with a warning,
// so it takes none from the other tiers;
// when that holds for every tier of the language, all of them are named.
// It returns none for a language no tier is of.
func (e *execution) dependencyCommands(run tierRun, language farmwire.Language) []farmcaller.RunCommand {
	own := farmLanguage(e.cfg, run.tier)
	if language == own {
		return e.farmCommands(run)
	}
	keys := slices.DeleteFunc(slices.Sorted(maps.Keys(e.cfg.Tiers)), func(key string) bool {
		return farmLanguage(e.cfg, e.cfg.Tiers[key]) != language
	})
	var all []farmcaller.RunCommand
	byTier := make([][]farmcaller.RunCommand, len(keys))
	for i, key := range keys {
		tier := e.cfg.Tiers[key]
		byTier[i] = []farmcaller.RunCommand{{Dir: resolveRunDir(e.request.root, tier.Dir)}}
		if build := e.cfg.BuildOf(tier); build.Command != "" {
			byTier[i] = append(byTier[i], farmcaller.RunCommand{Dir: resolveRunDir(e.request.root, build.Dir)})
		}
		all = append(all, byTier[i]...)
	}
	// A cause that keeps a run of the language here is none, since it may leave the dependencies to read and send.
	// Nor is a missing restore.
	cause := func(commands []farmcaller.RunCommand) string {
		_, err := farmcaller.WorktreeDependencies(gateslot.FarmFacts(e.cfg.Languages), language, e.request.root, commands,
			e.dependencyToolchain(run, language), e.restoredProjects(language))
		var unrestored *farmcaller.UnrestoredError
		if err == nil || errors.As(err, &unrestored) {
			return ""
		}
		return err.Error()
	}
	// A tier with no lock file has a cause on its own and none beside a tier that has one, so ask for all first.
	if cause(all) == "" {
		return all
	}
	var sendable []farmcaller.RunCommand
	for i, key := range keys {
		if why := cause(byTier[i]); why != "" {
			logger.Warn("gate test: the farm run gets no dependency of a tier of a language besides its own", "tier", key, "language", language, "cause", why)
			continue
		}
		sendable = append(sendable, byTier[i]...)
	}
	// No commands would stand for the lock at the worktree root.
	if len(sendable) == 0 {
		return all
	}
	return sendable
}

// commandWords returns the words of command, split at spaces, without its placeholders.
func commandWords(command string) []string {
	return slices.DeleteFunc(strings.Fields(command), func(word string) bool {
		return strings.HasPrefix(word, "{") && strings.HasSuffix(word, "}")
	})
}

// ownDependencies returns the dependencies of the language of run's tier that the worktree names for the commands of run.
// It first restores the projects those commands reach whose dependencies no file names yet.
// Its errors are those of farmDependencies.
func (e *execution) ownDependencies(run tierRun) ([]farmwire.Dependency, error) {
	own := farmLanguage(e.cfg, run.tier)
	facts := gateslot.FarmFacts(e.cfg.Languages)
	ownToolchain := e.dependencyToolchain(run, own)
	commands := e.dependencyCommands(run, own)
	restored := e.restoredProjects(own)
	dependencies, err := farmcaller.WorktreeDependencies(facts, own, e.request.root, commands, ownToolchain, restored)
	var unrestored *farmcaller.UnrestoredError
	if errors.As(err, &unrestored) {
		if restoreErr := e.restoreProjects(run, unrestored.Projects); restoreErr != nil {
			// Nothing stops such a restore, so the advice to run it again would not help.
			if errors.Is(restoreErr, farmcaller.ErrRestoreElsewhere) {
				return nil, restoreErr
			}
			return nil, fmt.Errorf("%w, and fix what stops it: %w", unrestored, restoreErr)
		}
		dependencies, err = farmcaller.WorktreeDependencies(facts, own, e.request.root, commands, ownToolchain, restored)
	}
	if err != nil {
		return nil, err
	}
	configured, err := e.configuredDependencies(run, commands)
	if err != nil {
		return nil, err
	}
	for _, dep := range configured {
		if !slices.ContainsFunc(dependencies, func(named farmwire.Dependency) bool {
			return strings.EqualFold(named.Name, dep.Name) && strings.EqualFold(named.Version, dep.Version)
		}) {
			dependencies = append(dependencies, dep)
		}
	}
	return dependencies, nil
}

// configuredDependencies returns the dependencies that commands need under the MSBuild properties they set.
// A build configuration is one such property.
// commands are those of run.
// It returns none for commands that set none.
// The call restores once for the runs of the same commands in the same directories.
func (e *execution) configuredDependencies(run tierRun, commands []farmcaller.RunCommand) ([]farmwire.Dependency, error) {
	language := farmLanguage(e.cfg, run.tier)
	optionSets := farmcaller.RestoreOptions(gateslot.FarmFacts(e.cfg.Languages), language, commands)
	if len(optionSets) == 0 {
		return nil, nil
	}
	written := make([]string, len(optionSets))
	for i, options := range optionSets {
		written[i] = strings.Join(options, " ")
	}
	key, reads := commandsKey(commands), e.farmReads.of(language)
	reads.configuredMu.Lock()
	defer reads.configuredMu.Unlock()
	if read, done := reads.configured[key]; done {
		return read.dependencies, read.err
	}
	printLine(e.request.stderr, fmt.Sprintf("gate test: %s restores its projects with %s, which tells the packages the farm needs",
		runLabel(run), strings.Join(written, ", then with ")))
	bound := cmp.Or(e.request.farmDependencies, defaultFarmDependencies)
	ctx, cancel := context.WithTimeout(e.ctx, bound)
	defer cancel()
	dependencies, err := e.dependencySource(run, commands).ConfiguredDependencies(ctx)
	// A cancelled call says nothing of the restore.
	if e.ctx.Err() != nil {
		return nil, e.ctx.Err()
	}
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("the restore took longer than %s: %w", bound, err)
	}
	if reads.configured == nil {
		reads.configured = map[string]configuredRead{}
	}
	reads.configured[key] = configuredRead{dependencies: dependencies, err: err}
	return dependencies, err
}

// dependencySource returns this machine's source of the dependencies of the language of run's tier.
// commands are those of run.
func (e *execution) dependencySource(run tierRun, commands []farmcaller.RunCommand) farmcaller.DependencySource {
	language, facts := farmLanguage(e.cfg, run.tier), gateslot.FarmFacts(e.cfg.Languages)
	return farmcaller.DependencySource{
		Language: language, Languages: facts, Program: farmcaller.DependencyProgram(facts, language, e.request.goBinary),
		Dir: e.request.root, Commands: commands, Env: e.env, Toolchain: e.dependencyToolchain(run, language),
		Restored: e.restoredProjects(language),
	}
}

// commandsKey returns a key that commands of the same words in the same directories share.
func commandsKey(commands []farmcaller.RunCommand) string {
	lines := make([]string, len(commands))
	for i, command := range commands {
		lines[i] = command.Dir + "\t" + strings.Join(command.Words, " ")
	}
	return strings.Join(lines, "\n")
}

// farmDependencies returns the dependencies a farm request for run carries.
// They are those of its tier's language that the worktree names for the commands of run.
// It first restores the projects those commands reach whose dependencies no file names yet.
// It adds the dependencies of each other farm language of the hub, each naming its language.
// An error says why the run cannot go to the farm.
// It holds a *farmcaller.UnrestoredError when the worktree still lacks a restore.
// It wraps farmcaller.ErrRestoreElsewhere when a restore wrote its result away from its project.
// It wraps farmcaller.ErrConfiguredRestore when the projects do not restore with the commands' properties.
// It wraps farmcaller.ErrOnlyHere when no farm could restore them.
// It wraps errOverFrameCap when the request naming the dependencies and the tier's data files is over the frame cap.
// Another language's that cannot be read are left out with a warning.
// So are those of a language gate.farm.toolchains does not name, when they take the request over the frame cap.
func (e *execution) farmDependencies(run tierRun) ([]farmwire.Dependency, error) {
	dependencies, err := e.ownDependencies(run)
	if err != nil {
		return nil, err
	}
	own, facts := farmLanguage(e.cfg, run.tier), gateslot.FarmFacts(e.cfg.Languages)
	// The listed languages come first, so no unlisted one takes the room under the cap that they need.
	var listed, unlisted []farmwire.Language
	for _, language := range e.cfg.FarmLanguages() {
		switch {
		case language == own:
		case slices.Contains(e.cfg.Farm.Toolchains, string(language)):
			listed = append(listed, language)
		default:
			unlisted = append(unlisted, language)
		}
	}
	for _, extra := range slices.Concat(listed, unlisted) {
		found, err := farmcaller.WorktreeDependencies(facts, extra, e.request.root, e.dependencyCommands(run, extra),
			e.dependencyToolchain(run, extra), e.restoredProjects(extra))
		if err != nil {
			logger.Warn("gate test: the farm run gets no dependency of a language besides its tier's", "tier", runLabel(run), "language", extra, "cause", err)
			continue
		}
		all := slices.Clone(dependencies)
		for _, dep := range found {
			dep.Language = extra
			all = append(all, dep)
		}
		if !slices.Contains(listed, extra) && e.leaseRequestBytes(run, all) > farmwire.MaxFrameBytes {
			logger.Warn("gate test: the farm run gets no dependency of a language besides its tier's, since the request naming them is over the farm's cap",
				"tier", runLabel(run), "language", extra, "dependencies", len(found))
			continue
		}
		dependencies = all
	}
	// The listener relays the request to the farm as one frame.
	if size := e.leaseRequestBytes(run, dependencies); size > farmwire.MaxFrameBytes {
		files := ""
		if len(run.tier.FarmData) > 0 {
			files = " and the files of " + tierKeyName(tierName(run.number), tierFarmDataLeaf)
		}
		return nil, fmt.Errorf("the lease request naming the %d dependencies of the worktree%s takes %d bytes, %w of %d bytes",
			len(dependencies), files, size, errOverFrameCap, farmwire.MaxFrameBytes)
	}
	return dependencies, nil
}

// restoreProjects restores projects, project files of the language of run's tier, on this machine and says so for run.
// It is bounded as the gathering of the dependencies the farm lacks is.
// Once a restore of that language has failed in the call, it returns that failure and restores nothing.
func (e *execution) restoreProjects(run tierRun, projects []string) error {
	language := farmLanguage(e.cfg, run.tier)
	reads := e.farmReads.of(language)
	if reads.restoreErr != nil {
		return reads.restoreErr
	}
	printLine(e.request.stderr, fmt.Sprintf("gate test: %s first restores the projects whose packages no file names yet: %s",
		runLabel(run), strings.Join(projects, ", ")))
	bound := cmp.Or(e.request.farmDependencies, defaultFarmDependencies)
	ctx, cancel := context.WithTimeout(e.ctx, bound)
	defer cancel()
	err := e.dependencySource(run, e.dependencyCommands(run, language)).RestoreProjects(ctx, projects)
	// A cancelled call says nothing of the restore.
	if err == nil || e.ctx.Err() != nil {
		return err
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("the restore took longer than %s: %w", bound, err)
	}
	reads.restoreErr = err
	return err
}

// toolchainIn returns this machine's toolchain of the farm language language as it resolves in the directory dir.
// The call reads it once per directory, since its read starts the toolchain's programs.
func (e *execution) toolchainIn(language farmwire.Language, dir string) (farmwire.Toolchain, error) {
	reads := e.farmReads.of(language)
	reads.toolchainMu.Lock()
	defer reads.toolchainMu.Unlock()
	dir = filepath.Clean(dir)
	if read, done := reads.toolchains[dir]; done {
		return read.toolchain, read.err
	}
	var read toolchainRead
	if reads.readToolchain != nil {
		read.toolchain, read.err = reads.readToolchain(dir)
	} else {
		read.toolchain, _, read.err = farmcaller.CallerToolchain(e.ctx, gateslot.FarmFacts(e.cfg.Languages), language, dir)
	}
	if reads.toolchains == nil {
		reads.toolchains = map[string]toolchainRead{}
	}
	reads.toolchains[dir] = read
	return read.toolchain, read.err
}

// runToolchain returns this machine's toolchain of the language of run's tier, as it resolves where run's commands run.
// A folder may pin its own, as with a rust-toolchain.toml or a global.json.
// An error says why run stays on this machine, with the way forward:
// the toolchain of a command's directory cannot be read, or two commands resolve different ones.
func (e *execution) runToolchain(run tierRun) (farmwire.Toolchain, error) {
	language, root := farmLanguage(e.cfg, run.tier), e.request.root
	commands := e.farmCommands(run)
	if len(commands) == 0 {
		commands = []farmcaller.RunCommand{{Dir: root}}
	}
	var toolchain farmwire.Toolchain
	for i, command := range commands {
		read, err := e.toolchainIn(language, command.Dir)
		if err != nil {
			// The cause says to run the build in the command's folder, so its line starts from there.
			folder, inside := folderInWorktree(root, command.Dir)
			if !inside {
				folder = "."
			}
			build := languageBuildLine(e.cfg, e.cfg.LanguageOf(run.tier).Name, e.location.AnchorRel, folder)
			return farmwire.Toolchain{}, errors.New(farmcaller.UnreadToolchainCause(
				gateslot.FarmFacts(e.cfg.Languages), language, worktreePlace(root, command.Dir), build, err))
		}
		if i == 0 {
			toolchain = read
		}
		if read != toolchain {
			return farmwire.Toolchain{}, fmt.Errorf("the run's commands resolve two %s toolchains, %s in %s and %s in %s, and a farm run has one; "+
				"way forward: make both resolve the same version, or run the tier and its build in one folder",
				language, toolchain.Version, worktreePlace(root, commands[0].Dir), read.Version, worktreePlace(root, command.Dir))
		}
	}
	return toolchain, nil
}

// folderInWorktree returns the slash path of dir relative to the worktree at root.
// It reports false for a dir outside the worktree.
func folderInWorktree(root, dir string) (string, bool) {
	relative, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(relative) {
		return "", false
	}
	return filepath.ToSlash(relative), true
}

// worktreePlace returns the phrase by which a cause names the directory dir of the worktree at root.
func worktreePlace(root, dir string) string {
	folder, inside := folderInWorktree(root, dir)
	switch {
	case !inside:
		return "the directory " + dir
	case folder == ".":
		return "the worktree " + root
	}
	return "the folder " + folder + " of the worktree " + root
}

// dependencyToolchain returns the reader of the toolchain that picks the dependencies of language for run.
// For the language of run's tier it is the one run's commands resolve.
// For another that gate.languages lists it is the one that resolves at the worktree's root.
// A language only gate.farm.toolchains names gets no version.
// So it sends no dependency of a kind that reads the toolchain.
func (e *execution) dependencyToolchain(run tierRun, language farmwire.Language) farmcaller.ToolchainReader {
	if language == farmLanguage(e.cfg, run.tier) {
		return func() (farmwire.Toolchain, error) { return e.runToolchain(run) }
	}
	if !slices.Contains(e.cfg.TierFarmLanguages(), language) {
		return unversionedToolchain(language)
	}
	return func() (farmwire.Toolchain, error) { return e.toolchainIn(language, e.request.root) }
}

// unversionedToolchain returns the reader of a toolchain of language with no version.
func unversionedToolchain(language farmwire.Language) farmcaller.ToolchainReader {
	return func() (farmwire.Toolchain, error) { return farmwire.Toolchain{Language: language}, nil }
}

// dependencyCause returns why the dependencies run needs of its tier's farm language cannot be sent to a farm.
// It returns "" when they can, and the call reads it once for the runs of the same commands in the same directories.
func (e *execution) dependencyCause(run tierRun) string {
	language := farmLanguage(e.cfg, run.tier)
	commands := e.dependencyCommands(run, language)
	reads := e.farmReads.of(language)
	return reads.causeOnce(&reads.dependencyBars, commandsKey(commands), func() string {
		return farmcaller.LocalCause(gateslot.FarmFacts(e.cfg.Languages), language, e.request.root, commands, e.dependencyToolchain(run, language))
	})
}

// ignoredLockCause returns why run stays here when git ignores a lock file that picks its dependencies.
// A farm is sent no ignored file, so its build would run without the lock.
// It returns "" when each lock file the run reads is sent.
// The call reads it once for the runs of the same commands in the same directories.
func (e *execution) ignoredLockCause(run tierRun) string {
	language := farmLanguage(e.cfg, run.tier)
	commands := e.dependencyCommands(run, language)
	reads := e.farmReads.of(language)
	return reads.causeOnce(&reads.ignoredLockBars, commandsKey(commands), func() string {
		return e.readIgnoredLockCause(language, commands)
	})
}

// causeOnce returns the cause causes holds under key, and reads and keeps it there when it holds none.
// causes is one of the maps dependencyMu guards.
func (r *languageReads) causeOnce(causes *map[string]string, key string, read func() string) string {
	r.dependencyMu.Lock()
	defer r.dependencyMu.Unlock()
	cause, held := (*causes)[key]
	if !held {
		cause = read()
		if *causes == nil {
			*causes = map[string]string{}
		}
		(*causes)[key] = cause
	}
	return cause
}

// readIgnoredLockCause returns why a run of commands stays here when git ignores a lock file it reads, "" when none is.
func (e *execution) readIgnoredLockCause(language farmwire.Language, commands []farmcaller.RunCommand) string {
	root := e.request.root
	locks, err := farmcaller.LockFiles(gateslot.FarmFacts(e.cfg.Languages), language, root, commands)
	if err != nil {
		return err.Error()
	}
	if len(locks) == 0 {
		return ""
	}
	ignored, err := gitrepo.New(root).IgnoredPaths(locks, gitrepo.IgnoreQuery{})
	if err != nil {
		return fmt.Sprintf("git does not tell whether it ignores a lock file the run reads (%s): %v", quotedList(locks), err)
	}
	if len(ignored) == 0 {
		return ""
	}
	return fmt.Sprintf("the run reads a lock file that a farm is not sent, since .gitignore or another exclude file of git's names it: %s; "+
		"way forward: take it out of .gitignore, and the tier can go to the farm", quotedList(ignored))
}
