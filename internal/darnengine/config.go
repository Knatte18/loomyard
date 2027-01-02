// config.go defines the darn.yaml configuration: the Config type that mirrors its keys and its strict layered load.
// It also holds the embedded default template.

package darnengine

import (
	_ "embed"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/modelspec"
)

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default YAML template for darn's config module.
func ConfigTemplate() string {
	return configTemplate
}

// configModule is the config module name darn.yaml is loaded under.
const configModule = "darn"

// ErrTreeScopeKey marks a darn.tree_scope key that is malformed.
// It also marks one that repeats another key after its trailing slash is trimmed.
var ErrTreeScopeKey = errors.New("config key \"" + keyName(treeScopeKey) + "\" holds a malformed tree key")

// Config represents the resolved darn.yaml configuration.
type Config struct {
	// Writer is the model-spec string selecting the model the darn writer's session runs under.
	Writer string `yaml:"writer"`
	// WriterTimeoutMin is the writer session's wall-clock budget in minutes.
	WriterTimeoutMin int `yaml:"writer_timeout_min"`
	// WriterTimeoutNoticeMin is the lead of the timeout warning, in minutes before that budget runs out.
	// The warning goes to the writer's session and the run's parent.
	// 0 turns the warning off,
	// and a lead at or past the budget warns as the session starts.
	WriterTimeoutNoticeMin int `yaml:"writer_timeout_notice_min"`
	// VerifyAttempts caps the re-prompts of a verify gate, the writer's or a Code-Review fix round's, before the run halts.
	VerifyAttempts int `yaml:"verify_attempts"`
	// VerifyBudgetMin is how many minutes a verify gate may run from its first check before the run's parent gets a notice.
	// The pauses for the farm are not counted, and 0 turns the notice off.
	VerifyBudgetMin int `yaml:"verify_budget_min"`
	// GateFixer is the model-spec of the cold fixer of Darn-Write's verify gate;
	// empty turns the fixer off.
	GateFixer string `yaml:"gate_fixer"`
	// ReportDir is the worktree-relative directory the writer commits the task's report under;
	// empty asks for no report file.
	ReportDir string `yaml:"report_dir"`
	// Dossier has the run end as a dossier: the writer's report becomes the body of its board entry, and no code lands.
	// ReportDir is not used while it is on.
	Dossier bool `yaml:"dossier"`
	// NoChange halts the run before it lands when its task branch changes a repository path.
	NoChange bool `yaml:"no_change"`
	// SwitchProfileTo is the run profile the run goes on under when its writer hands the task back.
	// The writer hands it back when it would have to search for more places to change or to choose between designs.
	// Empty gives the writer no such way out.
	SwitchProfileTo string `yaml:"switch_profile_to"`
	// TreeScope maps each worktree-relative tree path, without a trailing slash, to its test target at a tree-scoped site.
	// An empty target means the tree has no tests of its own.
	// Tree scope is on exactly when it holds a tree.
	TreeScope map[string]string `yaml:"tree_scope"`
}

// ConfigOpenMaps returns the darn.yaml keys whose value is the operator's own tree map.
// Such a key is carried whole through reconcile and --set.
func ConfigOpenMaps() []string {
	return []string{"tree_scope"}
}

// ConfigSpec returns darn's layered-load spec.
// darn.tree_scope picks which diffs run the narrower targets, so it is a guard key and closed to the local layer;
// no task run_settings sets it.
// darn.no_change is open to the local layer, which is where a run profile's value lands.
// verify, tree_scope_verify, pr_review and driver_kind are retired keys.
// The tackler and arbiter keys are retired too, and shed.yaml alone holds them.
// They are closed to the local layer.
func ConfigSpec() configengine.Spec {
	categories := map[string]configengine.Category{
		"writer":                    configengine.CategoryNone,
		"writer_timeout_min":        configengine.CategoryNone,
		"writer_timeout_notice_min": configengine.CategoryNone,
		"verify_attempts":           configengine.CategoryNone,
		"verify_budget_min":         configengine.CategoryNone,
		"gate_fixer":                configengine.CategoryNone,
		"report_dir":                configengine.CategoryNone,
		"dossier":                   configengine.CategoryNone,
		"no_change":                 configengine.CategoryNone,
		"switch_profile_to":         configengine.CategoryNone,
		"tree_scope":                configengine.CategoryGuard,
	}
	retired := map[string]configengine.Category{
		"verify":            configengine.CategoryExecutable,
		"tree_scope_verify": configengine.CategoryExecutable,
		"pr_review":         configengine.CategoryNone,
		"driver_kind":       configengine.CategoryNone,
	}
	wayForward := map[string]string{}
	for _, key := range shedOnlyKeys {
		retired[key] = configengine.CategoryGuard
		wayForward[key] = shedOnlyKeyWayForward
	}
	return configengine.Spec{
		Name:              configModule,
		Template:          []byte(ConfigTemplate()),
		HubWide:           true,
		OpenMaps:          ConfigOpenMaps(),
		Categories:        categories,
		RetiredKeys:       retired,
		RetiredWayForward: wayForward,
		HubView: configengine.HubViewKeys{
			Common: []string{"writer"},
			Writable: []string{
				"writer", "writer_timeout_min", "writer_timeout_notice_min", "verify_attempts", "verify_budget_min",
				"gate_fixer", "report_dir", "dossier",
			},
			// False for no_change drops the check that halts a run which may change no file.
			// switch_profile_to belongs to a run profile.
			Shown: []string{"no_change", "switch_profile_to"},
		},
	}
}

// shedOnlyKeys are the tackler and arbiter keys that live in shed.yaml alone.
var shedOnlyKeys = []string{
	"tackler", "tackler_timeout_min", "tackler_max_spawns",
	"arbiter", "arbiter_timeout_min", "arbiter_max_spawns",
}

// shedOnlyKeyWayForward is the way forward a refusal of a shed-only key ends with.
const shedOnlyKeyWayForward = "remove the key from the refused local file, profile block or run_settings object, and set it under the shed module instead: in a local file, in the pair's local shed.yaml; in a profile block or run_settings, in the shed object"

// LoadConfig loads the darn module's configuration strictly through the hub-wide layer stack under dirs.
// It validates the darn.writer key's model-spec grammar at load time and does not validate darn.verify_attempts.
// It returns a darn.report_dir it keeps in clean slash form.
// It returns darn.tree_scope keyed by trimmed tree path.
// An error for a malformed or repeated tree key wraps ErrTreeScopeKey.
func LoadConfig(dirs configengine.Dirs, module string) (Config, error) {
	spec := ConfigSpec()
	spec.Name = module
	resolved, err := configengine.Load(dirs, spec)
	if err != nil {
		return Config{}, configengine.WithReconcileHint(err)
	}

	cfg, err := configengine.Decode[Config](configModule, resolved)
	if err != nil {
		return Config{}, err
	}

	if _, err := modelspec.Parse(cfg.Writer); err != nil {
		return Config{}, fmt.Errorf("config key %q: %w", keyName(writerKey), err)
	}

	if cfg.WriterTimeoutNoticeMin < 0 {
		return Config{}, fmt.Errorf("config key %q: %d minutes is negative; set a lead in minutes with \"lym config darn\", or 0 to turn the warning off", keyName(writerTimeoutNoticeMinKey), cfg.WriterTimeoutNoticeMin)
	}

	// An empty darn.gate_fixer turns the fixer off and must load cleanly.
	if cfg.GateFixer != "" {
		if _, err := modelspec.Parse(cfg.GateFixer); err != nil {
			return Config{}, fmt.Errorf("config key %q: %w; set a model-spec with \"lym config darn\", or \"\" to turn the fixer off", keyName(gateFixerKey), err)
		}
	}

	if cfg.ReportDir != "" {
		if !filepath.IsLocal(cfg.ReportDir) {
			return Config{}, fmt.Errorf("config key %q: %q is not a worktree-relative directory; set one such as docs/research, or \"\" for no report file", keyName(reportDirKey), cfg.ReportDir)
		}
		cfg.ReportDir = path.Clean(filepath.ToSlash(cfg.ReportDir))
		// Any segment counts, as a hub anchored at a subpath keeps its records at <anchor>/_lym.
		for _, root := range []string{lymdirs.LymDirName, lymdirs.DotLymDirName} {
			if slices.Contains(strings.Split(cfg.ReportDir, "/"), root) {
				return Config{}, fmt.Errorf("config key %q: %q lies under a records directory %q, so its report never reaches the parent branch; set one such as docs/research, or \"\" for no report file", keyName(reportDirKey), cfg.ReportDir, root)
			}
		}
	}

	treeScope, err := normalizeTreeScope(cfg)
	if err != nil {
		return Config{}, err
	}
	cfg.TreeScope = treeScope

	return cfg, nil
}

// normalizeTreeScope returns cfg's darn.tree_scope keyed by trimmed tree path.
func normalizeTreeScope(cfg Config) (map[string]string, error) {
	keys := make([]string, 0, len(cfg.TreeScope))
	for key := range cfg.TreeScope {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	trees := make(map[string]string, len(keys))
	written := make(map[string]string, len(keys))
	for _, key := range keys {
		tree := strings.TrimSuffix(key, "/")
		if strings.Contains(tree, `\`) || slices.ContainsFunc(strings.Split(tree, "/"), func(segment string) bool {
			return segment == "" || segment == "." || segment == ".."
		}) {
			return nil, fmt.Errorf("%w %q", ErrTreeScopeKey, key)
		}
		if first, repeated := written[tree]; repeated {
			return nil, fmt.Errorf("%w: %q and %q name the same tree", ErrTreeScopeKey, first, key)
		}
		written[tree] = key
		trees[tree] = cfg.TreeScope[key]
	}
	return trees, nil
}

// NormalizeTrees returns trees keyed by trimmed tree path.
// Every error wraps ErrTreeScopeKey.
func NormalizeTrees(trees map[string]string) (map[string]string, error) {
	return normalizeTreeScope(Config{TreeScope: trees})
}

// WithEditorWayForward appends the editor way forward to an error wrapping ErrTreeScopeKey.
// It is needed because --set cannot remove a key the hub file holds.
// Every other error, nil included, is returned unchanged.
func WithEditorWayForward(err error) error {
	if !errors.Is(err, ErrTreeScopeKey) {
		return err
	}
	return fmt.Errorf("%w; fix the named %s key in lym config darn's editor from the prime, then re-run the lym command that refused", err, keyName(treeScopeKey))
}

// TouchedTrees is what the trees a tree-scoped diff touches have to test them.
type TouchedTrees struct {
	// Targets are the trees' non-empty targets, deduplicated, in tree-path order, so no path text reaches them.
	Targets []string
	// Untargeted means some touched tree has no target, so Targets leave its files untested.
	Untargeted bool
}

// TreeScopedTargets reports whether a diff is tree-scoped and returns what the trees it touches have to test them.
// Tree scope is off when cfg holds no tree, and no diff is then tree-scoped.
// A diff is tree-scoped when every path lies in some tree, an empty path list included.
// A path lies in a tree when it equals the tree or sits below it.
// A path touches every tree it lies in, nested trees included.
// A diff that is not tree-scoped gets the zero TouchedTrees, and so does an empty one.
func TreeScopedTargets(cfg Config, paths []string) (TouchedTrees, bool) {
	if len(cfg.TreeScope) == 0 {
		return TouchedTrees{}, false
	}
	trees := make([]string, 0, len(cfg.TreeScope))
	for tree := range cfg.TreeScope {
		trees = append(trees, tree)
	}
	slices.Sort(trees)

	touched := make(map[string]bool, len(trees))
	for _, path := range paths {
		inAnyTree := false
		for _, tree := range trees {
			if path == tree || strings.HasPrefix(path, tree+"/") {
				touched[tree] = true
				inAnyTree = true
			}
		}
		if !inAnyTree {
			return TouchedTrees{}, false
		}
	}

	var found TouchedTrees
	for _, tree := range trees {
		if !touched[tree] {
			continue
		}
		target := cfg.TreeScope[tree]
		if target == "" {
			found.Untargeted = true
		} else if !slices.Contains(found.Targets, target) {
			found.Targets = append(found.Targets, target)
		}
	}
	return found, true
}
