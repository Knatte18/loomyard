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
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmwire"
)

// farmReads holds what a call has read of its worktree for the farm, by farm language.
// The zero value has read nothing and is ready for use, also by several goroutines at once.
type farmReads struct {
	mu         sync.Mutex
	byLanguage map[farmwire.Language]*languageReads
}

// languageReads holds what a call has read of its worktree for one farm language.
type languageReads struct {
	// toolchainOnce guards the one read of the worktree's toolchain, which toolchain and toolchainErr keep.
	toolchainOnce sync.Once
	toolchain     farmwire.Toolchain
	toolchainErr  error
	// dependencyOnce guards the one read of why the worktree's dependencies cannot be sent, which dependencyBar keeps.
	dependencyOnce sync.Once
	dependencyBar  string
	// restoreErr is why a restore of the call's projects failed, nil while none has.
	restoreErr error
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
func (e *execution) leaseRequest(run tierRun, dependencies []farmwire.Dependency) farmwire.LeaseRequest {
	return farmwire.LeaseRequest{
		Slots: run.tier.Slots, Worktree: e.request.root, Tier: tierName(run.number),
		Language: farmLanguage(e.cfg, run.tier), Row: e.cfg.LanguageOf(run.tier).Name,
		Dependencies: dependencies, Storage: e.cfg.Farm.Storage,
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

// commandWords returns the words of command, split at spaces, without its placeholders.
func commandWords(command string) []string {
	return slices.DeleteFunc(strings.Fields(command), func(word string) bool {
		return strings.HasPrefix(word, "{") && strings.HasSuffix(word, "}")
	})
}

// farmDependencies returns the dependencies a farm request for run carries.
// They are those of its tier's language that the worktree names for the commands of run.
// It first restores the projects those commands reach whose dependencies no file names yet.
// It adds the dependencies of each other farm language of the hub, each naming its language.
// An error says why the run cannot go to the farm.
// It holds a *farmcaller.UnrestoredError when the worktree still lacks a restore.
// It wraps farmcaller.ErrRestoreElsewhere when a restore wrote its result away from its project.
// It wraps errOverFrameCap when the request naming the dependencies is over the frame cap.
// Another language's that cannot be read are left out with a warning.
// So are those of a language only another tier names, when they take the request over the frame cap.
func (e *execution) farmDependencies(run tierRun) ([]farmwire.Dependency, error) {
	own := farmLanguage(e.cfg, run.tier)
	facts := gateslot.FarmFacts(e.cfg.Languages)
	ownToolchain := e.dependencyToolchain(own, own)
	commands := e.farmCommands(run)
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
		// The run's commands are of its own language, so they do not tell what its tests need of another.
		found, err := farmcaller.WorktreeDependencies(facts, extra, e.request.root, nil, e.dependencyToolchain(own, extra))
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
		return nil, fmt.Errorf("the lease request naming the %d dependencies of the worktree takes %d bytes, %w of %d bytes",
			len(dependencies), size, errOverFrameCap, farmwire.MaxFrameBytes)
	}
	return dependencies, nil
}

// restoreProjects restores projects, project files of the language of run's tier, on this machine and says so for run.
// It is bounded as the gathering of the dependencies the farm lacks is.
// Once a restore of that language has failed in the call, it returns that failure and restores nothing.
func (e *execution) restoreProjects(run tierRun, projects []string) error {
	language, facts := farmLanguage(e.cfg, run.tier), gateslot.FarmFacts(e.cfg.Languages)
	reads := e.farmReads.of(language)
	if reads.restoreErr != nil {
		return reads.restoreErr
	}
	printLine(e.request.stderr, fmt.Sprintf("gate test: %s first restores the projects whose packages no file names yet: %s",
		runLabel(run), strings.Join(projects, ", ")))
	bound := cmp.Or(e.request.farmDependencies, defaultFarmDependencies)
	ctx, cancel := context.WithTimeout(e.ctx, bound)
	defer cancel()
	source := farmcaller.DependencySource{
		Language: language, Languages: facts, Program: farmcaller.DependencyProgram(facts, language, e.request.goBinary), Env: e.env,
	}
	err := source.RestoreProjects(ctx, projects)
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
// It reads the worktree's for own and for a language a tier of the hub names.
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

// dependencyCause returns why the worktree's dependencies of the farm language language cannot be sent to a farm.
// It returns "" when they can, and the call reads it once.
func (e *execution) dependencyCause(language farmwire.Language) string {
	reads := e.farmReads.of(language)
	reads.dependencyOnce.Do(func() {
		reads.dependencyBar = farmcaller.LocalCause(gateslot.FarmFacts(e.cfg.Languages), language, e.request.root, e.dependencyToolchain(language, language))
	})
	return reads.dependencyBar
}
