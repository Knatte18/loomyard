// config.go loads layered YAML configuration and names its files and keys.
// A load is strict, where an absent base config means a broken hub,
// or resolves the caller's embedded template when the base layer is provably absent.
// PATTERN-config-layers is the rule that decides which policy a new caller adopts.

package configengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/envsource"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// configDirName is the subdirectory of the lym directory that holds configuration files.
const configDirName = "config"

// boardDirWayForwardClause ends every refusal that names a verb writing under the board dir.
const boardDirWayForwardClause = "; a session lym refuses the verb from reports status: FAILED and the orch runs it"

// ErrNotInitialized marks a provably-absent _lym/ directory.
// Use errors.Is(err, ErrNotInitialized) to tell absence from a stat failure, not string matching.
var ErrNotInitialized = errors.New("not initialized")

// ErrInvalid marks the failure of a present config file's content to parse or validate.
// An error without the mark is an unreadable file or an absent one, never the file's content.
// Test with errors.Is(err, ErrInvalid).
var ErrInvalid = errors.New("invalid config content")

// invalidError wraps an error so errors.Is matches ErrInvalid while Error stays the wrapped text.
type invalidError struct {
	err error
}

// Error implements error.
func (e invalidError) Error() string { return e.err.Error() }

// Unwrap returns the wrapped error and ErrInvalid, for errors.Is and errors.As.
func (e invalidError) Unwrap() []error { return []error{e.err, ErrInvalid} }

// MarkInvalid returns err marked as ErrInvalid, its text unchanged.
// A nil err stays nil.
func MarkInvalid(err error) error {
	if err == nil {
		return nil
	}
	return invalidError{err: err}
}

// Decode returns the T that document spells, or the zero T with an error marked as ErrInvalid.
// document is the resolved configuration of the module named module.
func Decode[T any](module string, document []byte) (T, error) {
	var value, zero T
	if err := yaml.Unmarshal(document, &value); err != nil {
		return zero, MarkInvalid(fmt.Errorf("unmarshal %s config: %w", module, err))
	}
	return value, nil
}

// reconcileHint is the refusal of a verb run in a directory that is not initialized, with the command that mends it.
const reconcileHint = `not initialized here; run "lym fabric reconcile"`

// noHubError is the refusal of a load for a worktree in no hub, and matches ErrNotInitialized.
type noHubError struct {
	// text states that the worktree is in no hub, and the ways forward.
	text string
}

// Error implements error.
func (e noHubError) Error() string { return e.text }

// Unwrap returns ErrNotInitialized, for errors.Is.
func (e noHubError) Unwrap() error { return ErrNotInitialized }

// needsReconcileHint reports whether err is an ErrNotInitialized that does not name its own ways forward.
func needsReconcileHint(err error) bool {
	var noHub noHubError
	return errors.Is(err, ErrNotInitialized) && !errors.As(err, &noHub)
}

// WithReconcileHint returns err, but for an ErrNotInitialized the refusal that names the command to run.
// The refusal of a worktree in no hub comes back unchanged.
func WithReconcileHint(err error) error {
	if needsReconcileHint(err) {
		return errors.New(reconcileHint)
	}
	return err
}

// WithReconcileHintForSession returns err, but for an ErrNotInitialized the refusal for a session.
// That refusal names the command to run and says what a session refused the command does.
// The refusal of a worktree in no hub comes back unchanged.
func WithReconcileHintForSession(err error) error {
	if needsReconcileHint(err) {
		return errors.New(reconcileHint + boardDirWayForwardClause)
	}
	return err
}

// FindBaseDir returns cwd when <cwd>/_lym exists, a strict check that does not walk up to parent directories.
// An absent _lym/ yields an error satisfying errors.Is(err, ErrNotInitialized);
// a stat failure (permission, IO) does not.
func FindBaseDir(cwd string) (string, error) {
	lymDir := filepath.Join(cwd, lymdirs.LymDirName)
	_, err := os.Stat(lymDir)
	if os.IsNotExist(err) {
		return "", fmt.Errorf("%w: %s/ directory not found", ErrNotInitialized, lymdirs.LymDirName)
	} else if err != nil {
		return "", fmt.Errorf("stat %s: %w", lymdirs.LymDirName, err)
	}
	return cwd, nil
}

// ConfigDir returns the path to the config directory within a baseDir.
func ConfigDir(baseDir string) string {
	return filepath.Join(baseDir, lymdirs.LymDirName, configDirName)
}

// ScratchDir returns the untracked config directory under the .lym counterpart of the lym directory.
// It holds files a caller keeps beside the config that must never be committed.
func ScratchDir(baseDir string) string {
	return filepath.Join(baseDir, lymdirs.DotLymDirName, configDirName)
}

// ConfigFile returns the path to a module-specific configuration YAML file within a baseDir.
func ConfigFile(baseDir, module string) string {
	return filepath.Join(ConfigDir(baseDir), module+".yaml")
}

// StagingFile returns the path of a module's staging copy for an interactive edit.
// It sits in the untracked config directory, so a staged edit is never tracked.
func StagingFile(baseDir, module string) string {
	return filepath.Join(ScratchDir(baseDir), module+".yaml")
}

// ConfigFileRel returns a module's configuration YAML file path relative to a worktree's anchor.
// It is the form a commit by relative path lists.
func ConfigFileRel(module string) string {
	return filepath.Join(lymdirs.LymDirName, configDirName, module+".yaml")
}

// KeyName returns the full name of a module's config key, `<module>.<dotted path>`, as a message or doc spells it.
// It answers for any module.
func KeyName(module, path string) string {
	return module + "." + path
}

// SparseBaseHeader is the whole content of a hub's base file holding no tuned unit:
// one comment line saying the file holds the hub's tuned values over lym's template.
const SparseBaseHeader = "# This file holds the hub's tuned values over lym's template.\n"

// emptyLayerComment is the whole content of a layer file whose last key was removed, where no sparse header applies:
// one comment line, so the file is never zero-length.
const emptyLayerComment = "# This file holds no key; the layers below and the template supply every value.\n"

// reinterpretedMarkerPrefix opens the name of a marker that records one applied reinterpretation.
// The name has no .yaml suffix, so it is not taken for a module file.
const reinterpretedMarkerPrefix = "reinterpreted-"

// ReinterpretedMarker returns the tracked marker file under dir for the reinterpretation named id.
// Under a board dir it records that id was applied to the hub's base files.
// Under a worktree's anchor it records that id was applied to the worktree's own files.
func ReinterpretedMarker(dir, id string) string {
	return filepath.Join(ConfigDir(dir), reinterpretedMarkerPrefix+id)
}

// ReinterpretedMarkerRel returns the marker of the reinterpretation named id relative to the board dir or anchor.
// It is the form a commit by relative path lists.
func ReinterpretedMarkerRel(id string) string {
	return filepath.Join(lymdirs.LymDirName, configDirName, reinterpretedMarkerPrefix+id)
}

// HubWorktree is one code worktree of a hub, as a reinterpretation is told it.
type HubWorktree struct {
	// Name is the worktree's name in the hub, which is its board entry's slug.
	Name string
	// Anchor is the worktree's anchor directory, where its _lym/config lives.
	Anchor string
	// Main marks the hub's main worktree, the prime, which has no board entry.
	Main bool
}

// templateBaseSuffix ends the name of a seed-only module's template base file.
// The name has no .yaml suffix, so it is not taken for a module file.
const templateBaseSuffix = ".template-base"

// TemplateBaseFile returns the tracked file under boardDir for a seed-only module's board file.
// It keeps the template that board file last followed.
func TemplateBaseFile(boardDir, module string) string {
	return filepath.Join(ConfigDir(boardDir), module+templateBaseSuffix)
}

// TemplateBaseFileRel returns a module's template base file relative to the board dir, the form a board commit lists.
func TemplateBaseFileRel(module string) string {
	return filepath.Join(lymdirs.LymDirName, configDirName, module+templateBaseSuffix)
}

// IsTemplateBaseFile reports whether path names a seed-only module's template base file.
func IsTemplateBaseFile(path string) bool {
	return strings.HasSuffix(path, templateBaseSuffix)
}

// sparseBase reports whether the base layer under dirs is sparse over the template:
// a board dir is told and the spec is not seed-only.
func sparseBase(dirs Dirs, spec Spec) bool {
	return dirs.Board != "" && !spec.SeedOnly
}

// Load loads and resolves a module's configuration from its layer stack under dirs.
// The base layer is required: a template key the stack lacks resolves to its template default and is logged,
// and no file is ever written.
// Returns the resolved bytes, or an error if the base layer is absent.
// An error also means a layer has a shape the template does not allow, or a list element lacks a key.
// It also fails when the stack cannot be resolved.
func Load(dirs Dirs, spec Spec) ([]byte, error) {
	return load(dirs, spec, false)
}

// LoadOrTemplate behaves like Load except when the base layer is provably absent.
// Then it resolves the spec's template as the base instead of erroring, and still stacks the upper layers present.
func LoadOrTemplate(dirs Dirs, spec Spec) ([]byte, error) {
	return load(dirs, spec, true)
}

// load is the shared body behind Load and LoadOrTemplate.
// fallbackOnAbsent selects the policy.
// false is Load's strict behaviour; true is LoadOrTemplate's degrading behaviour.
// It consults fallbackOnAbsent at exactly two points, and at each one only on proven absence:
// an absent base-layer _lym/ directory (errors.Is(err, ErrNotInitialized)) or an absent base-layer file.
// A permission or IO failure at either point always propagates unchanged regardless of fallbackOnAbsent.
// The layers merge unexpanded.
// Template keys the merge lacks are filled in memory and logged under both policies unless the base is sparse.
// The merged document is expanded once.
// lym config reconcile stays the only writer of config files.
func load(dirs Dirs, spec Spec, fallbackOnAbsent bool) ([]byte, error) {
	baseDir := dirs.baseDir()
	if baseDir == "" {
		return nil, fmt.Errorf("%s config: neither an anchor nor a board dir was told", spec.Name)
	}

	degradeReason := ""
	if _, err := FindBaseDir(baseDir); err != nil {
		if !errors.Is(err, ErrNotInitialized) {
			return nil, err
		}
		if !fallbackOnAbsent {
			if dirs.NoHub != "" {
				return nil, noHubError{text: dirs.NoHub}
			}
			return nil, err
		}
		degradeReason = "absent _lym/ directory"
	}

	// A worktree without _lym/ beside a told board dir has no worktree or local layer;
	// the board dir's base is not uninitialised for it.
	// The machine layer is judged on the told dirs, so it survives.
	anchorLayers := true
	if dirs.Board != "" && dirs.Anchor != "" {
		if _, err := FindBaseDir(dirs.Anchor); err != nil {
			if !errors.Is(err, ErrNotInitialized) {
				return nil, err
			}
			anchorLayers = false
		}
	}

	stack, err := stackLayers(dirs, spec, anchorLayers)
	if err != nil {
		return nil, err
	}

	hasBase := false
	for _, layer := range stack.Layers {
		if layer.Layer == BaseLayer(dirs, spec) {
			hasBase = true
		}
	}
	if !hasBase {
		if !fallbackOnAbsent {
			return nil, missingBaseError(dirs, spec)
		}
		if degradeReason == "" {
			degradeReason = "absent config file"
		}
		if len(stack.Layers) == 0 {
			return fallbackToTemplate(dirs, spec, degradeReason)
		}
		logger.Info("configengine: degrading to embedded template", "module", spec.Name, "reason", degradeReason)
	}

	// Every judging below reads the effective template:
	// the base template with the overlay the base layer picks laid over it.
	effective, err := EffectiveTemplate(spec, baseDocument(dirs, spec, stack.Layers), dirs.Board != "")
	if err != nil {
		return nil, err
	}
	spec.Template = effective

	if err := refuseMovedKeys(stack.Layers, spec); err != nil {
		return nil, err
	}
	if err := warnUnknownKeys(stack.Layers, spec); err != nil {
		return nil, err
	}

	label := stack.Layers[len(stack.Layers)-1].Path
	filled, filledKeys, err := yamlengine.FillMissing(spec.Template, stack.Doc, spec.OpenMaps...)
	if err != nil {
		return nil, MarkInvalid(fmt.Errorf("config file %s: %w", label, err))
	}
	// A base file holds only the per-name map names it tuned,
	// so a name filled under a per-name map is the normal case and not logged.
	filledKeys = slices.DeleteFunc(filledKeys, func(key string) bool {
		return slices.ContainsFunc(spec.PerNameMaps, func(p string) bool { return strings.HasPrefix(key, p+".") })
	})
	// A sparse base leaves most keys to the template, so its fill is the normal case and not logged.
	if hasBase && len(filledKeys) > 0 && !sparseBase(dirs, spec) {
		logger.Info("configengine: filled missing keys from template", "module", spec.Name, "layer", string(LayerTemplate), "file", label, "keys", strings.Join(filledKeys, ","))
	}

	// The fill never descends into lists, so a template key missing inside a list element is the one gap left;
	// reconcile cannot add it either, so no reconcile hint.
	missing, err := yamlengine.MissingKeys(spec.Template, filled, spec.OpenMaps...)
	if err != nil {
		return nil, MarkInvalid(fmt.Errorf("config file %s: %w", label, err))
	}
	if len(missing) > 0 {
		return nil, MarkInvalid(fmt.Errorf("config file %s: missing keys: %s", label, strings.Join(missing, ", ")))
	}

	env, err := Environment(dirs)
	if err != nil {
		return nil, fmt.Errorf("config file %s: build environment: %w", label, err)
	}

	resolved, err := yamlengine.Resolve(filled, env)
	if err != nil {
		return nil, MarkInvalid(fmt.Errorf("config file %s: %w", label, err))
	}

	return resolved, nil
}

// refuseMovedKeys refuses the first default- or worktree-layer file holding an old key name, naming the file.
// The machine and local layers are checked as they are read.
func refuseMovedKeys(layers []LayerDoc, spec Spec) error {
	for _, layer := range layers {
		var wayForward string
		switch layer.Layer {
		case LayerDefault:
			wayForward = `run "lym config reconcile --layer default --apply" from the hub's prime worktree` + boardDirWayForwardClause
		case LayerWorktree:
			wayForward = fmt.Sprintf(`run "lym config reconcile --apply" in this worktree, then commit the moved %s`, ConfigFileRel(spec.Name))
		default:
			continue
		}
		if err := refuseMovedKey(spec, layer.Bytes, wayForward); err != nil {
			return fmt.Errorf("config file %s: %w", layer.Path, err)
		}
	}
	return nil
}

// warnedUnknownKeys holds, as file and key list, every unknown-keys warning this process has logged.
var warnedUnknownKeys sync.Map

// warnUnknownKeys logs one warning for each default- or worktree-layer file holding units the template lacks.
// A retired key is an unknown key like any other, and the warning names the reconcile that removes the unknown keys.
// A key of KeptRetiredKeys gets a warning of its own instead, in the machine layer too.
// For a file that also holds such a key, the warning of the others names their unset instead.
// The reconcile would remove the kept key with them.
// Such a unit is never read,
// so a key the template renamed loses its value until the operator sets it under its new name.
// A file and key list already warned in this process is not warned again, so repeated loads warn once.
// The machine and local layers are otherwise skipped, since each refuses a unit the template lacks.
// A spec with WholeEntries is skipped, since each of its top-level keys is a unit of its own.
func warnUnknownKeys(layers []LayerDoc, spec Spec) error {
	if spec.WholeEntries {
		return nil
	}
	for _, layer := range layers {
		var wayForward string
		switch layer.Layer {
		case LayerDefault:
			wayForward = `run "lym config reconcile --layer default --apply" from the hub's prime worktree`
		case LayerWorktree:
			wayForward = `run "lym config reconcile --apply" in this worktree`
		case LayerMachine:
		default:
			continue
		}
		_, pruned, _, err := yamlengine.Prune(spec.Template, layer.Bytes, spec.PerNameMaps, spec.OpenMaps...)
		if err != nil {
			return MarkInvalid(fmt.Errorf("config file %s: %w", layer.Path, err))
		}
		unknown := len(pruned)
		pruned = warnKeptRetiredKeys(layer, spec, pruned)
		if len(pruned) == 0 || layer.Layer == LayerMachine {
			continue
		}
		if len(pruned) < unknown {
			wayForward = unsetWayForward(spec.Name, layer.Layer, pruned)
		}
		names := make([]string, len(pruned))
		for i, path := range pruned {
			names[i] = KeyName(spec.Name, path)
		}
		keys := strings.Join(names, ",")
		if _, warned := warnedUnknownKeys.LoadOrStore(layer.Path+"\x00"+keys, true); warned {
			continue
		}
		logger.Warn("configengine: config file holds keys the template lacks, and no loader reads them", "module", spec.Name, "layer", string(layer.Layer), "file", layer.Path, "keys", keys, "way_forward", wayForward)
	}
	return nil
}

// warnKeptRetiredKeys logs one warning for each key of spec's KeptRetiredKeys that covers a path of paths.
// It returns the other paths.
// paths are the dotted paths that layer's file holds outside the template.
// The warning names the unset that removes the key from that layer.
// A key of a file already warned of in this process is not warned of again.
func warnKeptRetiredKeys(layer LayerDoc, spec Spec, paths []string) []string {
	return slices.DeleteFunc(paths, func(path string) bool {
		key, _, retired := retiredCovering(spec, path)
		if !retired || !slices.Contains(spec.KeptRetiredKeys, key) {
			return false
		}
		name := KeyName(spec.Name, key)
		if _, warned := warnedUnknownKeys.LoadOrStore(layer.Path+"\x00"+name, true); warned {
			return true
		}
		logger.Warn("configengine: config file holds a retired key, and no loader reads it",
			"module", spec.Name, "layer", string(layer.Layer), "file", layer.Path, "key", name,
			"way_forward", unsetWayForward(spec.Name, layer.Layer, []string{key})+", once no machine on an older build reads the file")
		return true
	})
}

// unsetWayForward returns the command that removes keys, dotted paths of module, from the file of layer.
func unsetWayForward(module string, layer Layer, keys []string) string {
	unsets := "--unset " + strings.Join(keys, " --unset ")
	if layer == LayerWorktree {
		return fmt.Sprintf(`run "lym config %s %s" in this worktree`, module, unsets)
	}
	return fmt.Sprintf(`run "lym config %s --layer %s %s" from the hub's prime worktree`, module, layer, unsets)
}

// warnedSkippedEntries holds, as file, key and entry list, every skipped-entries warning this process has logged.
var warnedSkippedEntries sync.Map

// WarnSkippedEntries logs one Warn for skipped entries of the top-level list key;
// they matched nothing.
// The warning names the module, the highest layer file holding key, that file, the key and the entries.
// A file, key and entry list already warned in this process is not warned again.
func WarnSkippedEntries(dirs Dirs, spec Spec, key string, entries []string) error {
	stack, err := StackLayers(dirs, spec)
	if err != nil {
		return err
	}
	origin, held := stack.Origins[key]
	if !held {
		return nil
	}
	list := strings.Join(entries, ",")
	if _, warned := warnedSkippedEntries.LoadOrStore(origin.Path+"\x00"+key+"\x00"+list, true); warned {
		return nil
	}
	logger.Warn("configengine: config file lists entries that match nothing, and they are skipped", "module", spec.Name, "layer", string(origin.Layer), "file", origin.Path, "key", key, "entries", list)
	return nil
}

// baseDir returns the directory whose _lym holds the base layer: the board dir when it is told, else the anchor.
func (dirs Dirs) baseDir() string {
	if dirs.Board != "" {
		return dirs.Board
	}
	return dirs.Anchor
}

// Environment returns the variables that expand the environment markers of a config under dirs.
// They are the process environment over the .env file of the directory that holds the base layer.
// With a board dir told, a .env file at the anchor is never read, since an agent working there could write it.
func Environment(dirs Dirs) (map[string]string, error) {
	return envsource.Build(dirs.baseDir())
}

// missingBaseError names the absent base-layer file and the way forward for its kind.
// With no board dir, a reason the caller told for its absence replaces the worktree reconcile.
func missingBaseError(dirs Dirs, spec Spec) error {
	path, _ := LayerFile(dirs, spec, BaseLayer(dirs, spec))
	switch {
	case dirs.Board == "" && dirs.NoBoard != "":
		return fmt.Errorf("config file %s not found; %s", path, dirs.NoBoard)
	case dirs.Board == "":
		return fmt.Errorf("config file %s not found; run \"lym config reconcile\"", path)
	case spec.HubWide:
		return fmt.Errorf("config file %s not found; run \"lym fabric reconcile\"%s", path, boardDirWayForwardClause)
	default:
		return fmt.Errorf("config file %s not found; re-run the verb that starts the run, as \"lym loom resume\"; its hub reconcile seeds the default from the prime, as does \"lym config reconcile --layer default --apply\" from the prime%s", path, boardDirWayForwardClause)
	}
}

// fallbackToTemplate returns the resolved embedded template, for when no layer file is present.
// A template default expands by the same rules as an on-disk value.
// reason names what is provably absent, either the _lym/ directory or the module's base config file,
// and is logged, so the two cases are distinguishable in the durable trace.
func fallbackToTemplate(dirs Dirs, spec Spec, reason string) ([]byte, error) {
	logger.Info("configengine: degrading to embedded template", "module", spec.Name, "reason", reason)

	env, err := Environment(dirs)
	if err != nil {
		return nil, fmt.Errorf("%s config template: %w", spec.Name, err)
	}

	resolved, err := yamlengine.Resolve(spec.Template, env)
	if err != nil {
		return nil, fmt.Errorf("%s config template: %w", spec.Name, err)
	}

	return resolved, nil
}
