// config.go — the hub-wide gate config module: its keys, strict loading and conversion to pool limits.

package gateslot

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/yamlengine"
	"github.com/Knatte18/lymnet/farmwire"
)

// RoleClause closes the way forward of a refusal that sends the caller to `lym config gate`.
// The steps need the prime, so any other session reports and the orch takes them.
const RoleClause = "; a session that is not the prime takes none of these steps; it reports status: FAILED and the orch runs them"

// roleClause ends every gate config refusal's way forward.
const roleClause = RoleClause

// Config is the resolved gate config of the hub file and this machine's override.
// The yaml tags name the gate.yaml keys.
// A Config is never unmarshalled directly; the load validates the file first.
type Config struct {
	// Slots is how many gate runs the hub executes at once.
	Slots int `yaml:"slots"`
	// BusyQuitSec is the seconds a Go test binary may keep a core busy before the watchdog quits it; 0 turns it off.
	// For a binary that gets less than 90 percent of a core, they count the CPU time it got.
	BusyQuitSec int `yaml:"busy_quit_sec"`
	// MemoryQuitMB is the megabytes a Go test binary, with every process it starts, may hold;
	// past it the memory guard kills them all, and 0 turns the guard off.
	MemoryQuitMB int `yaml:"memory_quit_mb"`
	// FixerTimeoutMin is the minutes a cold gate fixer may run before its caller stops waiting for it.
	FixerTimeoutMin int `yaml:"fixer_timeout_min"`
	// PlanTier0BudgetSec is the seconds a plan's new and changed tier0 tests may add to one tier0 run; 0 sets no budget.
	PlanTier0BudgetSec int `yaml:"plan_tier0_budget_sec"`
	// PackageBudgetSec is the seconds one Go test package may run in one tier run; 0 turns the package budget off.
	PackageBudgetSec int `yaml:"package_budget_sec"`
	// PackageBudgetExempt holds the packages with a budget of their own above PackageBudgetSec, in file order.
	// The load drops an entry whose budget is not above PackageBudgetSec, with a warning that it can go.
	PackageBudgetExempt []BudgetExemption `yaml:"package_budget_exempt"`
	// PackageCountMargin is the share by which a Go test package's counts in one tier run may rise over their baseline.
	PackageCountMargin float64 `yaml:"package_count_margin"`
	// PackageCPUFactor is the factor by which a package's CPU time in one tier run may rise over its baseline.
	// A second of slack is allowed on top.
	// The baseline is the one of the machine the run ran on, and 0 turns the CPU check off.
	PackageCPUFactor float64 `yaml:"package_cpu_factor"`
	// Format is whether a run formats and commits the source files its branch changed.
	// The run does so once the gates of a row that writes code have passed and no agent of the row edits again.
	// It is also whether the files a card gate's cold fixer leaves are formatted before the gate runs again.
	// It is also whether `lym rewrite check` formats the source files of the block it checks.
	Format bool `yaml:"format"`
	// UnusedImports is the run's removal of unused imports, made at the same point as the formatting.
	UnusedImports UnusedImportsConfig `yaml:"unused_imports"`
	// Tiers are the declared test tiers keyed tier0, tier1, and so on.
	Tiers map[string]Tier `yaml:"tiers"`
	// Gates maps a gate key to the tiers and scope that site runs.
	Gates map[string]GateKey `yaml:"gates"`
	// Scoper names the one row of the language table the config is read as: the hub's only language, or a view's.
	// It is empty for a hub of several languages, where every tier names its own.
	// The row decides every choice of the gate that differs by language.
	// One such choice is how a computed, base or card scope maps to targets.
	Scoper string `yaml:"-"`
	// Build is the build step of the language Scoper names, for each of its tiers that declares none of its own.
	// Its zero value declares none, and a declared step has a non-empty Command.
	Build BuildStep `yaml:"-"`
	// LanguageEntries holds what a hub of several languages declares for each, by row name; a hub of one leaves it nil.
	LanguageEntries map[string]LanguageEntry `yaml:"languages"`
	// Languages is the language table the load checked every named language against.
	Languages langtable.Table `yaml:"-"`
	// RefuseRaw lists the command prefixes the shell guard refuses.
	RefuseRaw []string `yaml:"refuse_raw"`
	// TierParallel holds this machine's parallel for each declared tier it overrides.
	TierParallel map[string]int `yaml:"tier_parallel"`
	// InertPaths are the path patterns of files no test reads, matched by Inert.
	InertPaths []string `yaml:"inert_paths"`
	// Risk ranks a task's change by the paths it touches, through RiskOf.
	Risk RiskConfig `yaml:"risk"`
	// Farm is the gate farm's settings.
	Farm FarmConfig `yaml:"farm"`
	// RetiredFarmSlots is the count the machine file still sets as the retired gate.farm.slots, 0 when it sets none.
	// A join with no pool of its own takes it.
	RetiredFarmSlots int `yaml:"-"`
}

// BudgetExemption is one Go test package whose time budget in a tier run is its own, above the default.
type BudgetExemption struct {
	// Package is the import path as `go test -json` names it.
	Package string `yaml:"package"`
	// BudgetSec is the seconds the package may run in one tier run.
	BudgetSec int `yaml:"budget_sec"`
}

// budgetExemptionFile is one gate.package_budget_exempt entry as it is spelled, before validation.
// Its budget is a node, because a value written through --set may arrive as a string.
type budgetExemptionFile struct {
	Package   string    `yaml:"package"`
	BudgetSec yaml.Node `yaml:"budget_sec"`
}

// PackageBudgetSecKey is the gate.yaml key of the default time budget of one Go test package in one tier run.
const PackageBudgetSecKey = "package_budget_sec"

// PackageBudgetExemptKey is the gate.yaml key of the packages whose time budget is their own.
const PackageBudgetExemptKey = "package_budget_exempt"

// PackageBudgetExemptKeyName returns the full name of the gate.yaml key of the packages whose time budget is their own.
func PackageBudgetExemptKeyName() string {
	return keyName(PackageBudgetExemptKey)
}

// PackageCountMarginKey is the gate.yaml key of the share by which a package's counts may rise over their baseline.
const PackageCountMarginKey = "package_count_margin"

// PackageCPUFactorKey is the gate.yaml key of the factor by which a package's CPU time may rise over its baseline.
const PackageCPUFactorKey = "package_cpu_factor"

// FarmConfig is the gate.yaml farm mapping; its zero value sends no run to a farm.
type FarmConfig struct {
	// Enabled lets the hub send tier runs to every farm that takes this machine's runs.
	Enabled bool `yaml:"enabled"`
	// Packages are the OS packages a tier run of the hub needs on the farm.
	// The farm machine installs them in its distribution.
	// The root step is the peer setup script that `lym peer start` writes and prints there.
	Packages []string `yaml:"packages"`
	// Toolchains are the languages gate.languages does not list whose toolchains a tier run needs on PATH on the farm.
	// The farm gets this machine's toolchain of each beside those of the listed languages,
	// and a run gets the dependencies the worktree names in each.
	Toolchains []string `yaml:"toolchains"`
	// Storage is where a farm keeps the hub's files: on its disk or in its RAM.
	Storage farmwire.Storage `yaml:"storage"`
	// TierParallel holds each farm's parallel for each tier it names: farm machine name to tier name to count.
	// A tier with no entry for the farm a run goes to runs there with the number of CPUs that farm names with the lease.
	TierParallel map[string]map[string]int `yaml:"tier_parallel"`
}

// farmFile is the gate.yaml farm mapping as it is spelled, before validation.
// A gate.farm.tier_parallel entry is a node, decoded per farm machine, because a scalar --set writes a count as a string.
type farmFile struct {
	Enabled      bool                 `yaml:"enabled"`
	Packages     []string             `yaml:"packages"`
	Toolchains   []string             `yaml:"toolchains"`
	Storage      farmwire.Storage     `yaml:"storage"`
	TierParallel map[string]yaml.Node `yaml:"tier_parallel"`
}

// UnusedImportsConfig is the gate.yaml unused_imports mapping; its zero value removes no import.
type UnusedImportsConfig struct {
	// Remove is whether a run removes the unused imports of the source files its branch changed.
	// The removal is committed once each build step of those files' languages passes without them.
	Remove bool `yaml:"remove"`
	// LeavePaths are the patterns of files the removal leaves alone, matched by Leaves.
	LeavePaths []string `yaml:"leave_paths"`
}

// Leaves reports whether the removal leaves the file at the worktree-relative slash path rel alone.
// A pattern that ends in a slash names a directory and matches every file below it, at any depth.
// Any other pattern matches as an inert path pattern does.
func (u UnusedImportsConfig) Leaves(rel string) bool {
	for _, pattern := range u.LeavePaths {
		if strings.HasSuffix(pattern, "/") && strings.HasPrefix(rel, pattern) {
			return true
		}
	}
	return matchesPattern(u.LeavePaths, rel)
}

// RiskConfig is the gate.yaml risk mapping: the path patterns that rank a task's change and each level's run profile.
// Its patterns match as the inert path patterns do; its zero value ranks no change.
type RiskConfig struct {
	// HighPaths are the patterns of paths whose change makes the whole change high risk.
	HighPaths []string `yaml:"high_paths"`
	// LowPaths are the patterns of paths a low-risk change stays inside.
	LowPaths []string `yaml:"low_paths"`
	// HighProfile names the run profile a high-risk run takes its Code-Review settings from; empty keeps the run's own.
	HighProfile string `yaml:"high_profile"`
	// LowProfile names the run profile a low-risk run takes its Code-Review settings from; empty keeps the run's own.
	LowProfile string `yaml:"low_profile"`
}

// RiskLevel ranks a task's change by the paths it touches.
type RiskLevel string

// The levels a change ranks at.
const (
	// RiskNone is a change that neither pattern list ranks, and an empty change.
	RiskNone RiskLevel = ""
	// RiskLow is a change whose every path a low-risk pattern matches, and none a high-risk one.
	RiskLow RiskLevel = "low"
	// RiskHigh is a change one of whose paths a high-risk pattern matches.
	RiskHigh RiskLevel = "high"
)

// BuildStep is a build a gate call runs once for all the tiers it belongs to that set shared_build.
type BuildStep struct {
	// Tier is the tier that declares the step as its own, empty for a language's step.
	// It says where the step is declared and not what it runs, so the step's JSON leaves it out.
	Tier string `json:"-"`
	// Language is the language row whose entry declares the step, empty for a tier's own; the JSON leaves it out too.
	Language string `json:"-"`
	// About is one line saying what the build produces.
	About string
	// Command is the shell command the build runs.
	Command string
	// Dir is the run directory relative to the worktree root, empty when gate.yaml sets none.
	Dir string
	// Env is the environment the command runs with.
	Env map[string]string
	// TimeoutMin is the minutes the build may run once its slots are held.
	TimeoutMin int
}

// buildFile is a build step as gate.yaml spells it, before defaults and validation.
type buildFile struct {
	About      string            `yaml:"about"`
	Command    string            `yaml:"command"`
	Dir        string            `yaml:"dir"`
	Env        map[string]string `yaml:"env"`
	TimeoutMin *int              `yaml:"timeout_min"`
}

// configFile is gate.yaml as it is spelled, before defaults and validation.
// A gate.tier_parallel entry is a node because a scalar --set writes it as a string.
// A gate.gates entry is a node so that an error on a bad entry can name the key it sits under.
type configFile struct {
	Slots              int                     `yaml:"slots"`
	BusyQuitSec        int                     `yaml:"busy_quit_sec"`
	MemoryQuitMB       int                     `yaml:"memory_quit_mb"`
	FixerTimeoutMin    int                     `yaml:"fixer_timeout_min"`
	PlanTier0BudgetSec int                     `yaml:"plan_tier0_budget_sec"`
	PackageBudgetSec   int                     `yaml:"package_budget_sec"`
	PackageBudget      []budgetExemptionFile   `yaml:"package_budget_exempt"`
	PackageCountMargin float64                 `yaml:"package_count_margin"`
	PackageCPUFactor   float64                 `yaml:"package_cpu_factor"`
	Format             bool                    `yaml:"format"`
	UnusedImports      UnusedImportsConfig     `yaml:"unused_imports"`
	Tiers              map[string]tierFile     `yaml:"tiers"`
	Gates              map[string]yaml.Node    `yaml:"gates"`
	Languages          map[string]languageFile `yaml:"languages"`
	RefuseRaw          []string                `yaml:"refuse_raw"`
	TierParallel       map[string]yaml.Node    `yaml:"tier_parallel"`
	InertPaths         []string                `yaml:"inert_paths"`
	Risk               RiskConfig              `yaml:"risk"`
	Farm               farmFile                `yaml:"farm"`
}

// ErrConfigAbsent is LoadConfig's error for a layer stack whose hub gate.yaml is missing.
// The way forward is `lym fabric reconcile` in a hub, which writes the file from the template.
// Outside every hub, `lym config gate` writes the worktree's own file.
var ErrConfigAbsent = errors.New("gate config absent")

// ConfigOpenMaps returns the gate.yaml keys whose entries the operator owns.
// Those entries are carried whole through reconcile and the layer stack.
func ConfigOpenMaps() []string {
	return []string{"tiers", "tier_parallel", LanguagesKey, FarmTierParallelKey}
}

// ConfigPerNameMaps returns the gate.yaml keys whose entries are named by the operator and merged name by name:
// a hub file that tunes one gate keeps the template's list for every other gate.
func ConfigPerNameMaps() []string {
	return []string{GatesKey}
}

// ConfigSpec returns gate's layered-load spec.
// These keys take a machine override:
// `gate.slots`, `gate.tier_parallel` and `gate.farm.tier_parallel`.
// Every key stays closed to the local layer.
// `gate.farm.enabled`, `gate.farm.packages` and `gate.farm.storage` are guard keys, so only the hub file sets them.
// So are `gate.package_budget_sec` and `gate.package_budget_exempt`, so no run's agent lifts its own package's budget.
// So are `gate.package_count_margin` and `gate.package_cpu_factor`, so none widens its own package's cost allowance.
// `gate.fixer_timeout_min` and `gate.memory_quit_mb` are cross-pair like `gate.busy_quit_sec`;
// a gate key's `fixer` sits inside `gate.gates`, a guard key.
// `gate.format` and the `gate.unused_imports` keys are cross-pair too, since their commits land with the change.
// `gate.tiers` and `gate.languages` run any shell command in a task worktree, so they are executable.
// The gate lists, the refused commands and the inert paths switch off or hollow a guard.
// `gate.scoper` and `gate.build` are retired: a file that holds one is read and rewritten with `gate.languages`.
// `cli_wait_sec`, `go_parallel`, `guard_tier` and `test_map_max_age_days` are retired.
// `gate.farm.slots` is retired as a machine key, which a machine file may still hold;
// it is dropped from every other file.
// `gate.farm.listen`, `gate.farm.ssh`, `gate.farm.transport` and `gate.farm.peers` are retired as machine keys too,
// and every file keeps them for a machine on an older build.
// `gate.gates.webster` is renamed to `gate.gates.weave`, so a hub keeps the tiers it set there.
// `gate.gates.webster-fix` is dropped.
// `--set` reaches one key inside a tier or a language's build step, such as `tiers.tier0.env.LYM_TEST_TIER`.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     "gate",
		Template: []byte(ConfigTemplate()),
		OpenMaps: ConfigOpenMaps(),
		OpenMapShapes: map[string]*yamlengine.Shape{
			"tiers":             yamlengine.ShapeOf(map[string]tierFile{}),
			LanguagesKey:        yamlengine.ShapeOf(map[string]languageFile{}),
			FarmTierParallelKey: yamlengine.ShapeOf(map[string]map[string]yaml.Node{}),
		},
		PerNameMaps: ConfigPerNameMaps(),
		ListMaps:    []string{LanguagesKey},
		HubWide:     true,
		Categories: map[string]configengine.Category{
			SlotsKey:                   configengine.CategoryMachine,
			"tier_parallel":            configengine.CategoryMachine,
			"busy_quit_sec":            configengine.CategoryCrossPair,
			"memory_quit_mb":           configengine.CategoryCrossPair,
			"fixer_timeout_min":        configengine.CategoryCrossPair,
			formatKey:                  configengine.CategoryCrossPair,
			unusedImportsRemoveKey:     configengine.CategoryCrossPair,
			unusedImportsLeavePathsKey: configengine.CategoryCrossPair,
			"plan_tier0_budget_sec":    configengine.CategoryGuard,
			PackageBudgetSecKey:        configengine.CategoryGuard,
			PackageBudgetExemptKey:     configengine.CategoryGuard,
			PackageCountMarginKey:      configengine.CategoryGuard,
			PackageCPUFactorKey:        configengine.CategoryGuard,
			"tiers":                    configengine.CategoryExecutable,
			GatesKey:                   configengine.CategoryGuard,
			LanguagesKey:               configengine.CategoryExecutable,
			"refuse_raw":               configengine.CategoryGuard,
			"inert_paths":              configengine.CategoryGuard,
			RiskHighPathsKey:           configengine.CategoryGuard,
			RiskLowPathsKey:            configengine.CategoryGuard,
			RiskHighProfileKey:         configengine.CategoryGuard,
			RiskLowProfileKey:          configengine.CategoryGuard,
			FarmEnabledKey:             configengine.CategoryGuard,
			FarmPackagesKey:            configengine.CategoryGuard,
			FarmToolchainsKey:          configengine.CategoryGuard,
			FarmStorageKey:             configengine.CategoryGuard,
			FarmTierParallelKey:        configengine.CategoryMachine,
		},
		HubView: configengine.HubViewKeys{Writable: []string{
			SlotsKey, "tier_parallel", "busy_quit_sec", "memory_quit_mb", "fixer_timeout_min", formatKey,
			unusedImportsRemoveKey, unusedImportsLeavePathsKey, FarmTierParallelKey,
		}},
		RetiredKeys: map[string]configengine.Category{
			"cli_wait_sec":          configengine.CategoryCrossPair,
			"go_parallel":           configengine.CategoryMachine,
			"guard_tier":            configengine.CategoryGuard,
			"test_map_max_age_days": configengine.CategoryCrossPair,
			ScoperKey:               configengine.CategoryGuard,
			BuildKey:                configengine.CategoryExecutable,
			retiredFarmSlotsKey:     configengine.CategoryMachine,
			retiredFarmListenKey:    configengine.CategoryMachine,
			retiredFarmSSHKey:       configengine.CategoryMachine,
			retiredFarmTransportKey: configengine.CategoryMachine,
			retiredFarmPeersKey:     configengine.CategoryMachine,
		},
		KeptRetiredKeys: []string{retiredFarmListenKey, retiredFarmSSHKey, retiredFarmTransportKey, retiredFarmPeersKey},
		MovedKeys:       map[string]string{GatesKey + "." + RetiredWeaveGateKey: GatesKey + "." + WeaveGateKey},
		CrossMoves: []configengine.CrossMove{
			{Module: configModule, Key: retiredFarmSlotsKey, Drop: true},
			{Module: configModule, Key: GatesKey + ".webster-fix", Drop: true},
		},
		Upgrade: ListLanguages,
	}
}

// SlotsKey is the gate.yaml key of how many gate runs the hub executes at once.
const SlotsKey = "slots"

// ConfigFiles returns the gate config files a load under dirs stacks:
// the hub file, followed by the machine file when that layer applies and the file is present.
// A machine file that cannot be statted is left out.
func ConfigFiles(dirs configengine.Dirs) []string {
	spec := ConfigSpec()
	hubFile, _ := configengine.LayerFile(dirs, spec, configengine.BaseLayer(dirs, spec))
	files := []string{hubFile}
	if machineFile, applies := configengine.LayerFile(dirs, spec, configengine.LayerMachine); applies {
		if _, err := os.Stat(machineFile); err == nil {
			files = append(files, machineFile)
		}
	}
	return files
}

// LoadConfig loads the gate config strictly through the hub-wide layer stack under dirs, machine override included:
// an absent hub file is ErrConfigAbsent, and a value out of range fails naming its key.
// Outside every hub, where dirs name no board, the file is the worktree's own.
// Its absence names `lym config gate` as the way to write it.
// Every other failure names each file that can hold the value and its way forward;
// each gate site that wraps it carries the clause.
// A failure on a hub that a lym build newer than the running one reconciled is a *configengine.NewerBuildError.
// Its way forward is the current binary instead of a config fix.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	spec := ConfigSpec()
	files := ConfigFiles(dirs)
	if _, err := os.Stat(files[0]); errors.Is(err, os.ErrNotExist) {
		if dirs.Board == "" {
			return Config{}, fmt.Errorf("%w; run \"lym config gate\" to write this worktree's own gate.yaml, creating the worktree's _lym directory first when it is absent, since the write refuses without it; a session lym refuses the verb from reports status: FAILED and the orch runs it", ErrConfigAbsent)
		}
		return Config{}, fmt.Errorf("%w; run \"lym fabric reconcile\"; a session lym refuses the verb from reports status: FAILED and the orch runs it", ErrConfigAbsent)
	}
	if err := refuseRetiredGateLists(files[0]); err != nil {
		return Config{}, err
	}
	local := ""
	if localFile, applies := configengine.LayerFile(dirs, spec, configengine.LayerLocal); applies {
		if _, err := configengine.FindBaseDir(dirs.Anchor); err == nil {
			if holdsUnits(localFile, spec) {
				local = localFile
			}
		}
	}
	resolved, err := configengine.Load(dirs, spec)
	if err != nil {
		return Config{}, classRefusal(dirs, err, files, local, true)
	}
	_, machineLayerApplies := configengine.LayerFile(dirs, spec, configengine.LayerMachine)
	cfg, err := decodeConfig(resolved, machineLayerApplies, langtable.Shipped())
	if err != nil {
		var guided guidedError
		return Config{}, classRefusal(dirs, err, files, local, !errors.As(err, &guided))
	}
	cfg.RetiredFarmSlots = retiredFarmSlots(files)
	return cfg, nil
}

// warnedRetiredFarmSlots holds each machine file whose retired gate.farm.slots this process has warned of.
var warnedRetiredFarmSlots sync.Map

// retiredFarmSlots returns the count the machine file still sets as gate.farm.slots, 0 when it sets none or no count.
// files are the hub file and, when present, the machine file.
// It warns once a process per file when the file sets the key, naming the unset that removes it,
// since the key stays in a machine file until it is unset.
func retiredFarmSlots(files []string) int {
	if len(files) < 2 {
		return 0
	}
	data, err := os.ReadFile(files[1])
	if err != nil {
		return 0
	}
	var machine struct {
		Farm struct {
			Slots yaml.Node `yaml:"slots"`
		} `yaml:"farm"`
	}
	if yaml.Unmarshal(data, &machine) != nil || machine.Farm.Slots.Kind == 0 {
		return 0
	}
	var count int
	if machine.Farm.Slots.Decode(&count) != nil || count < 1 {
		count = 0
	}
	if _, warned := warnedRetiredFarmSlots.LoadOrStore(files[1], true); !warned {
		message := "gate config: the machine file sets " + keyName(retiredFarmSlotsKey) + ", which is retired; " +
			"a farm's slots are the one pool `lym peer slots` sets on its machine"
		if count > 0 {
			message += ", and only `lym peer join` on a machine with no pool takes this count"
		}
		logger.Warn(message,
			"file", files[1], "way_forward", `run "lym config `+configModule+` --layer machine --unset `+retiredFarmSlotsKey+`" from the prime`)
	}
	return count
}

// classRefusal returns the config refusal err as a *configengine.NewerBuildError when a newer build reconciled the hub.
// Its way forward is the current binary, so it carries no config fix.
// Any other refusal is returned with the config's way forward appended when needsWayForward is set.
// Otherwise it is returned as it is.
func classRefusal(dirs configengine.Dirs, err error, files []string, local string, needsWayForward bool) error {
	refused := configengine.RefusalOfNewerBuild(dirs, buildvcs.Running(), err)
	var newer *configengine.NewerBuildError
	if errors.As(refused, &newer) || !needsWayForward {
		return refused
	}
	return withConfigWayForward(err, files, local)
}

// holdsUnits reports whether the layer file at path is readable and holds at least one config unit.
// An empty or comment-only file holds none, so removing it fixes nothing.
// An unparsable file counts as holding units.
func holdsUnits(path string, spec configengine.Spec) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	units, err := yamlengine.LeafPaths(data, spec.OpenMaps, spec.WholeEntries)
	return err != nil || len(units) > 0
}

// withConfigWayForward appends to err the way forward for a gate config that is present but unusable.
// files are the hub file and, when present, the machine file;
// local is the local override file, or "" when none takes part.
// The clause for a session that is not the prime closes every form.
func withConfigWayForward(err error, files []string, local string) error {
	removeLocal := ""
	if local != "" {
		removeLocal = fmt.Sprintf("; remove %s, which takes no gate key", local)
	}
	if len(files) < 2 {
		return fmt.Errorf("%w; fix it with \"lym config gate\" from the prime%s%s", err, removeLocal, roleClause)
	}
	hub, machine := files[0], files[1]
	return fmt.Errorf("%w; the hub file %s, the machine file %s or the file the error names holds the value: "+
		"fix the hub file with \"lym config gate\" from the prime, "+
		"and the machine file with \"lym config gate --layer machine\" from the prime, "+
		"or, when that refuses a key the machine file holds, by removing %s; "+
		"\"lym config gate --resolved\" names the layer holding each value%s%s",
		err, hub, machine, machine, removeLocal, roleClause)
}

// decodeConfig decodes and validates a stacked gate document.
// machineLayerApplies tells whether the load stacked a machine layer;
// it decides the steps the dropped-gate.tier_parallel warning names.
// Each language the document lists must be a row of languages, which the config carries, and each tier must fit the list.
// Cross-references between gate lists and tiers are never checked here.
func decodeConfig(data []byte, machineLayerApplies bool, languages langtable.Table) (Config, error) {
	var file configFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return Config{}, fmt.Errorf("unmarshal gate config: %w", err)
	}
	if file.Slots < 1 {
		return Config{}, fmt.Errorf("config key %q: %d; want at least 1", keyName(SlotsKey), file.Slots)
	}
	if file.BusyQuitSec < 0 {
		return Config{}, fmt.Errorf("config key %q: %d; want at least 0", keyName(busyQuitSecKey), file.BusyQuitSec)
	}
	if file.MemoryQuitMB < 0 {
		return Config{}, fmt.Errorf("config key %q: %d; want at least 0", keyName("memory_quit_mb"), file.MemoryQuitMB)
	}
	if file.PlanTier0BudgetSec < 0 {
		return Config{}, fmt.Errorf("config key %q: %d; want at least 0", keyName("plan_tier0_budget_sec"), file.PlanTier0BudgetSec)
	}
	if file.FixerTimeoutMin < 1 {
		return Config{}, fmt.Errorf("config key %q: %d; want at least 1", keyName("fixer_timeout_min"), file.FixerTimeoutMin)
	}
	if file.PackageBudgetSec < 0 {
		return Config{}, fmt.Errorf("config key %q: %d; want at least 0", keyName(PackageBudgetSecKey), file.PackageBudgetSec)
	}
	exempt, err := decodeBudgetExemptions(file.PackageBudget, file.PackageBudgetSec)
	if err != nil {
		return Config{}, err
	}
	if file.PackageCountMargin < 0 {
		return Config{}, fmt.Errorf("config key %q: %g; want at least 0", keyName(PackageCountMarginKey), file.PackageCountMargin)
	}
	if file.PackageCPUFactor != 0 && file.PackageCPUFactor < 1 {
		return Config{}, fmt.Errorf("config key %q: %g; want at least 1, or 0 to turn the CPU check off", keyName(PackageCPUFactorKey), file.PackageCPUFactor)
	}
	tiers, err := decodeTiers(file.Tiers)
	if err != nil {
		return Config{}, err
	}
	gates, err := decodeGates(file.Gates)
	if err != nil {
		return Config{}, err
	}
	listed, err := decodeLanguages(file.Languages, languages)
	if err != nil {
		return Config{}, err
	}
	listed.Tiers = tiers
	if err := checkTiersTogether(listed); err != nil {
		return Config{}, err
	}
	if err := decodeRefuseRaw(file.RefuseRaw); err != nil {
		return Config{}, err
	}
	tierParallel, err := applyTierParallel(file.TierParallel, tiers, machineLayerApplies)
	if err != nil {
		return Config{}, err
	}
	for i, name := range file.Farm.Toolchains {
		if slices.Contains(file.Farm.Toolchains[:i], name) {
			return Config{}, fmt.Errorf("config key %q: %q is listed twice; want each language once", keyName(FarmToolchainsKey), name)
		}
	}
	if storage := file.Farm.Storage; storage != farmwire.StorageDisk && storage != farmwire.StorageRAM {
		return Config{}, fmt.Errorf("config key %q: %q; want %s or %s",
			keyName(FarmStorageKey), storage, farmwire.StorageDisk, farmwire.StorageRAM)
	}
	farmParallel, err := decodeFarmTierParallel(file.Farm.TierParallel, tiers, machineLayerApplies)
	if err != nil {
		return Config{}, err
	}
	return Config{
		Farm: FarmConfig{
			Enabled: file.Farm.Enabled, Packages: file.Farm.Packages,
			Toolchains: file.Farm.Toolchains, Storage: file.Farm.Storage, TierParallel: farmParallel,
		},
		Slots:               file.Slots,
		BusyQuitSec:         file.BusyQuitSec,
		MemoryQuitMB:        file.MemoryQuitMB,
		FixerTimeoutMin:     file.FixerTimeoutMin,
		PlanTier0BudgetSec:  file.PlanTier0BudgetSec,
		PackageBudgetSec:    file.PackageBudgetSec,
		PackageBudgetExempt: exempt,
		PackageCountMargin:  file.PackageCountMargin,
		PackageCPUFactor:    file.PackageCPUFactor,
		Format:              file.Format,
		UnusedImports:       file.UnusedImports,
		Tiers:               tiers,
		Gates:               gates,
		Scoper:              listed.Scoper,
		Build:               listed.Build,
		LanguageEntries:     listed.LanguageEntries,
		Languages:           languages,
		RefuseRaw:           file.RefuseRaw,
		TierParallel:        tierParallel,
		InertPaths:          file.InertPaths,
		Risk:                file.Risk,
	}, nil
}

// decodeBudgetExemptions reads the gate.package_budget_exempt entries against the default budget defaultSec.
// An entry whose budget is not above defaultSec is dropped with a warning that it can go,
// so a raised default never stops the gate.
func decodeBudgetExemptions(entries []budgetExemptionFile, defaultSec int) ([]BudgetExemption, error) {
	key := keyName(PackageBudgetExemptKey)
	var exempt []BudgetExemption
	seen := map[string]bool{}
	for _, entry := range entries {
		if strings.TrimSpace(entry.Package) == "" {
			return nil, fmt.Errorf("config key %q: an entry names no package; want entries such as {package: example.com/m/p, budget_sec: 300}", key)
		}
		budget, err := strconv.Atoi(entry.BudgetSec.Value)
		if entry.BudgetSec.Kind != yaml.ScalarNode || err != nil || budget < 0 {
			return nil, fmt.Errorf("config key %q: package %q has budget_sec %q; want an integer of at least 0", key, entry.Package, entry.BudgetSec.Value)
		}
		if seen[entry.Package] {
			return nil, fmt.Errorf("config key %q: package %q is listed twice; want one entry per package", key, entry.Package)
		}
		seen[entry.Package] = true
		if budget <= defaultSec {
			logger.Warn("gate config: a "+key+" entry's budget is not above "+keyName(PackageBudgetSecKey)+", so the entry is ignored and can go",
				"package", entry.Package, "budget_sec", budget, "default_sec", defaultSec)
			continue
		}
		exempt = append(exempt, BudgetExemption{Package: entry.Package, BudgetSec: budget})
	}
	return exempt, nil
}

// decodeFarmTierParallel reads the gate.farm.tier_parallel entries:
// per farm machine name, a mapping of tier name to a count of at least 1.
// A scalar --set writes the counts as strings.
// An entry for a tier the config does not declare is dropped with a warning that names the steps removing it,
// and a farm left with no entry is left out.
func decodeFarmTierParallel(entries map[string]yaml.Node, tiers map[string]Tier, machineLayerApplies bool) (map[string]map[string]int, error) {
	counts := make(map[string]map[string]int, len(entries))
	for _, farm := range sortedKeys(entries) {
		farmKey := FarmTierParallelKey + "." + farm
		node := entries[farm]
		var perTier map[string]yaml.Node
		if node.Kind != yaml.MappingNode || node.Decode(&perTier) != nil {
			return nil, fmt.Errorf("config key %q: %q; want a mapping of tier name to count under the farm machine's name, such as %s",
				keyName(farmKey), node.Value, keyName(FarmTierParallelKey+".<farm machine>.<tier>"))
		}
		farmCounts := make(map[string]int, len(perTier))
		for _, name := range sortedKeys(perTier) {
			tierNode := perTier[name]
			count, err := strconv.Atoi(tierNode.Value)
			if tierNode.Kind != yaml.ScalarNode || err != nil || count < 1 {
				return nil, fmt.Errorf("config key %q: %q; want an integer of at least 1", keyName(farmKey+"."+name), tierNode.Value)
			}
			if _, declared := tiers[name]; !declared {
				logger.Warn("gate config: a "+keyName(FarmTierParallelKey)+" entry names a tier the hub does not declare, so it is dropped", "farm", farm, "tier", name, "way_forward", undeclaredTierParallelWayForward(farmKey, name, machineLayerApplies))
				continue
			}
			farmCounts[name] = count
		}
		if len(farmCounts) > 0 {
			counts[farm] = farmCounts
		}
	}
	return counts, nil
}

// decodeBuild validates the build step of the tier or language that declared names, and fills its defaults;
// a build with no key set is no step and decodes to the zero BuildStep.
func decodeBuild(declared BuildStep, file buildFile) (BuildStep, error) {
	if file.About == "" && file.Command == "" && file.Dir == "" && len(file.Env) == 0 && file.TimeoutMin == nil {
		return BuildStep{}, nil
	}
	step := declared
	step.About, step.Command, step.Dir, step.Env = file.About, file.Command, file.Dir, file.Env
	refuse := func(field, want string) error {
		return fmt.Errorf("config key %q: %s", step.KeyName()+"."+field, want)
	}
	if strings.TrimSpace(file.Command) == "" {
		return BuildStep{}, refuse("command", "missing; want the shell command the build runs")
	}
	if file.TimeoutMin == nil {
		return BuildStep{}, refuse("timeout_min", "missing; want at least 1")
	}
	if *file.TimeoutMin < 1 {
		return BuildStep{}, refuse("timeout_min", fmt.Sprintf("%d; want at least 1", *file.TimeoutMin))
	}
	step.TimeoutMin = *file.TimeoutMin
	return step, nil
}

// ResolveCommandDir returns the directory a hub command whose configured dir is dir runs in:
// the anchored directory anchorDir when dir is empty; dir itself when absolute;
// otherwise dir joined onto the worktree root worktreeRoot.
// One dir value means one directory in every config file.
func ResolveCommandDir(worktreeRoot, anchorDir, dir string) string {
	switch {
	case dir == "":
		return anchorDir
	case filepath.IsAbs(dir):
		return dir
	default:
		return filepath.Join(worktreeRoot, dir)
	}
}

// StatCommandDir returns the existing directory a hub command whose configured dir is dir runs in.
// It resolves dir against worktreeRoot and anchorDir.
func StatCommandDir(worktreeRoot, anchorDir, dir string) (string, error) {
	resolved := ResolveCommandDir(worktreeRoot, anchorDir, dir)
	if info, err := os.Stat(resolved); err == nil && info.IsDir() {
		return resolved, nil
	}
	return resolved, fmt.Errorf("dir %q resolves to %s, which is no existing directory; want an existing directory, absolute or relative to the worktree root, or no dir to run in the worktree's anchor", dir, resolved)
}

// CheckDirs loads the gate config under dirs and refuses a tier or build dir that is no existing directory.
// Relative dirs resolve against worktreeRoot, and an unset dir resolves to anchorDir.
// It also refuses two build steps that share a command and dir but not their env or timeout_min.
// An unset dir counts there as anchorDir.
func CheckDirs(dirs configengine.Dirs, worktreeRoot, anchorDir string) error {
	cfg, err := LoadConfig(dirs)
	if err != nil {
		return err
	}
	for _, key := range sortedKeys(cfg.Tiers) {
		if _, err := StatCommandDir(worktreeRoot, anchorDir, cfg.Tiers[key].Dir); err != nil {
			return useRefusal("key %q: %v", keyName("tiers."+key+".dir"), err)
		}
	}
	for _, build := range cfg.declaredBuilds() {
		if _, err := StatCommandDir(worktreeRoot, anchorDir, build.Dir); err != nil {
			return useRefusal("key %q: %v", build.KeyName()+".dir", err)
		}
	}
	anchor, err := filepath.Rel(worktreeRoot, anchorDir)
	if err != nil {
		return err
	}
	if err := checkBuildsAgree(cfg.WithDefaultDir(anchor).declaredBuilds()); err != nil {
		return useRefusal("%v", err)
	}
	return nil
}

// Inert reports whether the worktree-relative slash path rel matches a gate.inert_paths pattern.
func (c Config) Inert(rel string) bool {
	return matchesPattern(c.InertPaths, rel)
}

// matchesPattern reports whether the worktree-relative slash path rel matches one of patterns:
// a pattern without a slash matches the path's base name, a pattern with one matches the whole path.
// A pattern path.Match rejects matches nothing.
func matchesPattern(patterns []string, rel string) bool {
	for _, pattern := range patterns {
		subject := rel
		if !strings.Contains(pattern, "/") {
			subject = path.Base(rel)
		}
		if matched, err := path.Match(pattern, subject); err == nil && matched {
			return true
		}
	}
	return false
}

// RiskOf returns the risk level of a change whose worktree-relative slash paths are paths.
// A path a gate.risk.high_paths pattern matches makes it high.
// Otherwise it is low when a gate.risk.low_paths pattern matches every path, and none when one escapes them.
// An empty change ranks at none.
func (c Config) RiskOf(paths []string) RiskLevel {
	if len(paths) == 0 {
		return RiskNone
	}
	if slices.ContainsFunc(paths, func(rel string) bool { return matchesPattern(c.Risk.HighPaths, rel) }) {
		return RiskHigh
	}
	if slices.ContainsFunc(paths, func(rel string) bool { return !matchesPattern(c.Risk.LowPaths, rel) }) {
		return RiskNone
	}
	return RiskLow
}

// RiskProfile returns the run profile gate.risk names for level, empty when it names none.
func (c Config) RiskProfile(level RiskLevel) string {
	switch level {
	case RiskHigh:
		return c.Risk.HighProfile
	case RiskLow:
		return c.Risk.LowProfile
	}
	return ""
}

// guidedError marks a decode refusal that already carries its own way forward, so it takes no generic clause.
type guidedError struct{ error }

// Unwrap returns the marked refusal, for `errors.Is` and `errors.As`.
func (e guidedError) Unwrap() error { return e.error }

// refuseRetiredGateLists refuses a hub file whose gates entry is still in the retired list shape.
// It goes before the layered load, which would refuse the list as a bare shape mismatch against the template.
func refuseRetiredGateLists(hubFile string) error {
	data, err := os.ReadFile(hubFile)
	if err != nil {
		return nil
	}
	var document yaml.Node
	if yaml.Unmarshal(data, &document) != nil || document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	gates := mappingValue(document.Content[0], GatesKey)
	if gates == nil || gates.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(gates.Content); i += 2 {
		if gates.Content[i+1].Kind == yaml.SequenceNode {
			return fmt.Errorf("config key %q: the retired list shape; write it as a mapping with tiers and scope, such as {tiers: [0], scope: diff}, with \"lym config gate\" from the prime%s", keyName(GatesKey+"."+gates.Content[i].Value), roleClause)
		}
	}
	return nil
}

// FixerTimeout returns the bound on a cold gate fixer's run as a duration.
func (c Config) FixerTimeout() time.Duration {
	return time.Duration(c.FixerTimeoutMin) * time.Minute
}

// MemoryQuit returns the memory a test binary may hold before the memory guard kills it, `gate.memory_quit_mb` in bytes.
// It is 0 when the guard is off.
func (c Config) MemoryQuit() int64 {
	return int64(c.MemoryQuitMB) << 20
}

// decodeGates decodes the gates entries into keys and validates each key's scope, lints and fixer.
func decodeGates(entries map[string]yaml.Node) (map[string]GateKey, error) {
	gates := make(map[string]GateKey, len(entries))
	for _, name := range sortedKeys(entries) {
		node := entries[name]
		path := keyName("gates." + name)
		var key GateKey
		if err := node.Decode(&key); err != nil {
			return nil, fmt.Errorf("config key %q: %w", path, err)
		}
		switch key.Scope {
		case scopeCard:
			if name != CardGateKey && name != BatchGateKey {
				return nil, guidedError{fmt.Errorf("config key %q: scope card is only for the card and batch keys; fix it with \"lym config gate\" from the prime%s", path, roleClause)}
			}
		case scopeDiff, ScopeOwn, scopeAll, ScopeMarked:
		case retiredScopeCoverage:
			return nil, guidedError{fmt.Errorf("config key %q: scope coverage is retired, since the gate no longer selects tests from the coverage maps; set %s to diff with \"lym config gate\" from the prime%s", path, path+".scope", roleClause)}
		default:
			return nil, guidedError{fmt.Errorf("config key %q: scope %q; want card, diff, own, all or marked; fix it with \"lym config gate\" from the prime%s", path, key.Scope, roleClause)}
		}
		for _, lint := range key.Lints {
			if lint != LintComments && lint != LintPattern && lint != LintTiers {
				return nil, guidedError{fmt.Errorf("config key %q: lint %q; want %s, %s or %s; fix it with \"lym config gate\" from the prime%s", path, lint, LintComments, LintPattern, LintTiers, roleClause)}
			}
		}
		if key.Fixer != "" {
			if name != CardGateKey {
				return nil, guidedError{fmt.Errorf("config key %q: a fixer is only for the card key, since only its agent call hands a red verdict to a fixer; remove fixer from that key with \"lym config gate\" from the prime%s", path+".fixer", roleClause)}
			}
			if _, err := modelspec.Parse(key.Fixer); err != nil {
				return nil, guidedError{fmt.Errorf("config key %q: %q is no model-spec: %v; set a model-spec such as sonnet[medium], or \"\" to turn the fixer off, with \"lym config gate\" from the prime%s", path+".fixer", key.Fixer, err, roleClause)}
			}
		}
		gates[name] = key
	}
	return gates, nil
}

// Limits converts the config to the pool limits, gate.busy_quit_sec as a duration.
// Tier0Parallel is tier0's effective parallel, or 0 when the config declares no tier0.
func (c Config) Limits() Limits {
	return Limits{
		Slots:         c.Slots,
		Tier0Parallel: c.Tiers[tierKey(0)].Parallel,
		BusyQuit:      time.Duration(c.BusyQuitSec) * time.Second,
	}
}

// mappingKeyIndex returns the index of key in mapping's Content, or -1 when the mapping holds no such key.
func mappingKeyIndex(mapping *yaml.Node, key string) int {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return i
		}
	}
	return -1
}

// mappingValue returns the value node of key in mapping, or nil when the mapping holds no such key.
func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	at := mappingKeyIndex(mapping, key)
	if at < 0 {
		return nil
	}
	return mapping.Content[at+1]
}
