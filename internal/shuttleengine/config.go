// config.go defines the Config type, which mirrors shuttle.yaml's keys, and loads it.

package shuttleengine

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shellguard"
	"github.com/Knatte18/loomyard/internal/tentconfig"
)

// Config represents the resolved shuttle.yaml configuration.
type Config struct {
	RunDir string `yaml:"run_dir"`
	// PollIntervalMS is the wait's tick interval; a value below one second is floored to it.
	PollIntervalMS int `yaml:"poll_interval_ms"`

	LivenessEveryNPolls int `yaml:"liveness_every_n_polls"`
	// RunTimeoutMin is the fallback run deadline in minutes;
	// 0 means deadline equals start time, not "unlimited".
	RunTimeoutMin int `yaml:"run_timeout_min"`

	// StartupTimeoutS is the startup probe timeout;
	// 0 fast-fails as died and zeroes orphan sweep's protection window.
	StartupTimeoutS int `yaml:"startup_timeout_s"`

	// StartRetries is how many extra launches a start gets after an attempt that fails this way:
	// its provider died before taking its first input, and its strand was removed.
	// 0 turns the retry off.
	StartRetries int `yaml:"start_retries"`

	// KeepWarmMaxReruns is how many keep-warm re-runs one long gate wait is worth.
	// That count is the break-even against a single cache write.
	// 0 turns the long wait off.
	KeepWarmMaxReruns int `yaml:"keep_warm_max_reruns"`

	// BackgroundShellWaitMin is how many minutes an outstanding background shell of either signal may run
	// before the wait logs it and shows it in the wait marker;
	// it also expires a waiting turn end whose every outstanding task is a shell,
	// an ungated one with an output file missing into a held turn end
	// and a gated one with every output file present into a Done.
	BackgroundShellWaitMin int `yaml:"background_shell_wait_min"`

	// SubmitSettleMS is the interval between the two input-box reads that must agree before a verified send's Enter;
	// 0 reads back to back.
	SubmitSettleMS int `yaml:"submit_settle_ms"`

	// SubmitRedrawSettleMS is the first step of the doubling interval
	// at which the input box is read after an Enter to confirm the send;
	// 0 reads at once.
	SubmitRedrawSettleMS int `yaml:"submit_redraw_settle_ms"`

	// SendReadyTimeoutS is how many seconds a verified send waits for an idle session before it fails busy,
	// ending at the run's deadline for a gate send.
	SendReadyTimeoutS int `yaml:"send_ready_timeout_s"`

	// SubmitConfirmTimeoutS is how many seconds a verified send has to be seen to land before it fails.
	// The window opens just before the send's paste, and for a gate send it ends no later than the run's deadline.
	SubmitConfirmTimeoutS int `yaml:"submit_confirm_timeout_s"`

	// Engine names the engine of a spec that names none.
	// It must be a registered engine name.
	Engine string `yaml:"engine"`

	// DenyPython switches the python guard of the shell-guard table for every engine.
	// A change reaches running sessions;
	// the system-prompt sentence follows the value at launch.
	// Leave it off for a hub whose work needs Python.
	DenyPython bool `yaml:"deny_python"`

	// EditLoopEdits is how many repeat edits of one file by one agent within EditLoopWindowS make an edit loop.
	// A repeat is an edit that redoes content an earlier edit of the file in the window undid.
	// An edit back to content the file held earlier undoes the edits since, and is no repeat itself,
	// so a break restored after a test check, or edits walked back one by one, never count.
	// In an autonomous run the loop is reported to the run's parent.
	// 0 turns the watch off, and no edit hook is then installed.
	EditLoopEdits int `yaml:"edit_loop_edits"`
	// EditLoopWindowS is the window, in seconds, the edits of an edit loop fall within.
	EditLoopWindowS int `yaml:"edit_loop_window_s"`

	// RefuseRaw lists the command prefixes the shell guard refuses to run raw, from the hub's gate config.
	// No config file sets it, so it has no yaml key; it is filled on an engine's own copy of the config.
	RefuseRaw []string `yaml:"-"`

	// Languages are the rows of the hub's languages from its gate config, for the shell guard's foreign-script row.
	// No config file sets them, so they have no yaml key; they are filled on an engine's own copy of the config.
	// No row at all, or a row with no source extension, adds no foreign-script row.
	Languages []langtable.Row `yaml:"-"`

	// StrayLymDirs names the worktree root when it is not the anchor.
	// The shell guard then refuses a write into the lym directories there.
	// No config file sets it, so it has no yaml key; it is filled from the geometry a hub runner is told.
	StrayLymDirs shellguard.StrayLymDirs `yaml:"-"`

	// Agents is the hub's agents.yaml, loaded from the same directories as shuttle.yaml.
	// It answers the skills of a spec's config role and the efforts of a launch and its subagents.
	// No shuttle.yaml key sets it.
	Agents agentconfig.Config `yaml:"-"`

	// TentAgents are the kinds of agent the hub's tent.yaml starts in a tent, nil when it names none.
	// No shuttle.yaml key sets it.
	TentAgents []agentconfig.Role `yaml:"-"`
}

// withStrayLymDirs returns the config with StrayLymDirs naming worktreeRoot when anchorPath is another directory.
// Paths the shell guard row cannot carry in its texts leave StrayLymDirs unset, with a warning.
func (c Config) withStrayLymDirs(anchorPath, worktreeRoot string) Config {
	if filepath.Clean(anchorPath) == filepath.Clean(worktreeRoot) {
		return c
	}
	stray := shellguard.StrayLymDirs{Root: worktreeRoot, Anchor: anchorPath, DirNames: []string{lymdirs.LymDirName, lymdirs.DotLymDirName}}
	if err := stray.Check(); err != nil {
		logger.Warn("shuttle: the shell guard row for lym directories at the worktree root is left out", "cause", err)
		return c
	}
	c.StrayLymDirs = stray
	return c
}

// StartAllowance returns the longest a start may take:
// every launch's shuttle.startup_timeout_s, the first and each of shuttle.start_retries retries.
// It also counts the wait between attempts.
func (c Config) StartAllowance() time.Duration {
	launches := time.Duration(1+c.StartRetries) * time.Duration(c.StartupTimeoutS) * time.Second
	return launches + time.Duration(c.StartRetries)*startRetryDelay
}

// ConfigSpec returns shuttle's layered-load spec.
// It carries the template and the per-key classification, which decides which keys a local override may hold.
// It also carries the retired keys and their categories.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     "shuttle",
		Template: []byte(ConfigTemplate()),
		Categories: map[string]configengine.Category{
			"run_dir":                   configengine.CategoryCrossPair,
			"poll_interval_ms":          configengine.CategoryNone,
			"liveness_every_n_polls":    configengine.CategoryNone,
			"run_timeout_min":           configengine.CategoryNone,
			"startup_timeout_s":         configengine.CategoryNone,
			"start_retries":             configengine.CategoryNone,
			"keep_warm_max_reruns":      configengine.CategoryNone,
			"background_shell_wait_min": configengine.CategoryNone,
			"send_ready_timeout_s":      configengine.CategoryNone,
			"submit_confirm_timeout_s":  configengine.CategoryNone,
			"submit_settle_ms":          configengine.CategoryNone,
			"submit_redraw_settle_ms":   configengine.CategoryNone,
			"engine":                    configengine.CategoryNone,
			"deny_python":               configengine.CategoryGuard,
			"edit_loop_edits":           configengine.CategoryNone,
			"edit_loop_window_s":        configengine.CategoryNone,
		},
		RetiredKeys: map[string]configengine.Category{
			"claude":                        configengine.CategoryExecutable,
			"claude_deny_agent_tool":        configengine.CategoryGuard,
			"claude_deny_ask_user_question": configengine.CategoryGuard,
			"claude_prompt_cache_ttl":       configengine.CategoryNone,
			"claude_prompt_cache_ttl_roles": configengine.CategoryNone,
			"tenting":                       configengine.CategoryNone,
		},
		HubView: configengine.HubViewKeys{
			Writable: []string{
				"poll_interval_ms", "liveness_every_n_polls", "run_timeout_min", "startup_timeout_s", "start_retries",
				"keep_warm_max_reruns", "background_shell_wait_min", "send_ready_timeout_s", "submit_confirm_timeout_s",
				"submit_settle_ms", "submit_redraw_settle_ms", "engine", "edit_loop_edits", "edit_loop_window_s",
			},
			// The directory holds the prompts and settings that sessions start with.
			Shown: []string{"run_dir"},
		},
	}
}

// templateRunDir is the run_dir line of the template, which a worktree's file may hold as copied.
const templateRunDir = "${env:LYM_SHUTTLE_RUN_DIR:-}"

// checkWorktreeRunDir refuses an absolute run directory that a hub worktree's tracked file chooses:
// the orphan sweep removes folders under the run directory, and that file lands with its task.
func checkWorktreeRunDir(dirs configengine.Dirs, spec configengine.Spec, runDir string) error {
	if dirs.Board == "" || !filepath.IsAbs(runDir) {
		return nil
	}
	value, path, set, err := configengine.TopLevelValue(dirs, spec, "run_dir")
	if err != nil {
		return err
	}
	worktreeFile, applies := configengine.LayerFile(dirs, spec, configengine.LayerWorktree)
	if !set || !applies || path != worktreeFile || value == templateRunDir {
		return nil
	}
	return configengine.MarkInvalid(fmt.Errorf("shuttle config: %s is the absolute path %q in the worktree's tracked file %s, which may not choose one; "+
		"way forward: remove it with `lym config %s --layer worktree --unset run_dir`", keyName("run_dir"), runDir, path, spec.Name))
}

// LoadConfig returns the shuttle module configuration from the layer stack under dirs,
// with environment variables resolved, agents.yaml under dirs in Agents and the kinds tent.yaml names in TentAgents.
// An absent config file in every layer resolves the embedded template.
// module names the config file to read, so a caller may load a sibling file with shuttle's shape.
func LoadConfig(dirs configengine.Dirs, module string) (Config, error) {
	spec := ConfigSpec()
	spec.Name = module
	resolved, err := configengine.LoadOrTemplate(dirs, spec)
	if err != nil {
		return Config{}, err
	}

	cfg, err := configengine.Decode[Config](configModule, resolved)
	if err != nil {
		return Config{}, err
	}

	if time.Duration(cfg.PollIntervalMS)*time.Millisecond < pollFloor {
		logger.Warn("shuttle config: "+keyName("poll_interval_ms")+" is below the floor and is raised to it", "key", "poll_interval_ms", "value", cfg.PollIntervalMS, "floor_ms", pollFloor.Milliseconds())
	}

	if cfg.Engine == "" {
		return Config{}, fmt.Errorf("shuttle config: %s must name a registered engine, got an empty value", keyName(engineKey))
	}

	if cfg.StartRetries < 0 {
		return Config{}, fmt.Errorf("shuttle config: %s must not be negative, got %d", keyName("start_retries"), cfg.StartRetries)
	}

	if cfg.KeepWarmMaxReruns < 0 {
		return Config{}, fmt.Errorf("shuttle config: %s must not be negative, got %d; way forward: set it to 0 or more with lym config shuttle", keyName("keep_warm_max_reruns"), cfg.KeepWarmMaxReruns)
	}

	if cfg.BackgroundShellWaitMin <= 0 {
		return Config{}, fmt.Errorf("shuttle config: %s must be positive, got %d", keyName("background_shell_wait_min"), cfg.BackgroundShellWaitMin)
	}

	if cfg.SubmitSettleMS < 0 {
		return Config{}, fmt.Errorf("shuttle config: %s must not be negative, got %d", keyName("submit_settle_ms"), cfg.SubmitSettleMS)
	}

	if cfg.SubmitRedrawSettleMS < 0 {
		return Config{}, fmt.Errorf("shuttle config: %s must not be negative, got %d", keyName("submit_redraw_settle_ms"), cfg.SubmitRedrawSettleMS)
	}

	if cfg.SendReadyTimeoutS <= 0 {
		return Config{}, fmt.Errorf("shuttle config: %s must be positive, got %d", keyName("send_ready_timeout_s"), cfg.SendReadyTimeoutS)
	}

	if cfg.SubmitConfirmTimeoutS <= 0 {
		return Config{}, fmt.Errorf("shuttle config: %s must be positive, got %d", keyName("submit_confirm_timeout_s"), cfg.SubmitConfirmTimeoutS)
	}

	if cfg.EditLoopEdits < 0 {
		return Config{}, fmt.Errorf("shuttle config: %s must not be negative, got %d; way forward: set it to 0 to turn the edit-loop watch off, or above 0, with lym config shuttle", keyName("edit_loop_edits"), cfg.EditLoopEdits)
	}

	if cfg.EditLoopEdits > 0 && cfg.EditLoopWindowS <= 0 {
		return Config{}, fmt.Errorf("shuttle config: %s must be positive while %s is above 0, got %d; way forward: set it above 0 with lym config shuttle", keyName("edit_loop_window_s"), keyName("edit_loop_edits"), cfg.EditLoopWindowS)
	}

	if err := checkWorktreeRunDir(dirs, spec, cfg.RunDir); err != nil {
		return Config{}, err
	}

	agents, err := agentconfig.Load(dirs)
	if err != nil {
		return Config{}, err
	}
	cfg.Agents = agents
	tents, err := tentconfig.LoadConfig(dirs)
	if err != nil {
		return Config{}, err
	}
	if len(tents.Agents) > 0 {
		cfg.TentAgents = tents.Agents
	}

	return cfg, nil
}
