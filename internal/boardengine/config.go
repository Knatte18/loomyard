// config.go holds the board's configuration: the Config and Outputs types, the label vocabulary, and LoadConfig.
//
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
	// Path is the absolute path to the board data directory, set by the caller and never read from the config file.
	Path         string `yaml:"-"`
	Readme       string `yaml:"readme"`
	DesignPrefix string `yaml:"design_prefix"`
	// DefaultRecipe is the recipe a task with no recipe field runs.
	DefaultRecipe string `yaml:"default_recipe"`
	// BundledFixesProject is the slug of the project bundled fixes go to, "" for none.
	// A draft task in it is released on its own, never waiting for the project's other draft members.
	BundledFixesProject string `yaml:"bundled_fixes_project"`
	// IntakeTrustedLogins are the GitHub logins the hub trusts as the operator's own, beside the account of its token.
	// They hold for issues taken in and for comments on a run's pull request.
	IntakeTrustedLogins []string `yaml:"intake_trusted_logins"`
	// Types are the type labels;
	// Labels are every other configured label, both in board.yaml order.
	Types  []Label `yaml:"-"`
	Labels []Label `yaml:"-"`
	// SkipGit and SkipPush are set from the BOARD_SKIP_* env.
	SkipGit  bool
	SkipPush bool
	// Clock returns the time a write stamps entry dates with and renders the README's ages as of;
	// nil returns the wall clock.
	Clock func() time.Time `yaml:"-"`
	// BackoffSleep sleeps one delay of the push backoff between the retries of a write's push to origin;
	// nil sleeps for real.
	BackoffSleep func(time.Duration) `yaml:"-"`
	// PushLockWait bounds the background pusher's wait for the board's push lock and for its write lock.
	// A lock still held after it leaves the push owed;
	// zero means the default wait.
	PushLockWait time.Duration `yaml:"-"`
	// ParentOf returns the slug of the parent pair of the entry named slug, "" for the prime;
	// nil reads every parent as the prime.
	ParentOf func(slug string) (string, error) `yaml:"-"`
	// PairExists reports whether the pair of the entry named slug exists on this machine;
	// nil reads every pair as absent.
	PairExists func(slug string) bool `yaml:"-"`
	// RunUnfinished reports whether an entry has a run that has not ended, whatever its board status reads,
	// so a write that sets the entry to draft is refused;
	// nil reads every run as absent.
	RunUnfinished func(slug string) bool `yaml:"-"`
	// ValidateSlug returns the refusal of the pair slug rule for slug, a task or project slug a write makes;
	// nil checks nothing.
	ValidateSlug func(slug string) error `yaml:"-"`
	// StrandName is the full agent name of the session making the writes, "" for the operator at a terminal;
	// a run agent's name makes every write that creates, promotes or releases a task refused,
	// and every change of a run status but to done, or of a done task or project to another status or kind.
	StrandName string `yaml:"-"`
	// HubShortname is the shortname of the board's hub, "" for none.
	// A note a run agent adds carries filed_by only when StrandName carries this shortname.
	// Its run's project is its default only then too.
	HubShortname string `yaml:"-"`
	// SandboxOwnerRun reports whether the session is a run of another hub that owns this board's hub as a sandbox.
	// Such a run may create, promote and release tasks, change a run status and reopen a done task or project;
	// nil reports false.
	SandboxOwnerRun func() (bool, error) `yaml:"-"`
	// IntakeListing returns the intake agent's record, and false when none stands.
	// Set it only in a session of the intake agent's role; leave it nil in every other session.
	// With it set, every write must be allowed by the strand's listing.
	IntakeListing func() (IntakeListing, bool, error) `yaml:"-"`
	// TriageListing returns the triage agent's record, and false when none stands.
	// Set it only in a session of the triage agent's role; leave it nil in every other session.
	// With it set, every write must be allowed by the strand's record.
	TriageListing func() (TriageRecord, bool, error) `yaml:"-"`
	// ForeignHub refuses the shortname of a hub that `lym creel hubs` does not list, naming why;
	// nil refuses every foreign hub.
	ForeignHub func(hub string) error `yaml:"-"`
	// ForeignEntries returns the entries of the board of the hub that a shortname names;
	// nil returns none.
	ForeignEntries func(hub string) ([]Task, error) `yaml:"-"`
	// GateCallRefused reports whether the hub's gate refuses a run's agent the `lym gate test` call of words.
	// words are the call's words after `test`; nil refuses no call.
	GateCallRefused func(words []string) bool `yaml:"-"`
	// RunPaths returns the paths a started run of a task is expected to change:
	// those its branch changed against its parent and those its plan's cards target.
	// The task's touches are added while it has no plan, and when a target of the plan names no path;
	// nil returns none.
	RunPaths func(task Task) []string `yaml:"-"`
	// IsFile reports whether a repository-relative path is a file of the hub's prime worktree,
	// so that two tasks that list it share a file also when its name has no extension.
	// A file that only a branch has created reads as none;
	// nil reports no file.
	IsFile func(path string) bool `yaml:"-"`
	// ActionScripts returns the scripts the hub's config names for actions;
	// nil returns none.
	ActionScripts func() (actionconfig.Config, error) `yaml:"-"`
}

// Label is one configured label with its description, which is empty when board.yaml gives none.
type Label struct {
	Name        string `json:"label"`
	Description string `json:"description"`
}

// ConfigOpenMaps returns the board.yaml keys whose entries are the repository's own.
// Those keys are carried whole through reconcile and --set.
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

// Outputs holds the configuration values that a board's rendering reads.
type Outputs struct {
	Readme       string
	DesignPrefix string
	// DefaultRecipe is the recipe a task with no recipe field runs.
	DefaultRecipe string
	// Types is the configured type-label order.
	Types []string
	// Labels is the configured label order.
	Labels []string
	// BeamModes reads the beam modes a render writes to disk; nil writes no mode line.
	BeamModes BeamModeReader
	// Foreign is the record of the other hubs' entries the board's entries wait on.
	// An empty record shows every such wait open and unread.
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
func (o Outputs) recipeOf(task Task) string {
	if task.Recipe != "" {
		return task.Recipe
	}
	return o.DefaultRecipe
}

// Vocabulary holds the configured type labels and plain labels.
// The zero value knows no label.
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

// IntakeTrustedLoginsKey is the board.yaml key listing the GitHub logins the hub trusts as the operator's own.
// The list holds for issues taken in and for comments on a run's pull request.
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
		HubView: configengine.HubViewKeys{Writable: []string{
			"readme", "design_prefix", DefaultRecipeKey, BundledFixesProjectKey, "types", "labels",
		}},
	}
}

// LoadConfig returns the configuration of the board module named module, from the hub-wide layer stack under dirs.
// An absent `_lym/` under the hub's board dir is refused, as is an absent board.yaml under a present one.
// Where dirs tell that the worktree is in no hub, that refusal is the text they tell.
// Unless board.yaml lists them, the built-in sketch type label leads the types,
// and the built-in dossier, user and chore ones end them, in that order.
// A type label must begin with a letter, its notes' handle letter,
// which no other type label, tasks, projects or actions may take.
// A design_prefix that would let a design file take a decision record's name is refused.
// The result reads the hub's scripts for actions from the board dir anew each time it is asked for them.
func LoadConfig(dirs configengine.Dirs, module string) (Config, error) {
	spec := ConfigSpec()
	spec.Name = module
	configFile, _ := configengine.LayerFile(dirs, spec, configengine.BaseLayer(dirs, spec))
	notInitialized := fmt.Errorf("board config %s not initialized; run \"lym fabric reconcile\"; a session lym refuses the verb from reports status: FAILED and the orch runs it", configFile)
	if dirs.NoHub != "" {
		notInitialized = errors.New(dirs.NoHub)
	}
	if _, err := os.Stat(configFile); errors.Is(err, fs.ErrNotExist) {
		return Config{}, notInitialized
	}

	resolved, err := configengine.Load(dirs, spec)
	if err != nil {
		if errors.Is(err, configengine.ErrNotInitialized) {
			return Config{}, notInitialized
		}
		return Config{}, err
	}

	cfg, err := configengine.Decode[Config](ConfigSpec().Name, resolved)
	if err != nil {
		return Config{}, err
	}
	cfg.DefaultRecipe = shedrun.CurrentRecipeName(cfg.DefaultRecipe)
	cfg.ActionScripts = func() (actionconfig.Config, error) {
		return actionconfig.LoadConfig(configengine.Dirs{Board: dirs.Board})
	}

	type labelNodes struct {
		Types  yaml.Node `yaml:"types"`
		Labels yaml.Node `yaml:"labels"`
	}
	raw, err := configengine.Decode[labelNodes](ConfigSpec().Name, resolved)
	if err != nil {
		return Config{}, err
	}
	if cfg.Types, err = decodeLabels("types", &raw.Types); err != nil {
		return Config{}, err
	}
	if cfg.Labels, err = decodeLabels("labels", &raw.Labels); err != nil {
		return Config{}, err
	}
	cfg.Types = withBuiltInType(withSketchType(cfg.Types), Label{Name: DossierType, Description: dossierTypeDescription})
	cfg.Types = withBuiltInType(cfg.Types, Label{Name: UserType, Description: userTypeDescription})
	cfg.Types = withBuiltInType(cfg.Types, Label{Name: ChoreType, Description: choreTypeDescription})
	if err := validateTypeLetters(cfg.Types); err != nil {
		return Config{}, err
	}
	if err := checkDesignPrefix(cfg.DesignPrefix); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// checkDesignPrefix returns an error unless prefix can name a design file without clashing with a decision record.
// A decision record is named decision-<slug>.md.
// So prefix must neither be a prefix of decision-, the empty one included, nor start with it.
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
func OpenHub(hubPath string) (*Board, error) {
	cfg, err := HubConfig(hubPath)
	if err != nil {
		return nil, err
	}
	return New(cfg), nil
}

// HubConfig loads the board config of the hub at hubPath, with Path set to the hub's board directory.
// The skip settings come from the environment.
func HubConfig(hubPath string) (Config, error) {
	cfg, err := LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(hubPath)}, "board")
	if err != nil {
		return Config{}, err
	}
	cfg.Path = fabriclayout.BoardDir(hubPath)
	return ApplySkipEnv(cfg), nil
}
