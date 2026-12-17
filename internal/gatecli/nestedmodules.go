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

// nestedModuleDirs maps each declared tier's dir to the worktree-relative directories of the modules nested in it.
// A dir with none has no entry, and under a scoper without Go's extras the map is empty.
// A go.mod that cannot be read or parsed gives its dir none, and a line on stderr says so;
// the tier's own `go` command then reports the broken file.
func nestedModuleDirs(cfg gateslot.Config, root string, stderr io.Writer) map[string][]string {
	nested := map[string][]string{}
	if !cfg.GoExtras() {
		return nested
	}
	read := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(cfg.Tiers)) {
		dir := cfg.Tiers[name].Dir
		if read[dir] {
			continue
		}
		read[dir] = true
		moduleDir := resolveRunDir(root, dir)
		modules, err := impactset.NestedModules(moduleDir)
		if err != nil {
			printLine(stderr, fmt.Sprintf("gate test: the tiers in %s run that module alone, with no nested module, since %v", dir, err))
			continue
		}
		for _, module := range modules {
			nested[dir] = append(nested[dir], moduleKey(root, filepath.Join(moduleDir, filepath.FromSlash(module))))
		}
	}
	return nested
}

// splitNestedTargets divides the explicit targets of a tier that runs in tierDir by the module that holds each.
// nested are the worktree-relative directories of the modules nested in the tier's module.
// A target that lies at or under one of them joins that module's targets.
// It may be spelled from tierDir, from root or as an absolute path.
// It is returned relative to the module's directory, with a trailing `/...` kept.
// The deepest such directory takes it.
// own are the other targets as typed, and modules follow the order of nested, leaving out one with no target.
// It reads no file, so a path that names nothing is placed by its spelling alone.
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
// The first spelling that any directory holds decides, and module is empty when none does.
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
