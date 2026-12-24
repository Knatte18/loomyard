// config.go holds the board's configuration: the Config and Outputs types, the label vocabulary, and LoadConfig.
//
// LoadConfig resolves the board config file with internal/configengine.Load, strictly checked against ConfigTemplate().
// The boardengine module never reads config files or knows their layout itself.

package boardengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"gopkg.in/yaml.v3"
)

// Config is the configuration of a board module, read from board.yaml.
// Its run-time fields, such as Path and Clock, are supplied by the caller rather than read from the file.
type Config struct {
	// Path is the absolute path to the board data directory.
	// The caller sets it, from the hub's board directory or the --board-path flag, never the config file.
	// yaml:"-" keeps the yaml.v3 unmarshaller from mapping a leftover path: key onto this field.
	Path         string `yaml:"-"`
	Readme       string `yaml:"readme"`
	DesignPrefix string `yaml:"design_prefix"`
	// DefaultRecipe is the recipe a task with no recipe field runs.
	DefaultRecipe string `yaml:"default_recipe"`
	// BundledFixesProject is the slug of the project bundled fixes go to, "" for none.
	// A draft task in it is released on its own, never waiting for the project's other draft members.
	BundledFixesProject string `yaml:"bundled_fixes_project"`
	// IntakeTrustedLogins are the GitHub logins intake trusts as the operator's own, beside the account of the hub's token.
	IntakeTrustedLogins []string `yaml:"intake_trusted_logins"`
	// Types are the type labels;
	// Labels are every other configured label, both in board.yaml order.
	// LoadConfig decodes them from the yaml node tree,
	// so the tags are inert.
	Types  []Label `yaml:"-"`
	Labels []Label `yaml:"-"`
	// SkipGit and SkipPush are populated from BOARD_SKIP_* env at the CLI entry;
	// ApplySkipEnv is the fold every CLI entry calls.
	SkipGit  bool
	SkipPush bool
	// Clock is the time a write stamps entry dates with and renders the README's ages as of;
	// nil is the wall clock.
	Clock func() time.Time `yaml:"-"`
	// BackoffSleep sleeps one delay of the push backoff between the retries of a write's push to origin;
	// nil sleeps for real.
	BackoffSleep func(time.Duration) `yaml:"-"`
	// PushLockWait bounds the board's background pusher's wait for the board's push lock and for its write lock.
	// A lock still held after it leaves the push owed;
	// zero waits fabriclayout.StatusPushLockWait.
	PushLockWait time.Duration `yaml:"-"`
	// ParentOf names the slug of an entry's parent pair, "" for the prime.
	// Reads and writes both resolve an effective owner from it;
	// nil reads every parent as the prime.
	ParentOf func(slug string) (string, error) `yaml:"-"`
	// PairExists reports whether an entry's pair exists on this machine,
	// so a write that moves or renames an entry with a pair is refused;
	// nil reads every pair as absent.
	PairExists func(slug string) bool `yaml:"-"`
	// ValidateSlug applies the pair slug rule to a task or project slug a write makes, returning the rule's refusal;
	// nil checks nothing, which is what a Board that makes no slug builds.
	ValidateSlug func(slug string) error `yaml:"-"`
	// StrandName is the full agent name of the session making the writes, "" for the operator at a terminal;
	// a run agent's name makes every write that creates or promotes a task refused.
	StrandName string `yaml:"-"`
	// HubShortname is the shortname of the board's hub, "" for none.
	// A note a run agent adds carries filed_by only when StrandName carries this shortname.
	HubShortname string `yaml:"-"`
	// SandboxOwnerRun reports whether the session is a run of another hub that owns this board's hub as a sandbox.
	// Such a run may create and promote tasks, and a caller judging another write may read the same report.
	// It is read only for a write otherwise refused, and nil reports false.
	// An error refuses the write, naming it.
	SandboxOwnerRun func() (bool, error) `yaml:"-"`
	// IntakeListing reads the intake agent's record, reporting false when none stands.
	// The caller sets it for a session of the intake agent's role and leaves it nil for every other session.
	// A board with it set judges every write against the strand's listing and refuses what the listing does not allow.
	IntakeListing func() (IntakeListing, bool, error) `yaml:"-"`
	// TriageListing reads the triage agent's record, reporting false when none stands.
	// The caller sets it for a session of the triage agent's role and leaves it nil for every other session.
	// A board with it set judges every write against the strand's record and refuses what the record does not allow.
	TriageListing func() (TriageRecord, bool, error) `yaml:"-"`
	// ForeignHub refuses the shortname of a hub that `lym creel hubs` does not list, naming why.
	// A write that gives an entry a new dependency on another hub's entry is judged by it;
	// nil refuses every such dependency.
	ForeignHub func(hub string) error `yaml:"-"`
	// ForeignEntries reads the entries of the board of the hub that a shortname names.
	// A write that adds a dependency on another hub's entry reads that board through it, so the entry is named at once;
	// nil reads none.
	ForeignEntries func(hub string) ([]Task, error) `yaml:"-"`
	// GateCallRefused reports whether the hub's gate refuses a run's agent the `lym gate test` call of words.
	// words are the call's words after `test`.
	// A write that leaves a task whose body asks its run for such a call warns, naming the call;
	// nil refuses no call.
	GateCallRefused func(words []string) bool `yaml:"-"`
	// RunPaths returns the paths the started run of a task is expected to change:
	// those its branch changed against its parent and those its plan's cards target.
	// The chaining rule reads them over the task's touches; nil, or none returned, leaves the touches.
	RunPaths func(task Task) []string `yaml:"-"`
	// ActionScripts reads the scripts the hub's config names for actions.
	// Only a write that gives an action a script, releases one from a session or starts one reads it;
	// LoadConfig sets it, and nil reads no script.
	ActionScripts func() (actionconfig.Config, error) `yaml:"-"`
}

// Label is one configured label with its description, which is empty when board.yaml gives none.
type Label struct {
	Name        string `json:"label"`
	Description string `json:"description"`
}

// ConfigOpenMaps returns the board.yaml keys whose entries are the repository's own.
// configengine carries these keys whole through reconcile and --set.
func ConfigOpenMaps() []string {
	return []string{"types", "labels"}
}

// labelNames returns the names of labels in order.
func labelNames(labels []Label) []string {
	names := make([]string, len(labels))
	for i, l := range labels {
		names[i] = l.Name
	}
	return names
}

// Outputs holds the configuration values that a board's rendering reads, derived from a Config.
type Outputs struct {
	Readme       string
	DesignPrefix string
	// DefaultRecipe is the recipe a task with no recipe field runs.
	DefaultRecipe string
	// Types is the configured type-label order, which the renderer sorts note sections by.
	Types []string
	// Labels is the configured area-label order, which the view projection lists as the board's areas.
	Labels []string
	// BeamModes reads the beam modes a render writes to disk; nil writes no mode line.
	BeamModes BeamModeReader
	// Foreign is the record of the other hubs' entries the board's entries wait on.
	// RenderToDisk reads it from the board; empty shows every such wait open and unread.
	Foreign ForeignRecord
}

// Outputs returns the values a board's rendering reads from c, with the beam mode reader this process installed.
func (c Config) Outputs() Outputs {
	return Outputs{
		Readme:        c.Readme,
		DesignPrefix:  c.DesignPrefix,
		DefaultRecipe: c.DefaultRecipe,
		Types:         labelNames(c.Types),
		Labels:        labelNames(c.Labels),
		BeamModes:     installedReader(),
	}
}

// recipeOf returns the recipe task runs: its own recipe field, or DefaultRecipe when the field is empty.
// It is the one place an empty recipe field is resolved, so the README and the run's seeding agree.
func (o Outputs) recipeOf(task Task) string {
	if task.Recipe != "" {
		return task.Recipe
	}
	return o.DefaultRecipe
}

// Vocabulary answers whether a label is a configured type label or a configured plain label.
// The zero value knows no label, which is the vocabulary of a Config that sets only Path.
type Vocabulary struct {
	Types  []string
	Labels []string
}

// Vocabulary returns the label vocabulary configured in c.
func (c Config) Vocabulary() Vocabulary {
	return Vocabulary{Types: labelNames(c.Types), Labels: labelNames(c.Labels)}
}

// IsType reports whether label is a configured type label.
func (v Vocabulary) IsType(label string) bool {
	return slices.Contains(v.Types, label)
}

// Known reports whether label is configured, as a type or as a plain label.
func (v Vocabulary) Known(label string) bool {
	return v.IsType(label) || slices.Contains(v.Labels, label)
}

// DefaultRecipeKey is the board.yaml key naming the recipe a task with no recipe field runs.
const DefaultRecipeKey = "default_recipe"

// BundledFixesProjectKey is the board.yaml key naming the project bundled fixes go to.
const BundledFixesProjectKey = "bundled_fixes_project"

// IntakeTrustedLoginsKey is the board.yaml key listing the GitHub logins intake trusts as the operator's own.
const IntakeTrustedLoginsKey = "intake_trusted_logins"

// ConfigSpec returns the board's layered-load spec.
// None of its keys may be set in the local layer.
// The list of trusted intake logins guards the operator's vetting; every other key names the board's vocabulary or files.
func ConfigSpec() configengine.Spec {
	return configengine.Spec{
		Name:     "board",
		Template: []byte(ConfigTemplate()),
		OpenMaps: ConfigOpenMaps(),
		HubWide:  true,
		Categories: map[string]configengine.Category{
			"readme":               configengine.CategoryCrossPair,
			"design_prefix":        configengine.CategoryCrossPair,
			DefaultRecipeKey:       configengine.CategoryCrossPair,
			BundledFixesProjectKey: configengine.CategoryCrossPair,
			IntakeTrustedLoginsKey: configengine.CategoryGuard,
			"types":                configengine.CategoryCrossPair,
			"labels":               configengine.CategoryCrossPair,
		},
	}
}

// LoadConfig loads and unmarshals the board module configuration strictly through the hub-wide layer stack under dirs.
// An absent `_lym/` under the hub's board dir refuses the load, as does an absent board.yaml under a present one.
// The refusal names the file and the `lym fabric reconcile` way forward.
// The built-in sketch type label leads the types unless board.yaml lists it.
// Type labels that share a handle letter with each other, with the sketch type label or with tasks are refused.
// So is a label that shares one with projects or actions.
// The refusal names the label to rename.
// The loaded config reads the hub's scripts for actions from the same board dir, each time a write asks for them.
func LoadConfig(dirs configengine.Dirs, module string) (Config, error) {
	spec := ConfigSpec()
	spec.Name = module
	configFile, _ := configengine.LayerFile(dirs, spec, configengine.BaseLayer(dirs, spec))
	notInitialized := fmt.Errorf("board config %s not initialized; run \"lym fabric reconcile\"; a session lym refuses the verb from reports status: FAILED and the orch runs it", configFile)
	if _, err := os.Stat(configFile); errors.Is(err, fs.ErrNotExist) {
		return Config{}, notInitialized
	}

	// Load and resolve the config file using the template.
	resolved, err := configengine.Load(dirs, spec)
	if err != nil {
		if errors.Is(err, configengine.ErrNotInitialized) {
			return Config{}, notInitialized
		}
		return Config{}, err
	}

	var cfg Config
	if err := yaml.Unmarshal(resolved, &cfg); err != nil {
		return Config{}, fmt.Errorf("unmarshal board config: %w", err)
	}
	cfg.DefaultRecipe = shedrun.CurrentRecipeName(cfg.DefaultRecipe)
	cfg.ActionScripts = func() (actionconfig.Config, error) {
		return actionconfig.LoadConfig(configengine.Dirs{Board: dirs.Board})
	}

	var raw struct {
		Types  yaml.Node `yaml:"types"`
		Labels yaml.Node `yaml:"labels"`
	}
	if err := yaml.Unmarshal(resolved, &raw); err != nil {
		return Config{}, fmt.Errorf("unmarshal board config: %w", err)
	}
	if cfg.Types, err = decodeLabels("types", &raw.Types); err != nil {
		return Config{}, err
	}
	if cfg.Labels, err = decodeLabels("labels", &raw.Labels); err != nil {
		return Config{}, err
	}
	cfg.Types = withUserType(withSketchType(cfg.Types))
	if err := validateTypeLetters(cfg.Types); err != nil {
		return Config{}, err
	}
	if err := checkDesignPrefix(cfg.DesignPrefix); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// checkDesignPrefix refuses a board.design_prefix that would render a design file onto a decision record's name.
// A decision record is named decision-<slug>.md, so a prefix of "decision-" is refused, the empty one included.
// A prefix that starts with "decision-" is refused too.
func checkDesignPrefix(prefix string) error {
	if strings.HasPrefix(decisionFilePrefix, prefix) || strings.HasPrefix(prefix, decisionFilePrefix) {
		name := configengine.KeyName("board", "design_prefix")
		return fmt.Errorf("%s %q would name a design file %s<slug>%s, the name of an entry's decision record: set %s in board.yaml to another value, such as \"design-\", with \"lym config board --set design_prefix=design-\"", name, prefix, decisionFilePrefix, decisionFileSuffix, name)
	}
	return nil
}

// decodeLabels reads one board.yaml key into labels in file order.
// A mapping gives each name its scalar description, where an empty or null one is the empty string;
// a sequence of names is also accepted, read with empty descriptions.
func decodeLabels(key string, node *yaml.Node) ([]Label, error) {
	switch {
	case node.Kind == 0, node.Kind == yaml.ScalarNode && node.Tag == "!!null":
		return nil, nil
	case node.Kind == yaml.MappingNode:
		labels := make([]Label, 0, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			name, desc := node.Content[i], node.Content[i+1]
			if desc.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("board.yaml: %s: the description of %q must be a scalar", key, name.Value)
			}
			text := desc.Value
			if desc.Tag == "!!null" {
				text = ""
			}
			labels = append(labels, Label{Name: name.Value, Description: text})
		}
		return labels, nil
	case node.Kind == yaml.SequenceNode:
		labels := make([]Label, 0, len(node.Content))
		for _, item := range node.Content {
			if item.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("board.yaml: %s: each entry of the list must be a label name", key)
			}
			labels = append(labels, Label{Name: item.Value})
		}
		return labels, nil
	}
	return nil, fmt.Errorf("board.yaml: %s must be a map from label to description, or a list of labels", key)
}

// OpenHub opens the board of the hub at hubPath.
// It reads the config from the hub's own Bolt checkout and points Path at its board directory.
// No worktree link is followed, and `ApplySkipEnv` is applied so render and sync behave as they do for `lym board`.
// It is told only a hub path, so it loads with no anchor and therefore no local layer.
func OpenHub(hubPath string) (*Board, error) {
	cfg, err := HubConfig(hubPath)
	if err != nil {
		return nil, err
	}
	return New(cfg), nil
}

// HubConfig loads the board config of the hub at hubPath from the hub's own Bolt checkout.
// Its Path is the hub's board directory.
// It loads with no anchor and therefore no local layer,
// and `ApplySkipEnv` is applied so render and sync behave as they do for `lym board`.
// A caller sets a seam such as BackoffSleep on it before it opens the board.
func HubConfig(hubPath string) (Config, error) {
	cfg, err := LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(hubPath)}, "board")
	if err != nil {
		return Config{}, err
	}
	cfg.Path = fabriclayout.BoardDir(hubPath)
	return ApplySkipEnv(cfg), nil
}
