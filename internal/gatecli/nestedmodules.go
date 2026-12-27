// nestedmodules.go finds the modules nested in a tier's module that its go.mod builds with.
// It also splits a call's explicit targets between a tier's module and those.

package gatecli

import (
	"fmt"
	"io"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
)

// nestedAllTargets is what a whole run of a tier makes in a nested module.
const nestedAllTargets = "./..."

// nestedModuleDirs maps the dir of each declared tier it reads to the modules nested in it.
// They are named by worktree-relative directory.
// A dir with none has no entry, and so does one whose go.mod cannot be read or parsed.
// In a hub that takes Go's extras it reads the tiers they act on, nested holds the directories and unrun is empty.
// There, a dir whose go.mod cannot be read or parsed also gets a line on stderr.
// In any other hub it reads the tiers whose scope kind names unrun nested modules.
// unrun then holds the directories and nested is empty, so a run that reaches one can say it stays untested.
func nestedModuleDirs(cfg gateslot.Config, root string, stderr io.Writer) (nested, unrun map[string][]string) {
	nested, unrun = map[string][]string{}, map[string][]string{}
	found, reads := unrun, func(tier gateslot.Tier) bool { return tierScopeKind(cfg, tier).namesUnrunNestedModules }
	if cfg.GoExtras() {
		found, reads = nested, cfg.TakesGoExtras
	}
	read := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(cfg.Tiers)) {
		dir := cfg.Tiers[name].Dir
		if read[dir] || !reads(cfg.Tiers[name]) {
			continue
		}
		read[dir] = true
		moduleDir := resolveRunDir(root, dir)
		modules, err := impactset.NestedModules(moduleDir)
		if err != nil {
			if cfg.GoExtras() {
				printLine(stderr, fmt.Sprintf("gate test: the tiers in %s run that module alone, with no nested module, since %v", dir, err))
			}
			continue
		}
		for _, module := range modules {
			found[dir] = append(found[dir], moduleKey(root, filepath.Join(moduleDir, filepath.FromSlash(module))))
		}
	}
	return nested, unrun
}

// unrunNestedLine returns the line that names the unrun nested modules a run of the tier numbered number reaches.
// It returns "" when the run reaches none.
// When the tier's command takes {targets}, a whole run reaches every one of those modules,
// and an explicit target given without -C reaches the one it lies at or under.
func unrunNestedLine(cfg gateslot.Config, number int, tier gateslot.Tier, request testRequest, share scope) string {
	unrun := share.unrunNested[tier.Dir]
	if len(unrun) == 0 {
		return ""
	}
	share.nested = share.unrunNested
	invocations, _ := scopeInvocations(cfg, tier, request, share)
	var reached []string
	for _, invocation := range invocations {
		if slices.Contains(unrun, invocation.dir) && !slices.Contains(reached, invocation.dir) {
			reached = append(reached, invocation.dir)
		}
	}
	if len(reached) == 0 {
		return ""
	}
	return fmt.Sprintf("gate test: %s runs none of the Go modules nested in %s that its targets reach, so they stay untested: %s; list go in %s and set %s to go to run them, since the tier is of the %s row",
		tierName(number), tier.Dir, strings.Join(reached, ", "), gateslot.LanguagesKeyName(), tierKeyName(tierName(number), scoperKey), cfg.LanguageOf(tier).Name)
}

// splitNestedTargets divides the explicit targets of a tier that runs in tierDir by the module that holds each.
// nested are the worktree-relative directories of the modules nested in the tier's module.
// A target that lies at or under one of them joins that module's targets.
// It may be spelled from tierDir, from root or as an absolute path.
// It is returned relative to the module's directory, with a trailing `/...` kept.
// The deepest such directory takes it.
// own are the other targets as typed,
// and modules follow the order of nested, leaving out one with no target.
// A target is placed by its spelling alone, so a path that names nothing is still placed.
func splitNestedTargets(root, tierDir string, nested, targets []string) (own []string, modules []moduleTargets) {
	if len(nested) == 0 {
		return targets, nil
	}
	tierKey := moduleKey(root, tierDir)
	placed := map[string][]string{}
	for _, target := range targets {
		named, wildcard := strings.CutSuffix(filepath.ToSlash(target), "/...")
		spellings := []string{path.Join(tierKey, named), path.Clean(named)}
		if filepath.IsAbs(target) {
			spellings = []string{moduleKey(root, filepath.FromSlash(named))}
		}
		module, relative := holdingModule(nested, spellings)
		if module == "" {
			own = append(own, target)
			continue
		}
		spelled := normalizePackage("./" + relative)
		if wildcard {
			spelled += "/..."
		}
		placed[module] = append(placed[module], spelled)
	}
	for _, dir := range nested {
		if len(placed[dir]) > 0 {
			modules = append(modules, moduleTargets{dir: dir, targets: placed[dir]})
		}
	}
	return own, modules
}

// holdingModule returns the deepest directory of modules that one of spellings lies at or under.
// It also returns that spelling relative to the directory.
// The first spelling that any directory holds decides;
// module is empty when none does.
func holdingModule(modules, spellings []string) (module, relative string) {
	for _, spelling := range spellings {
		for _, dir := range modules {
			rest, under := strings.CutPrefix(spelling, dir+"/")
			if (under || spelling == dir) && len(dir) > len(module) {
				module, relative = dir, ""
				if under {
					relative = rest
				}
			}
		}
		if module != "" {
			return module, relative
		}
	}
	return "", ""
}
