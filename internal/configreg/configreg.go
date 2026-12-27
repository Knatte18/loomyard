// configreg.go declares the registry of config modules and their templates, including those of the registered shuttle engines.
// It also marks which modules are hub-wide; branch on that mark rather than on a module name.

package configreg

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"sort"
	"strconv"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/desktophook"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hardenshed"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/hibernateconfig"
	"github.com/Knatte18/loomyard/internal/ideconfig"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/loggerconfig"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reportconfig"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/samplerengine"
	"github.com/Knatte18/loomyard/internal/selfreportconfig"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/viewconfig"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// Module describes one config module: its name, default template, and the hooks that check and load its file.
type Module struct {
	// Name is the module identifier (e.g., "board", "fabric").
	Name string
	// Template returns the module's default YAML template.
	Template func() string
	// OpenMaps names the template's keys whose entries belong to the repository, as dotted paths.
	// A reconcile carries them whole.
	OpenMaps []string
	// PerNameMaps names the template's keys whose entries the operator names, as dotted paths.
	// A reconcile keeps the names the file changed and every entry the template lacks, and never copies a template name in.
	PerNameMaps []string
	// SeedOnly marks a module whose key set is open-ended and owned by the operator (e.g. models.yaml aliases).
	// On reconcile, a seed-only module's absent file is created from its template,
	// and a present file is never pruned down to the template or stripped sparse.
	// A present file in the board dir gets each template change on reconcile and keeps every value the operator set.
	// A worktree's copy is never rewritten.
	SeedOnly bool
	// RunSettingsBlocks marks a seed-only module whose file holds module-keyed settings objects.
	// Each second-level mapping, such as <profile>.<recipe>, is one such object.
	// The reconcile moves their old keys before the file follows its template.
	RunSettingsBlocks bool
	// HubWide marks a module that describes a hub-level fact.
	// Its one file lives at configengine.ConfigFile(<BoardDir>, name)
	// and is never read or written in a worktree's _lym/config/.
	HubWide bool
	// SeedsFromPrime marks a hub-wide module whose absent hub file is seeded from the prime's worktree copy.
	// The seed is sparse.
	SeedsFromPrime bool
	// CheckValues, when non-nil, checks the values of a local-layer document after its keys pass local validation.
	// It checks only the keys its module names, and returns an error marked configengine.ErrInvalid that names the key.
	CheckValues func(document []byte) error
	// CheckLoad checks that the module loads from the layer stack under dirs, and returns the load error.
	// Every module sets it, so a write is checked against what a later reader refuses.
	CheckLoad func(dirs configengine.Dirs) error
	// CheckWrite, when non-nil, checks a write to the module's file where that is stricter than CheckLoad.
	// A module that reads old names of other modules' keys in memory sets it, so a write refuses them.
	CheckWrite func(dirs configengine.Dirs) error
	// CheckResult, when non-nil, checks the stack a write leaves and refuses the write whenever it errs.
	// It refuses a write over a stack that already failed, so a file holding a refused value stays unwritable.
	// An editor save and a hand edit run no such check.
	CheckResult func(dirs configengine.Dirs) error
	// CheckDirs, when non-nil, refuses a command dir set under dirs that the worktree at worktreeRoot lacks.
	// A module with command keys sets it, so a hub-wide write refuses a dir that would fail every run in the prime.
	CheckDirs func(dirs configengine.Dirs, worktreeRoot, anchorDir string) error
	// Reinterpretations lists the changes a binary made to what a value in the hub base file means, in order.
	// A binary that changes a meaning adds one, so reconcile carries each hub's file across it before any command runs.
	Reinterpretations []Reinterpretation
	// Spec returns the module's layered-load spec: its name, template, open maps, hub-wide flag and per-key classification.
	Spec func() configengine.Spec
	// LocalKeys are the keys of a hub-wide module that a local override may set.
	// It is nil for a per-worktree module.
	LocalKeys []string
	// LocalDenied are the dotted key paths a local override may not set in a per-worktree module.
	// It is nil for a hub-wide module.
	LocalDenied []string
}

// Reinterpretation records one change a binary made to what a value in a module's hub base file means.
// It carries the rewrite that keeps the meaning each hub gave the value, or flags a value it cannot settle.
// A value a hub holds only through a whole per-name entry was never chosen by that hub.
// Such a value may instead move forward to the new template default, the rewrite reporting each move.
type Reinterpretation struct {
	// ID names the change;
	// once applied, the hub-wide reconcile records it as a board marker, so each hub applies it once.
	ID string
	// Rewrite receives the hub base file's bytes, nil when the file is absent and RunsWithoutFile is set,
	// and the hub's code worktrees, the prime first.
	// It returns the bytes, rewritten only if a value changed; one line per change or unsettled value, naming a way forward.
	Rewrite func(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error)
	// RunsWithoutFile marks a change that also reads the hub beyond its base file, such as the worktrees' own files.
	// Rewrite then runs with no bytes when the base file is absent, where otherwise only the marker is written.
	RunsWithoutFile bool
	// FlagEntries, when non-nil, judges what the entries of the board at boardDir hold of the change.
	// It returns one line per unsettled value, naming a way forward, and writes nothing.
	// It runs once per hub, behind the same marker as Rewrite, whether or not the base file is present.
	FlagEntries func(boardDir string) []string
	// CarryEntrySettings, when non-nil, rewrites one board entry's run_settings across the change.
	// It returns the settings and one line per change, and settings it leaves alone come back with no line.
	// It runs over every entry once per hub, in the run_settings carry that follows the setting of the marker.
	CarryEntrySettings func(settings map[string]any) (map[string]any, []string)
	// CarryLocal, when non-nil, rewrites the local layers of the told worktrees across the change.
	// It returns one line per file rewritten and one per value it flags.
	// The local layer is untracked, so CarryLocal runs once per machine, behind a marker beside the build stamp.
	CarryLocal func(worktrees []configengine.HubWorktree) (carried, flagged []string)
}

// withLocalBounds fills the module's LocalKeys or LocalDenied from its Spec, so the registry never restates a key.
func withLocalBounds(m Module) Module {
	spec := m.Spec()
	if m.HubWide {
		m.LocalKeys = configengine.LocalKeys(spec)
		return m
	}
	m.LocalDenied = configengine.LocalDenied(spec)
	return m
}

// checkLoad adapts a loader to a check that returns only its error.
func checkLoad[T any](load func(configengine.Dirs) (T, error)) func(configengine.Dirs) error {
	return func(dirs configengine.Dirs) error {
		_, err := load(dirs)
		return err
	}
}

// checkLoadNamed adapts a loader that takes its module name to a check that returns only its error.
func checkLoadNamed[T any](load func(configengine.Dirs, string) (T, error), module string) func(configengine.Dirs) error {
	return func(dirs configengine.Dirs) error {
		_, err := load(dirs, module)
		return err
	}
}

// Modules returns every config module in alphabetical order, each with its name and template function.
// Help text, errors and menu numbering follow this order, so a misordered entry is user-visible.
// Keep new entries in sort order.
func Modules() []Module {
	modules := []Module{
		{Name: actionconfig.ModuleName, Template: actionconfig.ConfigTemplate, PerNameMaps: actionconfig.ConfigPerNameMaps(), HubWide: true, CheckLoad: checkLoad(actionconfig.LoadConfig), Spec: actionconfig.ConfigSpec},
		{Name: agentconfig.ModuleName, Template: agentconfig.ConfigTemplate, OpenMaps: agentconfig.ConfigOpenMaps(), HubWide: true, CheckLoad: checkLoad(agentconfig.Load), Reinterpretations: []Reinterpretation{{ID: agentconfig.BoardPolicySkillReinterpretationID, Rewrite: agentconfig.RenameBoardPolicySkill}}, Spec: agentconfig.ConfigSpec},
		{Name: loomengine.ArrasModule, Template: loomengine.TapestryConfigTemplate, OpenMaps: loomengine.TapestryConfigOpenMaps(), CheckValues: loomengine.ValidateTapestryLocalValues, CheckLoad: checkLoadNamed(loomengine.LoadTapestryConfig, loomengine.ArrasModule), Spec: loomengine.TapestryConfigSpec},
		{Name: "batcher", Template: batcher.ConfigTemplate, PerNameMaps: batcher.ConfigPerNameMaps(), CheckLoad: checkLoad(batcher.LoadProfiles), Reinterpretations: []Reinterpretation{{ID: batcher.RetiredActiveReinterpretationID, Rewrite: batcher.RetireActive}}, Spec: batcher.ConfigSpec},
		{Name: "batten", Template: battenshed.ConfigTemplate, CheckValues: battenshed.ValidateLocalValues, CheckLoad: checkLoad(battenshed.LoadConfig), Spec: battenshed.ConfigSpec},
		{Name: beamsetting.Module, Template: dobbyengine.ConfigTemplate, PerNameMaps: dobbyengine.ConfigPerNameMaps(), CheckResult: dobbyengine.CheckAutonomyCells, CheckValues: dobbyengine.CheckLocalValues, CheckLoad: checkLoad(dobbyengine.LoadConfig), Reinterpretations: []Reinterpretation{{ID: dobbyengine.PerTaskSettingsReinterpretationID, Rewrite: dobbyengine.ReinterpretPerTaskSettings, RunsWithoutFile: true}, {ID: dobbyengine.PullRequestModesReinterpretationID, Rewrite: dobbyengine.ReinterpretPullRequestModes, RunsWithoutFile: true}, {ID: dobbyengine.AutonomyUnattendedReinterpretationID, Rewrite: dobbyengine.ReinterpretAutonomyUnattended, RunsWithoutFile: true}, {ID: dobbyengine.AutonomyTwoLevelsReinterpretationID, Rewrite: dobbyengine.ReinterpretAutonomyTwoLevels, RunsWithoutFile: true}, {ID: dobbyengine.AutonomyLevelsReinterpretationID, Rewrite: dobbyengine.ReinterpretAutonomyLevels, RunsWithoutFile: true}, {ID: dobbyengine.AutonomyOffOnReinterpretationID, Rewrite: dobbyengine.ReinterpretAutonomyOffOn, RunsWithoutFile: true}, {ID: dobbyengine.PullRequestMergeInReinterpretationID, Rewrite: dobbyengine.ReinterpretPullRequestMergeIn, RunsWithoutFile: true}, {ID: dobbyengine.TriageBatchCapReinterpretationID, Rewrite: dobbyengine.FlagTriageBatchCap, RunsWithoutFile: true, FlagEntries: dobbyengine.FlagTriageBatchCapEntries}, {ID: dobbyengine.TriageFilerWaitReinterpretationID, Rewrite: dobbyengine.FlagTriageFilerWait, RunsWithoutFile: true, FlagEntries: dobbyengine.FlagTriageFilerWaitEntries}}, Spec: dobbyengine.ConfigSpec},
		{Name: "board", Template: boardengine.ConfigTemplate, OpenMaps: boardengine.ConfigOpenMaps(), HubWide: true, CheckLoad: checkLoadNamed(boardengine.LoadConfig, "board"), Spec: boardengine.ConfigSpec},
		{Name: "creel", Template: creelconfig.ConfigTemplate, HubWide: true, CheckLoad: checkLoad(creelconfig.LoadConfig), Spec: creelconfig.ConfigSpec},
		{Name: "darn", Template: darnengine.ConfigTemplate, OpenMaps: darnengine.ConfigOpenMaps(), HubWide: true, CheckLoad: checkLoadNamed(darnengine.LoadConfig, "darn"), Spec: darnengine.ConfigSpec},
		{Name: "desktop", Template: desktophook.ConfigTemplate, HubWide: true, CheckLoad: checkLoad(desktophook.LoadConfig), Spec: desktophook.ConfigSpec},
		{Name: "drift", Template: driftengine.ConfigTemplate, OpenMaps: driftengine.ConfigOpenMaps(), HubWide: true, CheckLoad: checkLoad(driftengine.LoadConfig), CheckDirs: driftengine.CheckDirs, Reinterpretations: []Reinterpretation{{ID: driftengine.SkipFileRetiredReinterpretationID, Rewrite: driftengine.DropSkipFileArguments}, {ID: driftengine.JudgeAskParentDefaultReinterpretationID, Rewrite: driftengine.DropJudgeAskParentFalse, RunsWithoutFile: true, CarryEntrySettings: driftengine.DropRunSettingsJudgeAskParentFalse, CarryLocal: driftengine.CarryJudgeAskParentDefault}}, Spec: driftengine.ConfigSpec},
		{Name: "env", Template: envconfig.ConfigTemplate, PerNameMaps: envconfig.ConfigPerNameMaps(), HubWide: true, CheckLoad: checkLoad(envconfig.LoadConfig), Spec: envconfig.ConfigSpec},
		{Name: "fabric", Template: fabricengine.ConfigTemplate, HubWide: true, CheckLoad: checkLoad(fabricengine.LoadConfig), Reinterpretations: []Reinterpretation{{ID: fabricengine.TemplateExcludePathsReinterpretationID, Rewrite: fabricengine.AddTemplateExcludePaths}}, Spec: fabricengine.ConfigSpec},
		{Name: "gate", Template: gateslot.ConfigTemplate, OpenMaps: gateslot.ConfigOpenMaps(), PerNameMaps: gateslot.ConfigPerNameMaps(), HubWide: true, CheckLoad: checkLoad(gateslot.LoadConfig), CheckDirs: gateslot.CheckDirs, Reinterpretations: []Reinterpretation{{ID: gateslot.RetiredCopiesReinterpretationID, Rewrite: gateslot.RetireHardenLiveCopies}, {ID: gateslot.OwnScopeReinterpretationID, Rewrite: gateslot.MoveWriterKeysToOwnScope}, {ID: gateslot.RiskProfileSettingsReinterpretationID, Rewrite: gateslot.FlagRiskProfileSettings}, {ID: gateslot.FarmTierParallelPerFarmReinterpretationID, Rewrite: gateslot.FlagFarmTierParallelPerTier}, {ID: gateslot.DiffOnlyNarrowingReinterpretationID, Rewrite: gateslot.FlagDiffOnlyNarrowing}, {ID: gateslot.RustCratesNarrowingReinterpretationID, Rewrite: gateslot.FlagRustCratesNarrowing}, {ID: gateslot.EveryLanguageNarrowingReinterpretationID, Rewrite: gateslot.FlagEveryLanguageNarrowing}, {ID: gateslot.BurlerFixCommentsLintReinterpretationID, Rewrite: gateslot.AddCommentsLintToBurlerFix}, {ID: gateslot.FarmEnabledEveryFarmReinterpretationID, Rewrite: gateslot.FlagFarmEnabledEveryFarm}, {ID: gateslot.TmuxTierNamedReinterpretationID, Rewrite: gateslot.FlagUnnamedTmuxTier}}, Spec: gateslot.ConfigSpec},
		{Name: hardenshed.ConfigModule, Template: hardenshed.ConfigTemplate, OpenMaps: hardenshed.ConfigOpenMaps(), HubWide: true, CheckValues: hardenshed.CheckValues, CheckLoad: checkLoadNamed(hardenshed.LoadConfig, hardenshed.ConfigModule), Spec: hardenshed.ConfigSpec},
		{Name: "heddle", Template: heddleengine.ConfigTemplate, HubWide: true, CheckLoad: checkLoad(heddleengine.LoadConfig), Spec: heddleengine.ConfigSpec},
		{Name: "hibernate", Template: hibernateconfig.ConfigTemplate, HubWide: true, CheckLoad: checkLoad(hibernateconfig.LoadConfig), Spec: hibernateconfig.ConfigSpec},
		{Name: "ide", Template: ideconfig.ConfigTemplate, HubWide: true, CheckLoad: checkLoad(ideconfig.LoadConfig), Spec: ideconfig.ConfigSpec},
		{Name: "landing", Template: landingshed.ConfigTemplate, OpenMaps: landingshed.ConfigOpenMaps(), HubWide: true, SeedsFromPrime: true, CheckLoad: checkLoadNamed(landingshed.LoadConfig, "landing"), Spec: landingshed.ConfigSpec},
		{Name: "language", Template: languageconfig.ConfigTemplate, HubWide: true, CheckLoad: checkLoad(languageconfig.Load), Reinterpretations: []Reinterpretation{{ID: languageconfig.ScribeCodeSkillsReinterpretationID, Rewrite: languageconfig.RenameScribeSkills}}, Spec: languageconfig.ConfigSpec},
		{Name: "lenses", Template: lenses.ConfigTemplate, OpenMaps: lenses.ConfigOpenMaps(), PerNameMaps: lenses.ConfigPerNameMaps(), CheckLoad: lenses.CheckLoad, Spec: lenses.ConfigSpec},
		{Name: "logger", Template: loggerconfig.ConfigTemplate, CheckLoad: checkLoad(loggerconfig.Load), Spec: loggerconfig.ConfigSpec},
		{Name: "loom", Template: loomengine.ConfigTemplate, OpenMaps: loomengine.ConfigOpenMaps(), CheckValues: loomengine.ValidateLocalValues, CheckLoad: checkLoadNamed(loomengine.LoadConfig, "loom"), Reinterpretations: []Reinterpretation{{ID: loomengine.CodeAutoAcceptBlockingReinterpretationID, Rewrite: loomengine.FlagCodeAutoAccept, RunsWithoutFile: true}, {ID: loomengine.RaddleAutoApproveEveryLevelReinterpretationID, Rewrite: loomengine.FlagRaddleAutoApprove, RunsWithoutFile: true}}, Spec: loomengine.ConfigSpec},
		{Name: "models", Template: modelspec.ConfigTemplate, SeedOnly: true, CheckLoad: checkLoad(modelspec.LoadRegistry), Spec: modelspec.ConfigSpec},
		{Name: loomengine.MotifModule, Template: loomengine.MotifConfigTemplate, OpenMaps: loomengine.MotifConfigOpenMaps(), CheckValues: loomengine.ValidateMotifLocalValues, CheckLoad: checkLoadNamed(loomengine.LoadMotifConfig, loomengine.MotifModule), Reinterpretations: []Reinterpretation{{ID: loomengine.DiscussionInteractiveEveryLevelReinterpretationID, Rewrite: loomengine.FlagDiscussionInteractive, RunsWithoutFile: true}}, Spec: loomengine.MotifConfigSpec},
		{Name: "orch", Template: orchengine.ConfigTemplate, CheckLoad: checkLoadNamed(orchengine.LoadConfig, "orch"), Reinterpretations: []Reinterpretation{{ID: orchengine.RemoteControlOffReinterpretationID, Rewrite: orchengine.FlagRemoteControlDefault}}, Spec: orchengine.ConfigSpec},
		{Name: runprofile.ModuleName, Template: runprofile.ConfigTemplate, HubWide: true, SeedOnly: true, RunSettingsBlocks: true, CheckLoad: checkProfiles, CheckWrite: checkProfilesWrite, Reinterpretations: []Reinterpretation{{ID: runprofile.PerRecipeBlocksReinterpretationID, Rewrite: runprofile.ReinterpretFlatProfiles}, {ID: dobbyengine.ProfilePullRequestModesReinterpretationID, Rewrite: dobbyengine.ReinterpretProfilePullRequestModes}, {ID: dobbyengine.ProfileAutonomyUnattendedReinterpretationID, Rewrite: dobbyengine.ReinterpretProfileAutonomyUnattended}, {ID: dobbyengine.ProfileAutonomyTwoLevelsReinterpretationID, Rewrite: dobbyengine.ReinterpretProfileAutonomyTwoLevels}, {ID: dobbyengine.ProfileAutonomyLevelsReinterpretationID, Rewrite: dobbyengine.ReinterpretProfileAutonomyLevels}, {ID: dobbyengine.ProfileAutonomyOffOnReinterpretationID, Rewrite: dobbyengine.ReinterpretProfileAutonomyOffOn}, {ID: driftengine.ProfileJudgeAskParentDefaultReinterpretationID, Rewrite: driftengine.DropProfileJudgeAskParentFalse}, {ID: runprofile.ArrasDroppedReinterpretationID, Rewrite: runprofile.ReinterpretArrasDropped}, {ID: runprofile.PawlDefaultReinterpretationID, Rewrite: runprofile.ReinterpretPawlDefault}, {ID: runprofile.ArrasBlocksReinterpretationID, Rewrite: runprofile.ReinterpretArrasBlocks}, {ID: runprofile.JacquardRenamedReinterpretationID, Rewrite: runprofile.ReinterpretJacquardRenamed}, {ID: dobbyengine.ProfileTriageBatchCapReinterpretationID, Rewrite: dobbyengine.FlagProfileTriageBatchCap}, {ID: dobbyengine.ProfileTriageFilerWaitReinterpretationID, Rewrite: dobbyengine.FlagProfileTriageFilerWait}}, Spec: runprofile.ConfigSpec},
		{Name: "reed", Template: reedengine.ConfigTemplate, OpenMaps: reedengine.ConfigOpenMaps(), CheckLoad: checkLoadNamed(reedengine.LoadConfig, "reed"), Reinterpretations: []Reinterpretation{{ID: reedengine.BoardPolicySkillReinterpretationID, Rewrite: reedengine.RenameBoardPolicySkill, RunsWithoutFile: true}}, Spec: reedengine.ConfigSpec},
		{Name: "report", Template: reportconfig.ConfigTemplate, HubWide: true, CheckLoad: checkLoad(reportconfig.LoadConfig), Spec: reportconfig.ConfigSpec},
		{Name: "sampler", Template: samplerengine.ConfigTemplate, HubWide: true, CheckLoad: checkLoadNamed(samplerengine.LoadConfig, "sampler"), Spec: samplerengine.ConfigSpec},
		{Name: selfreportconfig.ModuleName, Template: selfreportconfig.ConfigTemplate, HubWide: true, CheckLoad: checkLoad(selfreportconfig.LoadConfig), Spec: selfreportconfig.ConfigSpec},
		{Name: "shed", Template: sheddriver.ConfigTemplate, CheckValues: sheddriver.ValidateLocalValues, CheckLoad: checkLoad(sheddriver.LoadConfig), Spec: sheddriver.ConfigSpec},
		{Name: "shuttle", Template: shuttleengine.ConfigTemplate, CheckLoad: checkLoadNamed(shuttleengine.LoadConfig, "shuttle"), Spec: shuttleengine.ConfigSpec},
		{Name: "slack", Template: slackengine.ConfigTemplate, HubWide: true, CheckLoad: checkLoad(slackengine.LoadConfig), Spec: slackengine.ConfigSpec},
		{Name: "weaver", Template: weaverengine.ConfigTemplate, OpenMaps: weaverengine.ConfigOpenMaps(), CheckLoad: checkLoadNamed(weaverengine.LoadConfig, "weaver"), Spec: weaverengine.ConfigSpec},
		{Name: viewconfig.ModuleName, Template: viewconfig.ConfigTemplate, OpenMaps: viewconfig.ConfigOpenMaps(), HubWide: true, CheckLoad: checkLoad(viewconfig.LoadConfig), Spec: viewconfig.ConfigSpec},
	}
	for _, engine := range shuttleengines.ConfigModules() {
		var reinterpretations []Reinterpretation
		for _, change := range engine.Reinterpretations {
			reinterpretations = append(reinterpretations, Reinterpretation{ID: change.ID, Rewrite: change.Rewrite})
		}
		modules = append(modules, Module{Name: engine.Name, Template: engine.Template, OpenMaps: engine.OpenMaps, CheckLoad: engine.CheckLoad, Reinterpretations: reinterpretations, Spec: engine.Spec})
	}
	sort.Slice(modules, func(i, j int) bool { return modules[i].Name < modules[j].Name })
	for i := range modules {
		modules[i] = withLocalBounds(modules[i])
	}
	return modules
}

// Template returns the template function for the named module.
// It returns (nil, false) if the module name is unknown.
func Template(name string) (func() string, bool) {
	for _, m := range Modules() {
		if m.Name == name {
			return m.Template, true
		}
	}
	return nil, false
}

// Lookup returns the registered module for the name.
// It returns (Module{}, false) if the module name is unknown.
func Lookup(name string) (Module, bool) {
	for _, m := range Modules() {
		if m.Name == name {
			return m, true
		}
	}
	return Module{}, false
}

// Names returns the ordered list of all available config module names.
func Names() []string {
	mods := Modules()
	names := make([]string, len(mods))
	for i, m := range mods {
		names[i] = m.Name
	}
	return names
}

// Fingerprint returns a hex digest of the registry.
// It changes whenever a registered module's name, flags, open maps, per-name maps, template text, or overlay changes.
// A change that only swaps a module's hook function leaves it unchanged, since a function value has no stable bytes.
func Fingerprint() string {
	return fingerprintOf(Modules())
}

// fingerprintOf returns the lowercase hex SHA-256 of modules in their given order.
func fingerprintOf(modules []Module) string {
	hash := sha256.New()
	writeField := func(field string) {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(field)))
		hash.Write(length[:])
		hash.Write([]byte(field))
	}
	writeFlag := func(flag bool) {
		if flag {
			writeField("1")
			return
		}
		writeField("0")
	}
	for _, m := range modules {
		writeField(m.Name)
		writeFlag(m.HubWide)
		writeFlag(m.SeedOnly)
		writeFlag(m.SeedsFromPrime)
		writeField(strconv.Itoa(len(m.OpenMaps)))
		for _, openMap := range m.OpenMaps {
			writeField(openMap)
		}
		writeField(strconv.Itoa(len(m.PerNameMaps)))
		for _, perNameMap := range m.PerNameMaps {
			writeField(perNameMap)
		}
		writeField(m.Template())
		if m.Spec == nil {
			continue
		}
		// A layer's prose is part of what a hub reconciles against, so a binary changing only a layer changes the stamp.
		overlay := m.Spec().Overlay
		if overlay.Selector == "" && len(overlay.Documents) == 0 {
			continue
		}
		writeField(overlay.Selector)
		names := make([]string, 0, len(overlay.Documents))
		for name := range overlay.Documents {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			writeField(name)
			writeField(string(overlay.Documents[name]))
		}
		if overlay.Compose != nil {
			writeField(string(overlay.Compose(names)))
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}
