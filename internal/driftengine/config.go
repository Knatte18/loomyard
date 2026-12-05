// config.go defines the drift module's configuration: the Config and CommandStep types that mirror drift.yaml's keys.
//
// It holds ConfigTemplate, ConfigSpec and LoadConfig, which loads the file strictly.
// The module is hub-wide, so every path here is told by the caller.

package driftengine

import (
	_ "embed"
	"fmt"
	"path"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/yamlengine"
	"gopkg.in/yaml.v3"
)

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default YAML template for the drift config module.
func ConfigTemplate() string {
	return configTemplate
}

// ConfigModule is the config module name drift.yaml is loaded under.
const ConfigModule = "drift"

// JudgeAskParentKeyName returns the full name of the key that has the judge rule with the run's parent.
func JudgeAskParentKeyName() string {
	return configengine.KeyName(ConfigModule, KeyJudgeAskParent)
}

// expectModelKey is the drift.yaml key holding the model-spec of the session that seals a task's expectation.
const expectModelKey = "expect_model"

// ExpectModel names the setting holding the model-spec of the session that seals a task's expectation.
var ExpectModel = shuttleengine.ModelKey{Module: ConfigModule, Key: expectModelKey}

// baselineDirPlaceholder is the placeholder a declared command holds for the baseline directory.
// A capture writes that directory, and a compare reads it.
const baselineDirPlaceholder = "{baseline_dir}"

// metaDirPlaceholder is the optional placeholder a declared command holds for the capture's metadata directory.
// A capture writes its provenance there, such as the commit it ran at and its capture time, and drift never compares it.
const metaDirPlaceholder = "{meta_dir}"

// Step names of the two command steps.
const (
	stepCapture = "capture"
	stepCompare = "compare"
)

// The values of the `drift.diff` key.
const (
	// DiffLines compares the two capture directories line by line in Go, against the expectation the expect agent writes.
	DiffLines = "lines"
	// DiffCommand runs the declared compare command and judges its result.
	DiffCommand = "command"
)

// hubOnlyWayForward is the way forward a task's run settings are refused with for a key only the hub's drift.yaml sets.
const hubOnlyWayForward = "set it in the hub's drift.yaml with lym config drift --set <key>=<value> from the prime"

// CommandStep is one declared drift command: the shell command, its run directory and the environment it runs with.
// The zero CommandStep is an undeclared step.
type CommandStep struct {
	// Command is the shell command the step runs, holding the {baseline_dir} placeholder and optionally {meta_dir}.
	Command string `yaml:"command"`
	// Dir is the run directory, absolute or relative to the worktree root; empty means the worktree's anchored directory.
	Dir string `yaml:"dir"`
	// Env is the environment the command runs with, over the process environment.
	Env map[string]string `yaml:"env"`
	// TimeoutMin is the minutes the command may run.
	TimeoutMin int `yaml:"timeout_min"`
}

// Config represents the resolved drift.yaml configuration.
type Config struct {
	// Enabled switches the Drift rows on through their entry gate.
	Enabled bool
	// Capture is the declared capture step, or the zero CommandStep.
	Capture CommandStep
	// Compare is the declared compare step, or the zero CommandStep.
	Compare CommandStep
	// Diff is how a run compares a capture with the baseline: DiffLines or DiffCommand.
	Diff string
	// KeyPatterns are regular expressions, tried in order, that key a captured line; each has the groups `key` and `value`.
	KeyPatterns []string
	// Volatile is what the diff ignores under DiffLines, from the keys `drift.volatile_files` and `drift.volatile_keys`.
	Volatile Volatile
	// ExpectModel is the model-spec of the expect agent.
	ExpectModel string
	// JudgeModel is the model-spec of the judge.
	JudgeModel string
	// JudgeInteractive makes the judge a session with the operator in its pane, who decides each ruling.
	JudgeInteractive bool
	// JudgeAskParent has the judge ask the run's parent orch to agree with its rulings before they are stored.
	JudgeAskParent bool
	// JudgeParentTimeoutMin is the minutes from the judge's ask to the parent to its deadline; it is a positive integer.
	JudgeParentTimeoutMin int
	// Scope is the task's regression scope, ScopeOff or ScopeFull, which Drift-Baseline records with no agent.
	// An empty scope records full.
	Scope string
	// Autonomous is the run's autonomy, which no layer spells; ApplyAutonomy sets it.
	Autonomous bool
}

// The drift keys the run's autonomy forces.
const (
	KeyJudgeAskParent   = "judge_ask_parent"
	keyJudgeInteractive = "judge_interactive"
)

// ApplyAutonomy returns cfg with Autonomous set where the settlement table has lym take the judge's ruling at level.
// There it also forces JudgeAskParent on and JudgeInteractive off,
// so the judge asks the run's parent and never waits on an operator.
// It rewrites no layer file, so autonomy off restores each key's layered value at the next load.
func ApplyAutonomy(cfg Config, level stopclass.Level) Config {
	cfg.Autonomous = stopclass.Decide(stopclass.ActionDriftJudge, level, true) == stopclass.VerdictLym
	if cfg.Autonomous {
		cfg.JudgeAskParent, cfg.JudgeInteractive = true, false
	}
	return cfg
}

// AutonomyForcedSetting answers the value the run's autonomy forces on the drift key, and whether it forces one.
// Every key but drift.judge_ask_parent and drift.judge_interactive is not forced.
func AutonomyForcedSetting(key string) (value bool, forced bool) {
	switch key {
	case KeyJudgeAskParent:
		return true, true
	case keyJudgeInteractive:
		return false, true
	}
	return false, false
}

// configFile is drift.yaml as it is spelled, before defaults and validation.
type configFile struct {
	Enabled          bool     `yaml:"enabled"`
	Capture          stepFile `yaml:"capture"`
	Compare          stepFile `yaml:"compare"`
	Diff             string   `yaml:"diff"`
	KeyPatterns      []string `yaml:"key_patterns"`
	VolatileFiles    []string `yaml:"volatile_files"`
	VolatileKeys     []string `yaml:"volatile_keys"`
	ExpectModel      string   `yaml:"expect_model"`
	JudgeModel       string   `yaml:"judge_model"`
	JudgeInteractive bool     `yaml:"judge_interactive"`
	JudgeAskParent   bool     `yaml:"judge_ask_parent"`
	// JudgeParentTimeoutMin is drift.judge_parent_timeout_min.
	JudgeParentTimeoutMin int    `yaml:"judge_parent_timeout_min"`
	Scope                 string `yaml:"scope"`
}

// stepFile is a command step as drift.yaml spells it; TimeoutMin is a pointer so a missing key reads apart from a zero.
type stepFile struct {
	Command    string            `yaml:"command"`
	Dir        string            `yaml:"dir"`
	Env        map[string]string `yaml:"env"`
	TimeoutMin *int              `yaml:"timeout_min"`
}

// ConfigOpenMaps returns the drift.yaml keys whose value is the operator's own mapping.
// configengine carries such a value whole through reconcile and --set.
func ConfigOpenMaps() []string {
	return []string{stepCapture, stepCompare}
}

// ConfigSpec returns drift's layered-load spec.
// drift.capture and drift.compare run commands, so they are executable keys and closed to the local layer.
// drift.diff, drift.key_patterns, drift.volatile_files and drift.volatile_keys decide what counts as drift,
// so they are guard keys.
// A task's run settings that set one are refused, with the hub's drift.yaml as the way forward.
// Both steps carry the shape their decode gives them.
// `--set` writes a step whole, such as `capture={command: ..., timeout_min: 30}`.
// It also reaches one key inside a step, such as `capture.env.NAME`, and refuses a key a step lacks.
// skip and verify_max_runs are retired keys.
// The load drops one that a task's run settings still carry, and a reconcile prunes it from a hub base.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     ConfigModule,
		Template: []byte(ConfigTemplate()),
		HubWide:  true,
		OpenMaps: ConfigOpenMaps(),
		OpenMapShapes: map[string]*yamlengine.Shape{
			stepCapture: yamlengine.ShapeOf(stepFile{}),
			stepCompare: yamlengine.ShapeOf(stepFile{}),
		},
		Categories: map[string]configengine.Category{
			"enabled":           configengine.CategoryNone,
			stepCapture:         configengine.CategoryExecutable,
			stepCompare:         configengine.CategoryExecutable,
			"diff":              configengine.CategoryGuard,
			"key_patterns":      configengine.CategoryGuard,
			"volatile_files":    configengine.CategoryGuard,
			"volatile_keys":     configengine.CategoryGuard,
			expectModelKey:      configengine.CategoryNone,
			"judge_model":       configengine.CategoryNone,
			"judge_interactive": configengine.CategoryNone,
			"judge_ask_parent":  configengine.CategoryNone,
			"scope":             configengine.CategoryNone,

			"judge_parent_timeout_min": configengine.CategoryNone,
		},
		RetiredKeys: map[string]configengine.Category{
			"verify_max_runs": configengine.CategoryNone,
			"skip":            configengine.CategoryNone,
		},
		HubOnlyWayForward: map[string]string{
			"diff":           hubOnlyWayForward,
			"key_patterns":   hubOnlyWayForward,
			"volatile_files": hubOnlyWayForward,
			"volatile_keys":  hubOnlyWayForward,
		},
	}
}

// LoadConfig loads and validates the drift module's configuration strictly through the hub-wide layer stack under dirs.
// A declared step needs a command holding {baseline_dir} and a timeout_min of at least 1;
// an all-empty step is undeclared and loads as the zero CommandStep.
// A drift.scope must be empty, off or full; a stored partial is refused.
// A drift.diff must be lines or command, and diff command needs a declared compare.
// Every drift.key_patterns entry must compile with the named groups key and value.
// Every drift.volatile_files entry must be a valid glob,
// and no drift.volatile_files or drift.volatile_keys entry may be blank.
// drift.judge_parent_timeout_min must be at least 1.
// Every refusal names the key and lym config drift as the way forward.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.Load(dirs, ConfigSpec())
	if err != nil {
		if strings.Contains(err.Error(), "not initialized") {
			return Config{}, fmt.Errorf("not initialized here; run \"lym fabric reconcile\"")
		}
		return Config{}, err
	}

	var file configFile
	if err := yaml.Unmarshal(resolved, &file); err != nil {
		return Config{}, fmt.Errorf("unmarshal drift config: %w", err)
	}

	capture, err := decodeStep(stepCapture, file.Capture)
	if err != nil {
		return Config{}, err
	}
	compare, err := decodeStep(stepCompare, file.Compare)
	if err != nil {
		return Config{}, err
	}
	if file.Diff != DiffLines && file.Diff != DiffCommand {
		return Config{}, refuseKey("diff", fmt.Sprintf("%q; want %s or %s", file.Diff, DiffLines, DiffCommand))
	}
	if _, err := CompileKeyPatterns(file.KeyPatterns); err != nil {
		return Config{}, refuseKey("key_patterns", err.Error())
	}
	if file.Diff == DiffCommand && compare.Command == "" {
		return Config{}, refuseKey(stepCompare, "not declared under diff: command; want the command that compares a capture with the baseline")
	}
	if err := checkVolatile(file.VolatileFiles, file.VolatileKeys); err != nil {
		return Config{}, err
	}
	for key, spec := range map[string]string{expectModelKey: file.ExpectModel, "judge_model": file.JudgeModel} {
		if _, err := modelspec.Parse(spec); err != nil {
			return Config{}, refuseKey(key, err.Error())
		}
	}
	if err := checkScope(file.Scope); err != nil {
		return Config{}, err
	}
	if file.JudgeParentTimeoutMin < 1 {
		return Config{}, refuseKey("judge_parent_timeout_min", fmt.Sprintf("%d; want a positive integer", file.JudgeParentTimeoutMin))
	}
	return Config{
		Scope:                 file.Scope,
		Enabled:               file.Enabled,
		Capture:               capture,
		Compare:               compare,
		Diff:                  file.Diff,
		KeyPatterns:           file.KeyPatterns,
		Volatile:              Volatile{Files: file.VolatileFiles, Keys: file.VolatileKeys},
		ExpectModel:           file.ExpectModel,
		JudgeModel:            file.JudgeModel,
		JudgeInteractive:      file.JudgeInteractive,
		JudgeAskParent:        file.JudgeAskParent,
		JudgeParentTimeoutMin: file.JudgeParentTimeoutMin,
	}, nil
}

// refuseKey builds the refusal of a drift config key, naming the key and its way forward.
func refuseKey(key, want string) error {
	return fmt.Errorf("config key %q: %s; way forward: fix it with lym config drift", keyName(key), want)
}

// checkVolatile refuses a blank entry of either list and a file pattern that is no valid glob.
func checkVolatile(files, keys []string) error {
	for _, pattern := range files {
		if strings.TrimSpace(pattern) == "" {
			return refuseKey("volatile_files", "holds a blank entry; want a file name or a glob")
		}
		if _, err := path.Match(pattern, ""); err != nil {
			return refuseKey("volatile_files", fmt.Sprintf("%q: %v; want a file name or a glob", pattern, err))
		}
	}
	for _, key := range keys {
		if strings.TrimSpace(key) == "" {
			return refuseKey("volatile_keys", "holds a blank entry; want a key "+keyName("key_patterns")+" reads")
		}
	}
	return nil
}

// checkScope refuses a scope other than empty, off or full, a stored partial included.
// The refusal names the key and its ways forward, the task's run_settings among them, since a task sets its scope there.
func checkScope(scope string) error {
	switch scope {
	case "", ScopeOff, ScopeFull:
		return nil
	}
	return fmt.Errorf("config key %q: %q; want %s, %s, or empty for %s; way forward: fix it in the board entry's run_settings, or with lym config drift", keyName("scope"), scope, ScopeOff, ScopeFull, ScopeFull)
}

// decodeStep validates one declared command step and fills its defaults.
// A step with no key set is undeclared and decodes to the zero CommandStep.
func decodeStep(name string, file stepFile) (CommandStep, error) {
	if file.Command == "" && file.Dir == "" && len(file.Env) == 0 && file.TimeoutMin == nil {
		return CommandStep{}, nil
	}
	if strings.TrimSpace(file.Command) == "" {
		return CommandStep{}, refuseKey(name+".command", "missing; want the shell command the step runs")
	}
	if !strings.Contains(file.Command, baselineDirPlaceholder) {
		return CommandStep{}, refuseKey(name+".command", "holds no "+baselineDirPlaceholder+"; want the placeholder where the command reads or writes the baseline")
	}
	if file.TimeoutMin == nil {
		return CommandStep{}, refuseKey(name+".timeout_min", "missing; want at least 1")
	}
	if *file.TimeoutMin < 1 {
		return CommandStep{}, refuseKey(name+".timeout_min", fmt.Sprintf("%d; want at least 1", *file.TimeoutMin))
	}
	return CommandStep{Command: file.Command, Dir: file.Dir, Env: file.Env, TimeoutMin: *file.TimeoutMin}, nil
}

// CheckDirs loads the drift config under dirs and refuses a declared step whose dir is no existing directory.
// The dir is resolved in the worktree at worktreeRoot, whose anchored directory is anchorDir.
// A hub-wide drift config write runs it against the prime.
// So a dir that would fail every capture or compare is refused when it is written.
func CheckDirs(dirs configengine.Dirs, worktreeRoot, anchorDir string) error {
	cfg, err := LoadConfig(dirs)
	if err != nil {
		return err
	}
	steps := []struct {
		name string
		step CommandStep
	}{{stepCapture, cfg.Capture}, {stepCompare, cfg.Compare}}
	for _, declared := range steps {
		if declared.step.Command == "" {
			continue
		}
		if _, err := gateslot.StatCommandDir(worktreeRoot, anchorDir, declared.step.Dir); err != nil {
			return refuseKey(declared.name+".dir", err.Error())
		}
	}
	return nil
}

// CheckRetiredPlaceholders loads the drift config under dirs and, while drift is enabled, refuses a retired placeholder.
// It refuses a step a run executes that still holds {skip_file}, with the refusal the step itself would meet.
// Preflight runs it, so a leftover the reconcile could not remove stops a run before its first agent.
// The stop comes there, not at a Drift row.
// The compare runs only under diff command, so under diff lines its command is left alone.
func CheckRetiredPlaceholders(dirs configengine.Dirs) error {
	cfg, err := LoadConfig(dirs)
	if err != nil {
		return err
	}
	if !cfg.Enabled {
		return nil
	}
	if err := refuseSkipFilePlaceholder(siteCapture, stepCapture, cfg.Capture.Command); err != nil {
		return err
	}
	if cfg.Diff != DiffCommand {
		return nil
	}
	return refuseSkipFilePlaceholder(siteCompare, stepCompare, cfg.Compare.Command)
}

// Step returns the declared capture or compare step.
// An undeclared step is refused with the way to declare it, so no row or verb runs an empty command.
func (c Config) Step(name string) (CommandStep, error) {
	var step CommandStep
	switch name {
	case stepCapture:
		step = c.Capture
	case stepCompare:
		step = c.Compare
	default:
		return CommandStep{}, fmt.Errorf("drift: %q is not a command step; want %s or %s", name, stepCapture, stepCompare)
	}
	if step.Command == "" {
		return CommandStep{}, fmt.Errorf("drift: %s is not declared; way forward: declare it with lym config drift --set '%s={command: ..., timeout_min: N}'", name, name)
	}
	return step, nil
}

// StepWithHubEnv returns the declared capture or compare step, its env laid over the env config module's variables.
// The variables are loaded under dirs, so the command runs with both and the step's value wins a name both hold.
// A refused step and an env config that fails to load are errors.
func (c Config) StepWithHubEnv(name string, dirs configengine.Dirs) (CommandStep, error) {
	step, err := c.Step(name)
	if err != nil {
		return CommandStep{}, err
	}
	hubEnv, err := envconfig.LoadConfig(dirs)
	if err != nil {
		return CommandStep{}, err
	}
	step.Env = hubEnv.Beneath(step.Env)
	return step, nil
}
