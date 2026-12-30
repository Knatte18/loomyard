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
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/gateslot"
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
	// toolchainOnce guards the one read of the worktree's toolchain, which toolchain and toolchainErr keep.
	toolchainOnce sync.Once
	toolchain     farmwire.Toolchain
	toolchainErr  error
	// dependencyMu guards dependencyBars, which holds why the worktree's dependencies cannot be sent, "" when they can.
	// Its key is the directories and words of the commands the dependencies are for.
	dependencyMu   sync.Mutex
	dependencyBars map[string]string
	// restoreErr is why a restore of the call's projects failed, nil while none has.
	restoreErr error
	// configuredMu guards configured, which holds the reads of configuredDependencies by commandsKey.
	configuredMu sync.Mutex
	configured   map[string]configuredRead
}

// configuredRead is what one restore with the build configurations of a run's commands gave.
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
		if gateslot.HoldsTargets(run.tier.Command) {
			words = append(words, call.targets...)
		}
		commands = append(commands, farmcaller.RunCommand{Dir: resolveRunDir(e.request.root, call.dir), Words: append(words, run.args...)})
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
		_, err := farmcaller.WorktreeDependencies(gateslot.FarmFacts(e.cfg.Languages), language, e.request.root, commands, e.dependencyToolchain(own, language))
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
	ownToolchain := e.dependencyToolchain(own, own)
	commands := e.dependencyCommands(run, own)
	dependencies, err := farmcaller.WorktreeDependencies(facts, own, e.request.root, commands, ownToolchain)
	var unrestored *farmcaller.UnrestoredError
	if errors.As(err, &unrestored) {
		if restoreErr := e.restoreProjects(run, unrestored.Projects); restoreErr != nil {
			// Nothing stops such a restore, so the advice to run it again would not help.
			if errors.Is(restoreErr, farmcaller.ErrRestoreElsewhere) {
				return nil, restoreErr
			}
			return nil, fmt.Errorf("%w, and fix what stops it: %w", unrestored, restoreErr)
		}
		dependencies, err = farmcaller.WorktreeDependencies(facts, own, e.request.root, commands, ownToolchain)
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

// configuredDependencies returns the dependencies that commands need under the build configurations they name.
// commands are those of run.
// It returns none for commands that name no such configuration.
// The call restores once for the runs of the same commands in the same directories.
func (e *execution) configuredDependencies(run tierRun, commands []farmcaller.RunCommand) ([]farmwire.Dependency, error) {
	language := farmLanguage(e.cfg, run.tier)
	configurations := farmcaller.BuildConfigurations(gateslot.FarmFacts(e.cfg.Languages), language, commands)
	if len(configurations) == 0 {
		return nil, nil
	}
	key, reads := commandsKey(commands), e.farmReads.of(language)
	reads.configuredMu.Lock()
	defer reads.configuredMu.Unlock()
	if read, done := reads.configured[key]; done {
		return read.dependencies, read.err
	}
	printLine(e.request.stderr, fmt.Sprintf("gate test: %s restores its projects with the build configuration %s, which tells the packages the farm needs",
		runLabel(run), strings.Join(configurations, ", ")))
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
		Dir: e.request.root, Commands: commands, Env: e.env, Toolchain: e.dependencyToolchain(language, language),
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
// It wraps farmcaller.ErrConfiguredRestore when the projects do not restore with the commands' build configuration.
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
		found, err := farmcaller.WorktreeDependencies(facts, extra, e.request.root, e.dependencyCommands(run, extra), e.dependencyToolchain(own, extra))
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

// worktreeToolchain returns this machine's toolchain of the farm language language as it resolves in the worktree.
// The call reads it once, since its read starts the toolchain's programs.
func (e *execution) worktreeToolchain(language farmwire.Language) (farmwire.Toolchain, error) {
	reads := e.farmReads.of(language)
	reads.toolchainOnce.Do(func() {
		reads.toolchain, _, reads.toolchainErr = farmcaller.CallerToolchain(e.ctx, gateslot.FarmFacts(e.cfg.Languages), language, e.request.root)
	})
	return reads.toolchain, reads.toolchainErr
}

// dependencyToolchain returns the reader of the toolchain that picks the dependencies of language for a run of own.
// It reads the worktree's for own and for a language gate.languages lists.
// A language only gate.farm.toolchains names gets no version.
// So it sends no dependency of a kind that reads the toolchain.
func (e *execution) dependencyToolchain(own, language farmwire.Language) farmcaller.ToolchainReader {
	if language != own && !slices.Contains(e.cfg.TierFarmLanguages(), language) {
		return unversionedToolchain(language)
	}
	return func() (farmwire.Toolchain, error) { return e.worktreeToolchain(language) }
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
	key, reads := commandsKey(commands), e.farmReads.of(language)
	reads.dependencyMu.Lock()
	defer reads.dependencyMu.Unlock()
	cause, read := reads.dependencyBars[key]
	if !read {
		cause = farmcaller.LocalCause(gateslot.FarmFacts(e.cfg.Languages), language, e.request.root, commands, e.dependencyToolchain(language, language))
		if reads.dependencyBars == nil {
			reads.dependencyBars = map[string]string{}
		}
		reads.dependencyBars[key] = cause
	}
	return cause
}
