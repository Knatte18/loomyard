// shuttleengines.go declares the registry of named engines and builds an EngineSet from a shuttle config.

package shuttleengines

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/codexengine"
)

// LaunchSeams are the collaborators a set built by NewWithSeams runs a launch with, in place of the engines' own.
// The zero value keeps every engine's own.
type LaunchSeams struct {
	// RunHook runs one plugin hook for a Codex launch's user setup; nil runs the Claude engine's own runner.
	RunHook shuttleengine.HookRunner
	// SandboxProbe runs executable bin under the Codex home in dir and reports why Codex's sandbox cannot start;
	// nil runs Codex's own probe.
	SandboxProbe func(bin, home, dir string) error
}

// constructor builds one engine from the shuttle config, the Dirs of the location the engine serves,
// the launch seams and the worktree the engine's launches run in.
type constructor func(cfg shuttleengine.Config, dirs configengine.Dirs, seams LaunchSeams, worktree shuttleengine.Worktree) shuttleengine.Engine

// ConfigModule is one engine's config module as plain data, listable without importing the engine.
type ConfigModule struct {
	// Name is the module identifier and its file's base name.
	Name string
	// Spec returns the module's layered-load spec.
	Spec func() configengine.Spec
	// CheckLoad runs the module's own loader under dirs and returns its error, discarding the loaded config.
	CheckLoad func(configengine.Dirs) error
	// Reinterpretations lists the changes a binary made to what a value in the module's hub base file means, in order.
	Reinterpretations []Reinterpretation
	// LaunchPreparedKeys are the dotted keys naming where the engine's launch preparation writes and links.
	// A session that may not reach those paths may not write these keys either.
	LaunchPreparedKeys []string
}

// Reinterpretation is one change a binary made to what a value in an engine's hub base config file means.
type Reinterpretation struct {
	// ID names the change, so each hub applies it once.
	ID string
	// Rewrite receives the hub base file's bytes and the hub's code worktrees, the prime first.
	// It returns the bytes, rewritten only if a value changed, and one line per change or unsettled value.
	Rewrite func(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error)
}

// entry pairs a registered engine's constructor with its config module and what it declares of a session's environment.
type entry struct {
	constructor constructor
	config      ConfigModule
	// scrub names the environment keys a spawned process must not inherit.
	scrub reedengine.EnvScrub
	// sessionPathDir reports whether a PATH entry is one the engine adds for its own session; nil when it adds none.
	sessionPathDir func(dir string) bool
	// accountEnv names the environment variables that decide the engine's account; nil when it keeps no accounts.
	accountEnv []string
	// tenterPack is the name of the tenter pack that serves the engine's sessions.
	// tenter ships no pack for codex, so its name is the one an operator's own pack takes.
	tenterPack string
	// tentEnv names the environment variables a session of the engine needs handed into its tent;
	// nil for an engine whose sessions start in none.
	tentEnv []string
}

// claudeScrub returns the claude engine's declared scrub.
func claudeScrub() reedengine.EnvScrub {
	names, prefixes := claudeengine.ScrubbedEnv()
	return reedengine.EnvScrub{Names: names, Prefixes: prefixes}
}

// codexScrub returns the codex engine's declared scrub.
func codexScrub() reedengine.EnvScrub {
	names, prefixes := codexengine.ScrubbedEnv()
	return reedengine.EnvScrub{Names: names, Prefixes: prefixes}
}

// registry maps each registered engine name to its entry.
var registry = map[string]entry{
	"claude": {
		scrub:          claudeScrub(),
		tenterPack:     "claude",
		tentEnv:        claudeengine.TentEnv(),
		sessionPathDir: claudeengine.IsSessionPathDir,
		accountEnv:     claudeengine.AccountEnvNames(),
		constructor: func(cfg shuttleengine.Config, dirs configengine.Dirs, _ LaunchSeams, worktree shuttleengine.Worktree) shuttleengine.Engine {
			return claudeengine.NewForWorktree(cfg, dirs, worktree)
		},
		config: ConfigModule{
			Name: claudeengine.ConfigSpec().Name,
			Spec: claudeengine.ConfigSpec,
			CheckLoad: func(dirs configengine.Dirs) error {
				claude, err := claudeengine.LoadConfig(dirs)
				if err != nil {
					return err
				}
				if err := claudeengine.ValidateKeepWarm(claude); err != nil {
					return err
				}
				return claudeengine.ValidateBatchingNudge(claude)
			},
		},
	},
	"codex": {
		scrub:      codexScrub(),
		tenterPack: "codex",
		constructor: func(cfg shuttleengine.Config, dirs configengine.Dirs, seams LaunchSeams, _ shuttleengine.Worktree) shuttleengine.Engine {
			runHook := seams.RunHook
			if runHook == nil {
				runHook = claudeengine.RunPluginHook
			}
			return codexengine.NewFromConfig(cfg, dirs, codexengine.Seams{
				UserSetup:    claudeengine.NewUserSetupSource(dirs),
				RunHook:      runHook,
				SandboxProbe: seams.SandboxProbe,
			})
		},
		config: ConfigModule{
			Name: "codex",
			Spec: codexengine.ConfigSpec,
			CheckLoad: func(dirs configengine.Dirs) error {
				_, err := codexengine.LoadConfig(dirs)
				return err
			},
			LaunchPreparedKeys: codexengine.LaunchPreparedKeys(),
		},
	},
}

// New builds the set of every registered engine from cfg, with cfg.Engine as the default.
// Every engine is handed dirs, the layers of the location it serves, and is told no worktree.
func New(cfg shuttleengine.Config, dirs configengine.Dirs) (shuttleengine.EngineSet, error) {
	return build(cfg, dirs, registeredConstructors(), LaunchSeams{}, shuttleengine.Worktree{})
}

// NewForWorktree builds the set of every registered engine from cfg, with cfg.Engine as the default.
// Every engine is handed dirs, the layers of the location it serves,
// and is told worktree, the worktree its launches run in.
// Each session launched through the set runs under its worktree's identity.
func NewForWorktree(cfg shuttleengine.Config, dirs configengine.Dirs, worktree shuttleengine.Worktree) (shuttleengine.EngineSet, error) {
	return build(cfg, dirs, registeredConstructors(), LaunchSeams{}, worktree)
}

// NewWithSeams builds the set of every registered engine from cfg, with cfg.Engine as the default.
// Every engine is handed dirs, is told no worktree and launches under the given seams.
// It is the one entry point that gives a set a caller's plugin hook runner and sandbox probe,
// so stub seams let a launch be prepared without running a hook or Codex.
// Do not launch real sessions through such a set.
func NewWithSeams(cfg shuttleengine.Config, dirs configengine.Dirs, seams LaunchSeams) (shuttleengine.EngineSet, error) {
	return build(cfg, dirs, registeredConstructors(), seams, shuttleengine.Worktree{})
}

// AccountKeeper returns the account-keeping capability of the registered engines, built over dirs and told worktree.
// It needs no shuttle config, and when several engines have the capability, the first in name order answers.
// It returns false when no engine has it, and a false answer means no engine spreads its sessions over accounts.
func AccountKeeper(dirs configengine.Dirs, worktree shuttleengine.Worktree) (shuttleengine.AccountKeeper, bool) {
	for _, name := range Names() {
		keeper, ok := registry[name].constructor(shuttleengine.Config{}, dirs, LaunchSeams{}, worktree).(shuttleengine.AccountKeeper)
		if ok {
			return keeper, true
		}
	}
	return nil, false
}

// HubMovers returns the registered engines whose provider's sessions follow a hub that was moved, in name order.
// They find the sessions of every account dirs lists.
func HubMovers(dirs configengine.Dirs) []shuttleengine.HubMover {
	var movers []shuttleengine.HubMover
	for _, name := range Names() {
		mover, ok := registry[name].constructor(shuttleengine.Config{}, dirs, LaunchSeams{}, shuttleengine.Worktree{}).(shuttleengine.HubMover)
		if ok {
			movers = append(movers, mover)
		}
	}
	return movers
}

// KeepsAccounts reports whether the engine registered under name spreads its sessions over accounts.
// It reports false for a name no engine is registered under.
func KeepsAccounts(name string) bool {
	registered, found := registry[name]
	if !found {
		return false
	}
	_, keeps := registered.constructor(shuttleengine.Config{}, configengine.Dirs{}, LaunchSeams{}, shuttleengine.Worktree{}).(shuttleengine.AccountKeeper)
	return keeps
}

// registeredConstructors returns the constructor of every registered engine, keyed by name.
func registeredConstructors() map[string]constructor {
	constructors := make(map[string]constructor, len(registry))
	for name, registered := range registry {
		constructors[name] = registered.constructor
	}
	return constructors
}

// ConfigModules returns every registered engine's config module, sorted by name.
func ConfigModules() []ConfigModule {
	modules := make([]ConfigModule, 0, len(registry))
	for _, registered := range registry {
		modules = append(modules, registered.config)
	}
	sort.Slice(modules, func(i, j int) bool { return modules[i].Name < modules[j].Name })
	return modules
}

// build constructs one engine per entry of constructors from cfg, dirs, seams and worktree.
// It returns them as a set whose default is cfg.Engine.
// An engine that declares fork support through shuttleengine.RequirementSupporter
// must also implement shuttleengine.ForkAuditor.
func build(cfg shuttleengine.Config, dirs configengine.Dirs, constructors map[string]constructor, seams LaunchSeams, worktree shuttleengine.Worktree) (shuttleengine.EngineSet, error) {
	engines := make(map[string]shuttleengine.Engine, len(constructors))
	names := make([]string, 0, len(constructors))
	for name, construct := range constructors {
		engines[name] = construct(cfg, dirs, seams, worktree)
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		supporter, declares := engines[name].(shuttleengine.RequirementSupporter)
		if !declares || !supporter.Supports(shuttleengine.RequirementForks) {
			continue
		}
		if _, audits := engines[name].(shuttleengine.ForkAuditor); !audits {
			return shuttleengine.EngineSet{}, fmt.Errorf("shuttle: engine %q declares forks but cannot audit them", name)
		}
	}
	if _, ok := engines[cfg.Engine]; !ok {
		return shuttleengine.EngineSet{}, fmt.Errorf(
			"shuttle: %s %q names no registered engine; registered engines: %s; way forward: set %s in shuttle.yaml to one of them",
			configengine.KeyName("shuttle", "engine"), cfg.Engine, strings.Join(names, ", "), configengine.KeyName("shuttle", "engine"))
	}
	return shuttleengine.NewEngineSet(cfg.Engine, engines), nil
}

// Names returns the registered engine names, sorted.
func Names() []string {
	names := make([]string, 0, len(registry))
	for name := range registry {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// EnvScrub returns the environment keys every registered engine declares a spawned process must not inherit.
// It is never empty while an engine is registered.
func EnvScrub() reedengine.EnvScrub {
	return scrubOf(registry)
}

// scrubOf returns the union of the entries' scrub declarations, sorted and deduplicated.
func scrubOf(entries map[string]entry) reedengine.EnvScrub {
	names := map[string]bool{}
	prefixes := map[string]bool{}
	for _, registered := range entries {
		for _, name := range registered.scrub.Names {
			names[name] = true
		}
		for _, prefix := range registered.scrub.Prefixes {
			prefixes[prefix] = true
		}
	}
	return reedengine.EnvScrub{Names: sortedKeys(names), Prefixes: sortedKeys(prefixes)}
}

// AccountEnvNames returns the environment variables that decide which account a registered engine runs on, sorted.
func AccountEnvNames() []string {
	names := map[string]bool{}
	for _, registered := range registry {
		for _, name := range registered.accountEnv {
			names[name] = true
		}
	}
	return sortedKeys(names)
}

// WithoutSessionPath returns a copy of env whose PATH lacks the entries a registered engine adds for its own session.
// A PATH with no such entry is kept byte for byte.
func WithoutSessionPath(env []string) []string {
	clean := slices.Clone(env)
	for i, variable := range clean {
		name, value, _ := strings.Cut(variable, "=")
		// Windows spells the variable Path.
		if !strings.EqualFold(name, "PATH") {
			continue
		}
		dirs := slices.DeleteFunc(strings.Split(value, string(os.PathListSeparator)), isSessionPathDir)
		clean[i] = name + "=" + strings.Join(dirs, string(os.PathListSeparator))
	}
	return clean
}

// isSessionPathDir reports whether dir is a PATH entry a registered engine adds for its own session.
func isSessionPathDir(dir string) bool {
	for _, registered := range registry {
		if registered.sessionPathDir != nil && registered.sessionPathDir(dir) {
			return true
		}
	}
	return false
}

// TenterPacks returns the names of the tenter packs that serve the sessions of the registered engines, sorted.
func TenterPacks() []string {
	names := map[string]bool{}
	for _, registered := range registry {
		names[registered.tenterPack] = true
	}
	return sortedKeys(names)
}

// TentEnv returns the names of the environment variables that a session of the engine named name needs in its tent.
func TentEnv(name string) []string { return registry[name].tentEnv }

// sortedKeys returns the keys of set in ascending order.
func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// SessionNamers returns the session namers that names are repaired through, keyed by the provider tag on a strand.
// The empty tag maps to the claude engine's namer whatever the default engine is,
// so a strand with no tag is repaired as Claude's.
// A namer reads a session's name under every config directory dirs lists.
func SessionNamers(dirs configengine.Dirs) map[string]reedengine.SessionNamer {
	engines := make(map[string]shuttleengine.Engine, len(registry))
	for name, registered := range registry {
		engines[name] = registered.constructor(shuttleengine.Config{}, dirs, LaunchSeams{}, shuttleengine.Worktree{})
	}
	namers := namersOf(engines)
	if claude, ok := namers["claude"]; ok {
		namers[""] = claude
	}
	return namers
}

// namersOf maps each engine that implements reedengine.SessionNamer to its namer, keyed by the engine's name.
func namersOf(engines map[string]shuttleengine.Engine) map[string]reedengine.SessionNamer {
	namers := make(map[string]reedengine.SessionNamer, len(engines))
	for name, engine := range engines {
		if namer, ok := engine.(reedengine.SessionNamer); ok {
			namers[name] = namer
		}
	}
	return namers
}

// RecordReaders returns each registered engine's offline read capabilities, keyed by engine name.
// They serve reading finished session records.
// Reading a record needs no shuttle config file and finds sessions under every config directory dirs lists.
// Each capability exposes reading alone, so no run can be started, opened, sent to or stopped through it.
func RecordReaders(dirs configengine.Dirs) map[string]shuttleengine.RecordReads {
	engines := make(map[string]shuttleengine.Engine, len(registry))
	for name, registered := range registry {
		engines[name] = registered.constructor(shuttleengine.Config{}, dirs, LaunchSeams{}, shuttleengine.Worktree{})
	}
	return readsOf(engines)
}

// readsOf maps each engine to its read capabilities, keyed by the engine's name.
// A capability the engine does not implement is nil in its entry.
func readsOf(engines map[string]shuttleengine.Engine) map[string]shuttleengine.RecordReads {
	reads := make(map[string]shuttleengine.RecordReads, len(engines))
	for name, engine := range engines {
		var entry shuttleengine.RecordReads
		if transcripts, ok := engine.(shuttleengine.TranscriptReader); ok {
			entry.Transcripts = transcriptsAdapter{transcripts: transcripts}
		}
		if pricer, ok := engine.(shuttleengine.MessagePricer); ok {
			entry.Pricer = pricerAdapter{pricer: pricer}
		}
		if instructions, ok := engine.(shuttleengine.InstructionFileLister); ok {
			entry.Instructions = instructionsAdapter{instructions: instructions}
		}
		if scratch, ok := engine.(shuttleengine.ScratchLocator); ok {
			entry.Scratch = scratchAdapter{scratch: scratch}
		}
		reads[name] = entry
	}
	return reads
}

// transcriptsAdapter forwards transcript reading to an engine and exposes nothing else of it.
type transcriptsAdapter struct {
	transcripts shuttleengine.TranscriptReader
}

func (a transcriptsAdapter) LocateSessions(worktree string) ([]shuttleengine.LocatedSession, error) {
	return a.transcripts.LocateSessions(worktree)
}

func (a transcriptsAdapter) ReadSession(s shuttleengine.LocatedSession) (shuttleengine.SessionRead, error) {
	return a.transcripts.ReadSession(s)
}

// pricerAdapter forwards message pricing to an engine and exposes nothing else of it.
type pricerAdapter struct {
	pricer shuttleengine.MessagePricer
}

func (a pricerAdapter) PriceMessage(model string, u shuttleengine.MessageUsage) (float64, bool) {
	return a.pricer.PriceMessage(model, u)
}

// instructionsAdapter forwards the instruction-file list to an engine and exposes nothing else of it.
type instructionsAdapter struct {
	instructions shuttleengine.InstructionFileLister
}

func (a instructionsAdapter) InstructionFiles() []string {
	return a.instructions.InstructionFiles()
}

// scratchAdapter forwards the lookup of temporary directories to an engine and exposes nothing else of it.
type scratchAdapter struct {
	scratch shuttleengine.ScratchLocator
}

func (a scratchAdapter) EndedScratchDirs(worktree string) ([]string, error) {
	return a.scratch.EndedScratchDirs(worktree)
}

// ToolBoundaryRenderer returns the creel hook-delivery capability of the registered engine named name.
// It returns false when no engine of that name is registered or the engine has none,
// and a false answer means the engine delivers creel mail by no hook.
// Rendering needs no config.
func ToolBoundaryRenderer(name string) (shuttleengine.ToolBoundaryContextRenderer, bool) {
	registered, ok := registry[name]
	if !ok {
		return nil, false
	}
	renderer, ok := registered.constructor(shuttleengine.Config{}, configengine.Dirs{}, LaunchSeams{}, shuttleengine.Worktree{}).(shuttleengine.ToolBoundaryContextRenderer)
	return renderer, ok
}

// BatchingNudger returns the batching-nudge capability of the registered engine named name.
// It returns false when no engine of that name is registered or the engine has none.
// The nudge needs no config: it reads its settings from the run's state file.
func BatchingNudger(name string) (shuttleengine.BatchingNudger, bool) {
	registered, ok := registry[name]
	if !ok {
		return nil, false
	}
	nudger, ok := registered.constructor(shuttleengine.Config{}, configengine.Dirs{}, LaunchSeams{}, shuttleengine.Worktree{}).(shuttleengine.BatchingNudger)
	return nudger, ok
}

// AskEndRecorder returns the ask-end-hook capability of the registered engine named name.
// It returns false when no engine of that name is registered or the engine has none.
// Recording an ask's end needs no config.
func AskEndRecorder(name string) (shuttleengine.AskEndRecorder, bool) {
	registered, ok := registry[name]
	if !ok {
		return nil, false
	}
	recorder, ok := registered.constructor(shuttleengine.Config{}, configengine.Dirs{}, LaunchSeams{}, shuttleengine.Worktree{}).(shuttleengine.AskEndRecorder)
	return recorder, ok
}

// WebLookupParser returns the web-hook capability of the registered engine named name.
// It returns false when no engine of that name is registered or the engine has none.
// Parsing a hook input needs no config.
func WebLookupParser(name string) (shuttleengine.WebLookupParser, bool) {
	registered, ok := registry[name]
	if !ok {
		return nil, false
	}
	parser, ok := registered.constructor(shuttleengine.Config{}, configengine.Dirs{}, LaunchSeams{}, shuttleengine.Worktree{}).(shuttleengine.WebLookupParser)
	return parser, ok
}

// ForkSpawnReader returns the fork-target-hook capability of the registered engine named name.
// It returns false when no engine of that name is registered or the engine has none.
// Parsing a hook input needs no config.
func ForkSpawnReader(name string) (shuttleengine.ForkSpawnReader, bool) {
	registered, ok := registry[name]
	if !ok {
		return nil, false
	}
	reader, ok := registered.constructor(shuttleengine.Config{}, configengine.Dirs{}, LaunchSeams{}, shuttleengine.Worktree{}).(shuttleengine.ForkSpawnReader)
	return reader, ok
}

// EditedFilesReader returns the rendered-edit-hook capability of the registered engine named name.
// It returns false when no engine of that name is registered or the engine has none.
// Parsing a hook input needs no config.
func EditedFilesReader(name string) (shuttleengine.EditedFilesReader, bool) {
	registered, ok := registry[name]
	if !ok {
		return nil, false
	}
	reader, ok := registered.constructor(shuttleengine.Config{}, configengine.Dirs{}, LaunchSeams{}, shuttleengine.Worktree{}).(shuttleengine.EditedFilesReader)
	return reader, ok
}
