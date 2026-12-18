// config.go declares the beam config module, beam.yaml: its template, its layered-load spec and LoadConfig.

package dobbyengine

import (
	_ "embed"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns beam.yaml's default YAML template.
func ConfigTemplate() string {
	return configTemplate
}

// The keys of beam.yaml's per-task settings, which only the per-task lookup reads.
// They are declared once, in beamsetting.
const (
	// PullRequestKey decides whether a task's landing goes through a GitHub pull request.
	PullRequestKey = beamsetting.PullRequestKey
	// LandNoticeKey decides whether dobby posts a line to the orch once a task's run lands or ends without landing.
	// A landed motif run's line goes whatever it reads, and so does the line of a landing that changed nothing.
	LandNoticeKey = beamsetting.LandNoticeKey
	// AutonomyKey decides which steps lym and the orch take about a task's work without the operator.
	AutonomyKey = beamsetting.AutonomyKey
	// AccountKey decides the Claude account a worktree's sessions run under.
	AccountKey = beamsetting.AccountKey
	// TaskAccountKey decides the Claude account the tasks below the prime or a beam run under, apart from its orch's.
	TaskAccountKey = beamsetting.TaskAccountKey
)

// AutonomyLevel is a beam.autonomy level: which steps lym and the orch take about a task's work without the operator.
// The orch settles the halts of the runs it parents at every level.
// Its text is the value a layer sets, and a halt notice's autonomy stamp carries it.
type AutonomyLevel = stopclass.Level

// The levels of beam.autonomy, declared once in stopclass.
const (
	// AutonomyHalts gives the orch the start queue and the runs' own settings.
	// It leaves the board's notes and drafts and the hub-wide steps to the operator.
	AutonomyHalts AutonomyLevel = stopclass.LevelHalts
	// AutonomyFull has the autonomy module and the orch take every step they may without asking;
	// only a knock-off reaches the operator.
	AutonomyFull AutonomyLevel = stopclass.LevelFull
)

// moduleActs reports whether the settlement table gives the autonomy module action at reading.
func moduleActs(action stopclass.Action, reading stopclass.Reading) bool {
	return stopclass.Decide(action, reading) == stopclass.VerdictModule
}

// readCells returns what cells reads, and no override for a nil cells.
func readCells(cells func() AutonomyCells) AutonomyCells {
	if cells == nil {
		return AutonomyCells{}
	}
	return cells()
}

// The values of beam.pull_request, declared once in beamsetting.
const (
	// PullRequestReview lands through a pull request whose review ends on the operator's word.
	// The word is given on GitHub or through `lym loom pr-continue`, with a PR-Review session in the task's window.
	PullRequestReview = beamsetting.PullRequestReview
	// PullRequestOff lands with no pull request unless GitHub's rules for the parent branch require one.
	PullRequestOff = beamsetting.PullRequestOff
	// PullRequestTrail lands through a pull request squash-merged on GitHub at once, with no review.
	PullRequestTrail = beamsetting.PullRequestTrail
	// PullRequestMergeIn lands a beam's merge task by a true merge with no pull request.
	// No layer may set it: LookupPullRequest answers it for a beam's merge task alone.
	PullRequestMergeIn = beamsetting.PullRequestMergeIn
)

// The values of beam.land_notice, declared once in beamsetting.
const (
	// LandNoticeOn sends the landing notice.
	LandNoticeOn = beamsetting.LandNoticeOn
	// LandNoticeOff sends none.
	LandNoticeOff = beamsetting.LandNoticeOff
)

// RunWatchKey is the per-task key deciding which changes of a task's run dobby mails the orch, and its values.
// They are declared once, in beamsetting.
const (
	// RunWatchKey names the key.
	RunWatchKey = beamsetting.RunWatchKey
	// RunWatchStops mails a line for each stop of the run.
	RunWatchStops = beamsetting.RunWatchStops
	// RunWatchRows mails a line for every change of the run.
	RunWatchRows = beamsetting.RunWatchRows
	// RunWatchOff mails none.
	RunWatchOff = beamsetting.RunWatchOff
)

// WindowPlacementKey is the per-task key deciding which desktop a task's terminal window is placed on.
const WindowPlacementKey = beamsetting.WindowPlacementKey

// PlanAheadKey is the per-task key deciding whether dobby may start a task ahead of unlanded dependencies.
const PlanAheadKey = beamsetting.PlanAheadKey

// GateHostKey is the per-task key deciding where the gate's tier runs of a task's worktree go.
const GateHostKey = beamsetting.GateHostKey

// MaxRunsKey is the worktree-wide key capping how many runs dobby drives at once.
const MaxRunsKey = "max_runs"

// HubMaxRunsKey is the key capping how many runs the dobbies of the prime and every beam drive at once on one machine.
// Only the value the prime's config stack resolves applies.
const HubMaxRunsKey = "hub_max_runs"

// The keys of the prime's dobby's intake and triage; only the value the prime's config stack resolves applies.
const (
	// IntakeIntervalMinKey is the minutes between two listings of the hub's open issues.
	// It applies where the settlement table's intake row gives the autonomy module the step.
	IntakeIntervalMinKey = "intake_interval_min"
	// TriageWaitHKey is the hours since its creation after which a covered note still a note comes back:
	// a triage line lists it as due, and a sweep line takes it.
	// Each dobby reads its own worktree's value, and the orch reads its own worktree's value.
	TriageWaitHKey = "triage_wait_h"
)

// The fewest each intake and triage key takes.
const (
	minIntakeIntervalMin = 5
	minTriageWaitH       = 1
)

// Config is the resolved beam.yaml's worktree-wide keys.
// The per-task keys, the ones TaskSettingKeys returns, are read only through their Lookup functions and LookupWithSource.
type Config struct {
	// MaxRuns is the most runs dobby drives at once; 0 starts none.
	MaxRuns int `yaml:"max_runs"`
	// HubMaxRuns is the most runs the dobbies of the whole hub drive at once on this machine; 0 starts none.
	// Only the prime's resolved value applies, so a beam's own layers never change the cap.
	HubMaxRuns int `yaml:"hub_max_runs"`
	// BoardTidyEvery is the landings between board tidies; 0 never tidies.
	BoardTidyEvery int `yaml:"board_tidy_every"`
	// BoardTidyTimeoutMin is the minutes the board-tidy agent may run.
	BoardTidyTimeoutMin int `yaml:"board_tidy_timeout_min"`
	// TaskHeadroom is the fewest free tasks under the cgroup task limit for dobby to start a run; 0 never holds a start.
	TaskHeadroom int `yaml:"task_headroom"`
	// AdoptFixTries is the most fix tasks a failed adopt check files for the worktree's subject between two hand adopts; 0 files none.
	AdoptFixTries int `yaml:"adopt_fix_tries"`
	// DobbyMemoryMaxMiB is the memory cap, in MiB, of the scope the dobby moves into once it holds its lock; 0 sets no cap.
	DobbyMemoryMaxMiB int `yaml:"dobby_memory_max_mib"`
	// GateHoldFactor times a tier's gate.tiers.<tier>.timeout_min is how long a run may hold a gate slot unnoticed.
	// 0 sends no gate-hold notice and opens no gate stall.
	GateHoldFactor float64 `yaml:"gate_hold_factor"`
	// GateHoldMin is the minutes the gate-hold bound is for a holder with no tier or a tier with no timeout.
	// It is also the minutes of awake time a running verify of a run's tree runs before its stall opens.
	GateHoldMin int `yaml:"gate_hold_min"`
	// HaltChaseMin is the minutes a stall stands before the orch is chased about it.
	// It is also the minutes between that chase and each later one,
	// and the minutes the second chase stands before the stall is posted to Slack as a knock-off.
	HaltChaseMin int `yaml:"halt_chase_min"`
	// IntakeIntervalMin is the minutes between two listings of the hub's open issues by the prime's dobby.
	// It applies where the intake row gives the autonomy module the step.
	IntakeIntervalMin int `yaml:"intake_interval_min"`
	// TriageWaitH is the hours since its creation after which a covered note still a note comes back:
	// a triage line lists it as due, and a sweep line takes it.
	// Each dobby reads its own worktree's value, and the orch reads its own worktree's value.
	TriageWaitH int `yaml:"triage_wait_h"`
	// OrchWakeBatched is beam.orch_wake_batched, a comma-separated list of batchable event classes.
	// The runs under the worktree leave the events of those classes to the dobby's batched report.
	OrchWakeBatched string `yaml:"orch_wake_batched"`
	// ReportBatchMin is beam.report_batch_min, the minutes between two batched reports of the dobby.
	ReportBatchMin int `yaml:"report_batch_min"`
	// Piecer is beam.piecer, the model-spec the dobby's piecer runs on.
	Piecer string `yaml:"piecer"`
	// PiecerTimeoutMin is beam.piecer_timeout_min, the minutes one piecer may run before its stop goes on to the orch.
	PiecerTimeoutMin int `yaml:"piecer_timeout_min"`
	// TriageAgent is beam.triage_agent, the model-spec the dobby's triage agent runs on.
	TriageAgent string `yaml:"triage_agent"`
	// TriageAgentTimeoutMin is beam.triage_agent_timeout_min, the minutes one triage agent may run.
	// Past them its line goes on to the orch.
	TriageAgentTimeoutMin int `yaml:"triage_agent_timeout_min"`
	// Answerer is beam.answerer, the model-spec the autonomy module's answerer runs on.
	Answerer string `yaml:"answerer"`
	// AnswererTimeoutMin is beam.answerer_timeout_min, the minutes one answerer may run.
	// Past them its question goes on to the orch.
	AnswererTimeoutMin int `yaml:"answerer_timeout_min"`
}

// ConfigSpec returns beam's layered-load spec: a per-worktree module.
// beam.hub_max_runs and beam.dobby_memory_max_mib bound what the hub's worktrees share on one machine.
// Each takes a machine override in place of a local one.
// beam.pull_request decides how a task lands, never what lands,
// so a task's run settings may set it like beam.land_notice.
// test_map_upkeep, test_map_every and test_map_batch are retired: a layer that still holds one loads as if it did not,
// and a reconcile prunes it.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:        beamsetting.Module,
		Template:    []byte(ConfigTemplate()),
		PerNameMaps: ConfigPerNameMaps(),
		Categories: map[string]configengine.Category{
			beamsetting.AutonomyCellsKey: configengine.CategoryGuard,
			MaxRunsKey:                   configengine.CategoryNone,
			HubMaxRunsKey:                configengine.CategoryMachine,
			"board_tidy_every":           configengine.CategoryNone,
			"board_tidy_timeout_min":     configengine.CategoryNone,
			"task_headroom":              configengine.CategoryNone,
			PullRequestKey:               configengine.CategoryNone,
			LandNoticeKey:                configengine.CategoryNone,
			AutonomyKey:                  configengine.CategoryNone,
			RunWatchKey:                  configengine.CategoryNone,
			WindowPlacementKey:           configengine.CategoryNone,
			PlanAheadKey:                 configengine.CategoryNone,
			GateHostKey:                  configengine.CategoryNone,
			AccountKey:                   configengine.CategoryNone,
			TaskAccountKey:               configengine.CategoryNone,
			"adopt_fix_tries":            configengine.CategoryNone,
			dobbyMemoryMaxKey:            configengine.CategoryMachine,
			gateHoldFactorKey:            configengine.CategoryNone,
			gateHoldMinKey:               configengine.CategoryNone,
			haltChaseMinKey:              configengine.CategoryNone,
			IntakeIntervalMinKey:         configengine.CategoryNone,
			TriageWaitHKey:               configengine.CategoryNone,

			beamsetting.OrchWakeBatchedKey:       configengine.CategoryNone,
			beamsetting.ReportBatchMinKey:        configengine.CategoryNone,
			beamsetting.PiecerKey:                configengine.CategoryNone,
			beamsetting.PiecerTimeoutMinKey:      configengine.CategoryNone,
			beamsetting.TriageAgentKey:           configengine.CategoryNone,
			beamsetting.TriageAgentTimeoutMinKey: configengine.CategoryNone,
			beamsetting.AnswererKey:              configengine.CategoryNone,
			beamsetting.AnswererTimeoutMinKey:    configengine.CategoryNone,
			beamsetting.TriageCadenceKey:         configengine.CategoryNone,
			beamsetting.TriageTypesKey:           configengine.CategoryNone,
			beamsetting.TriageQuietMinKey:        configengine.CategoryNone,
			beamsetting.TriageBatchMinKey:        configengine.CategoryNone,
			beamsetting.TriageBatchCountKey:      configengine.CategoryNone,
		},
		RetiredKeys: map[string]configengine.Category{
			"test_map_upkeep": configengine.CategoryNone,
			"test_map_every":  configengine.CategoryNone,
			"test_map_batch":  configengine.CategoryNone,
		},
	}
}

// LoadConfig resolves beam.yaml strictly from the layer stack under dirs, since dobby only ever runs inside a hub.
// A negative value is refused, naming its key.
// So is a beam.gate_hold_factor that is negative or not finite, and a beam.gate_hold_min or beam.halt_chase_min below 1.
// So is a beam.intake_interval_min below 5.
// So is a beam.triage_wait_h, beam.report_batch_min or beam.piecer_timeout_min below 1.
// So is a beam.triage_agent_timeout_min or beam.answerer_timeout_min below 1.
// So is a beam.orch_wake_batched naming a class other than run-notice, landing or lym-settle, the batchable ones.
// A resolved per-task key holding a value it does not take is refused too.
// beam.pull_request takes review, off or trail, and beam.land_notice takes on or off.
// beam.run_watch takes stops, rows or off, and beam.autonomy takes halts or full.
// beam.window_placement takes "", off, same or next, and beam.plan_ahead takes true or false.
// beam.gate_host takes auto, local, farm or farm-first, and beam.account takes auto or a letter A to Z.
// beam.account also takes an older build's default, which reads as auto.
// An older build's account number 1 to 26 reads as the letter at that position.
// beam.task_account takes what beam.account takes, or "" to leave the tasks on beam.account.
// beam.triage_cadence takes immediate, batch or off, and beam.triage_types takes a text naming at least one label.
// beam.triage_quiet_min and beam.triage_batch_min take a whole number of at least 1.
// beam.triage_batch_count takes one of at least 0.
// beam.autonomy_cells is passed over, so a hand-edited override never stops a load.
// CheckAutonomyCells checks it on a write.
// A write the per-task lookup would refuse is therefore refused when it is made.
// A per-task value that only the hub's default file holds is not checked:
// no task takes a value from that file, and the hub reconcile reports it with the file to move it to.
func LoadConfig(dirs configengine.Dirs) (Config, error) {
	resolved, err := configengine.Load(dirs, ConfigSpec())
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := yaml.Unmarshal(resolved, &cfg); err != nil {
		return Config{}, configengine.MarkInvalid(fmt.Errorf("unmarshal beam config: %w", err))
	}
	for _, key := range []struct {
		name  string
		value int
	}{
		{MaxRunsKey, cfg.MaxRuns},
		{HubMaxRunsKey, cfg.HubMaxRuns},
		{"board_tidy_every", cfg.BoardTidyEvery},
		{"board_tidy_timeout_min", cfg.BoardTidyTimeoutMin},
		{"task_headroom", cfg.TaskHeadroom},
		{"adopt_fix_tries", cfg.AdoptFixTries},
		{dobbyMemoryMaxKey, cfg.DobbyMemoryMaxMiB},
	} {
		if key.value < 0 {
			return Config{}, configengine.MarkInvalid(fmt.Errorf("config key %q is %d: must not be negative; way forward: fix it with `lym config beam --set %s=<value>`", keyName(key.name), key.value, key.name))
		}
	}
	// A NaN or an infinity passes a sign check and makes a bound every hold is past.
	if factor := cfg.GateHoldFactor; math.IsNaN(factor) || math.IsInf(factor, 0) || factor < 0 {
		return Config{}, configengine.MarkInvalid(fmt.Errorf("config key %q is %v: must be a finite number that is not negative; way forward: fix it with `lym config beam --set %s=<value>`", keyName(gateHoldFactorKey), factor, gateHoldFactorKey))
	}
	for _, key := range []struct {
		name         string
		value, least int
	}{
		{gateHoldMinKey, cfg.GateHoldMin, 1},
		{haltChaseMinKey, cfg.HaltChaseMin, 1},
		{IntakeIntervalMinKey, cfg.IntakeIntervalMin, minIntakeIntervalMin},
		{TriageWaitHKey, cfg.TriageWaitH, minTriageWaitH},
		{beamsetting.ReportBatchMinKey, cfg.ReportBatchMin, 1},
		{beamsetting.PiecerTimeoutMinKey, cfg.PiecerTimeoutMin, 1},
		{beamsetting.TriageAgentTimeoutMinKey, cfg.TriageAgentTimeoutMin, 1},
		{beamsetting.AnswererTimeoutMinKey, cfg.AnswererTimeoutMin, 1},
	} {
		if key.value < key.least {
			return Config{}, configengine.MarkInvalid(fmt.Errorf("config key %q is %d: must be at least %d; way forward: fix it with `lym config beam --set %s=<value>`", keyName(key.name), key.value, key.least, key.name))
		}
	}
	// A hand-back or a chase batched would reach the operator through its chase's knock-off post before the orch saw it.
	batchable := hubevents.BatchableClasses()
	for _, class := range splitCommaList(cfg.OrchWakeBatched) {
		if !slices.Contains(batchable, class) {
			return Config{}, configengine.MarkInvalid(fmt.Errorf("config key %q names %s, which is no batchable event class: it lists only %s; way forward: fix it with `lym config beam --set %s=<classes>`",
				keyName(beamsetting.OrchWakeBatchedKey), class, strings.Join(batchable, ", "), beamsetting.OrchWakeBatchedKey))
		}
	}
	var perTask map[string]any
	if err := yaml.Unmarshal(resolved, &perTask); err != nil {
		return Config{}, configengine.MarkInvalid(fmt.Errorf("unmarshal beam config: %w", err))
	}
	// The refusal's way forward must write the layer that holds the value.
	stack, err := configengine.StackLayers(dirs, ConfigSpec())
	if err != nil {
		return Config{}, err
	}
	for _, key := range TaskSettingKeys() {
		origin := stack.Origins[key].Layer
		_, err := checkTaskSetting(key, perTask[key], "the resolved beam.yaml", origin == configengine.LayerLocal)
		if err != nil && origin == configengine.LayerDefault {
			// A worktree's own file would only cover the hub file's value there, so the way forward names the hub file.
			return Config{}, fmt.Errorf("%w; the value is the hub's, in %s: set it with `lym config beam --layer default --set %s=<value>` from the hub's prime worktree",
				err, configengine.ConfigFile(dirs.Board, ConfigSpec().Name), key)
		}
		if err != nil {
			return Config{}, err
		}
	}
	return cfg, nil
}

// beamSetCommand returns the command a way forward opens a set of a beam key with.
// local says the value to replace sits in a worktree's local file, which the command then writes.
func beamSetCommand(local bool) string {
	if local {
		return "lym config beam --layer local"
	}
	return "lym config beam"
}

// CheckLocalValues refuses a local-layer beam document holding a value its key does not take.
// It checks only the per-task keys, the ones TaskSettingKeys returns.
// The refusal is marked [configengine.ErrInvalid] and names the key, the values it takes and the way forward.
func CheckLocalValues(document []byte) error {
	var keys map[string]any
	if err := yaml.Unmarshal(document, &keys); err != nil {
		return configengine.MarkInvalid(fmt.Errorf("unmarshal beam run settings: %w", err))
	}
	for _, key := range TaskSettingKeys() {
		value, set := keys[key]
		if !set {
			continue
		}
		if _, err := checkTaskSetting(key, value, "the task's run_settings", false); err != nil {
			return err
		}
	}
	return nil
}

// checkTaskSetting returns the per-task key's value as text, or refuses a value its key does not take.
// where names the file or layer the value was read from, for the refusal.
// local says a worktree's local file holds the value.
// A refusal is marked [configengine.ErrInvalid] and names the key, the values it takes and the way forward.
// beam.autonomy takes the text halts or full.
// A boolean or an earlier level name, off included, is refused with the level written in its place.
// beam.plan_ahead takes a YAML boolean alone, answered "true" or "false".
// beam.account takes auto or a letter A to Z, answered as auto or the letter.
// It also takes what an older build wrote: default, answered as auto.
// It takes an account number from 1 to 26 too, a YAML integer or text, answered as its plain decimal text.
// The engine reads that text as the letter at that position.
// It counts as listed even while the hub's list lacks the letter.
// A larger number has no letter and is refused.
// beam.task_account takes the same, and "" too, answered as "", which sets nothing.
// beam.triage_cadence takes immediate, batch or off.
// beam.triage_types takes a text naming at least one label, answered as given.
// beam.triage_quiet_min, beam.triage_batch_min and beam.triage_batch_count take a whole number.
// It is answered as its decimal text.
// A whole number is a YAML integer, or a float64 with no fraction as a board entry's JSON run_settings hold one.
func checkTaskSetting(key string, value any, where string, local bool) (string, error) {
	if key == TaskAccountKey && value == "" {
		return "", nil
	}
	if key == AccountKey || key == TaskAccountKey {
		text, isText := value.(string)
		if number, isInt := value.(int); isInt {
			text, isText = strconv.Itoa(number), true
		}
		if isText {
			switch letter, form := beamsetting.ReadAccount(text); form {
			case beamsetting.AccountFormAuto:
				return beamsetting.AccountAuto, nil
			case beamsetting.AccountFormLetter:
				return letter, nil
			case beamsetting.AccountFormLegacyNumber:
				return text, nil
			case beamsetting.AccountFormUnlettered:
				return "", configengine.MarkInvalid(fmt.Errorf("config key %q in %s is %v, an account number above 26, which has no letter in %s; way forward: set %s or a letter of that list with `%s --set %s=<value>` in that worktree",
					keyName(key), where, value, configengine.KeyName(beamsetting.AccountLettersModule, beamsetting.AccountLettersKey), beamsetting.AccountAuto, beamSetCommand(local), key))
			}
		}
		return "", configengine.MarkInvalid(fmt.Errorf("config key %q in %s is %v: must be %s; way forward: fix it with `%s --set %s=<value>` in that worktree", keyName(key), where, value, beamsetting.AccountFormsText, beamSetCommand(local), key))
	}
	if key == PlanAheadKey {
		if flag, isBool := value.(bool); isBool {
			return strconv.FormatBool(flag), nil
		}
		return "", configengine.MarkInvalid(fmt.Errorf("config key %q in %s is %v: must be true or false; way forward: fix it with `%s --set %s=<true|false>` in that worktree, or in the task's run_settings for its next run", keyName(key), where, value, beamSetCommand(local), key))
	}
	if key == AutonomyKey {
		text, isText := value.(string)
		levels := beamsetting.AutonomyValues()
		if isText && slices.Contains(levels, text) {
			return text, nil
		}
		if flag, isBool := value.(bool); isBool {
			text = strconv.FormatBool(flag)
		}
		for _, renames := range []map[string]map[string]string{renamedAutonomyBooleans(), renamedAutonomyLevels(), renamedAutonomyOff()} {
			if level, renamed := renames[key][text]; renamed {
				return "", configengine.MarkInvalid(fmt.Errorf("config key %q in %s is %v, a level renamed %s; way forward: write %s in its place in %s, with `%s --set %s=%s` for a worktree's file",
					keyName(key), where, value, level, level, where, beamSetCommand(local), key, level))
			}
		}
		return "", configengine.MarkInvalid(fmt.Errorf("config key %q in %s is %v: must be one of %v; way forward: fix it with `%s --set %s=<%s>` in that worktree, or in the task's run_settings for its next run", keyName(key), where, value, levels, beamSetCommand(local), key, strings.Join(levels, "|")))
	}
	if takes, counted := triageTakes[key]; counted {
		if text, takenValue := checkTriageValue(key, value); takenValue {
			return text, nil
		}
		return "", configengine.MarkInvalid(fmt.Errorf("config key %q in %s is %v: must be %s; way forward: fix it with `%s --set %s=<value>` in that worktree, or in the task's run_settings for its next run",
			keyName(key), where, value, takes, beamSetCommand(local), key))
	}
	allowed := beamsetting.LandNoticeValues()
	switch key {
	case beamsetting.TriageCadenceKey:
		allowed = beamsetting.TriageCadenceValues()
	case PullRequestKey:
		allowed = beamsetting.PullRequestValues()
	case RunWatchKey:
		allowed = beamsetting.RunWatchValues()
	case WindowPlacementKey:
		allowed = beamsetting.WindowPlacementValues()
	case GateHostKey:
		allowed = beamsetting.GateHostValues()
	}
	text, isText := value.(string)
	if isText {
		for _, candidate := range allowed {
			if text == candidate {
				return text, nil
			}
		}
	}
	choices := fmt.Sprint(allowed)
	if key == WindowPlacementKey {
		return "", configengine.MarkInvalid(fmt.Errorf("config key %q in %s is %v: must be one of %s; way forward: fix it in the task's or its project's run_settings, "+
			"or with `%s --set %s=<value>` in the beam or prime that sets it; a task's, note's or plain project's own file never decides it, so remove it there with `%s --unset %s`",
			keyName(key), where, value, choices, beamSetCommand(local), key, beamSetCommand(local), key))
	}
	return "", configengine.MarkInvalid(fmt.Errorf("config key %q in %s is %v: must be one of %s; way forward: fix it with `%s --set %s=<value>` in that worktree, or in the task's run_settings for its next run", keyName(key), where, value, choices, beamSetCommand(local), key))
}
