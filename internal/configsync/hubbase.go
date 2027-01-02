// hubbase.go decides, with no I/O, what a hub-wide reconcile makes of one module's base file at the board dir.
// The decision takes the bytes the reconcile read and returns the bytes it writes.

package configsync

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/yamlengine"
	"gopkg.in/yaml.v3"
)

// hubBaseFile holds what a hub-wide reconcile read for one module's base file.
type hubBaseFile struct {
	// existing is the board file's bytes, as the cross-module move leaves them.
	existing []byte
	// present is false when the board file is absent.
	present bool
	// prime is the prime worktree's copy of the file, nil when there is none or it is empty or does not parse.
	prime []byte
	// templateBase is the template base beside a seed-only module's board file.
	templateBase []byte
	// templateBasePresent is false when there is no template base.
	templateBasePresent bool
}

// hubBaseOutcome is what a hub-wide reconcile decided for one module's base file.
type hubBaseOutcome struct {
	// result reports the module, its Applied and WroteTemplateBase left false for the writes to set.
	result Result
	// file is the content the board file takes, nil when it stays as it is.
	file []byte
	// templateBase is the content the template base takes, nil when it stays as it is.
	templateBase []byte
}

// decideHubBaseFile decides the reconcile of m's base file under boardDir.
// primeBaseDir only names the prime's copy in a failure.
// pruneUnknown and seedDefaults are the reconcile's options of the same names.
// A failure is a *FileError naming the board file, the prime's copy or the template base.
func decideHubBaseFile(m configreg.Module, boardDir, primeBaseDir string, in hubBaseFile, pruneUnknown, seedDefaults bool) (hubBaseOutcome, error) {
	cfgPath := configengine.ConfigFile(boardDir, m.Name)
	if !m.HubWide && !in.present && !seedDefaults {
		return hubBaseOutcome{result: Result{Module: m.Name, Layer: configengine.LayerDefault}}, nil
	}

	existing := in.existing
	seed := SeedHub
	if !in.present {
		existing = nil
		seed = SeedTemplate
		if (len(m.OpenMaps) > 0 || m.SeedsFromPrime || !m.HubWide) && in.prime != nil {
			existing = in.prime
			seed = SeedPrime
		}
	}

	var added, removed, updated, differs, keptExtra, dropped, preserved, moved []string
	var mergedBytes []byte
	var reconcileErr error
	changed := !in.present
	switch {
	case m.SeedOnly:
		// An absent seed-only file with no prime copy is the template verbatim;
		// a present file or prime copy follows the template.
		mergedBytes = existing
		if mergedBytes == nil {
			mergedBytes = []byte(m.Template())
			added, reconcileErr = yamlengine.MissingKeys(mergedBytes, nil)
			break
		}
		base := in.templateBase
		if m.RunSettingsBlocks && in.present {
			mover := configreg.NewSettingsMover()
			// The base moves too, so the follow compares file, base and template at the new paths.
			if in.templateBasePresent {
				var baseErr error
				if base, _, baseErr = moveSettingsBlocks(mover, m.Name, in.templateBase); baseErr != nil {
					reconcileErr = &FileError{Module: m.Name, Path: configengine.TemplateBaseFile(boardDir, m.Name), Err: baseErr}
					break
				}
			}
			if mergedBytes, moved, reconcileErr = moveSettingsBlocks(mover, m.Name, mergedBytes); reconcileErr != nil {
				break
			}
			if in.templateBasePresent {
				if base, reconcileErr = dropDefaultedBlocksFromBase(base, []byte(m.Template()), mergedBytes); reconcileErr != nil {
					break
				}
			}
		}
		var follow yamlengine.FollowReport
		mergedBytes, follow, reconcileErr = yamlengine.FollowTemplate(base, []byte(m.Template()), mergedBytes, in.templateBasePresent && in.present)
		if errors.Is(reconcileErr, yamlengine.ErrInvalidBase) {
			reconcileErr = &FileError{Module: m.Name, Path: configengine.TemplateBaseFile(boardDir, m.Name), Err: fmt.Errorf("%w; delete it, and the next reconcile treats %s.yaml as having no base", reconcileErr, m.Name)}
		}
		added, updated, removed, differs = follow.Added, follow.Updated, follow.Removed, follow.Differs
		changed = changed || follow.Changed() || len(moved) > 0
	case !in.present:
		if seed == SeedPrime {
			var seeded []byte
			seeded, moved, reconcileErr = moveOldKeys(m, cfgPath, existing)
			var moveErr *FileError
			if errors.As(reconcileErr, &moveErr) {
				moveErr.Path = configengine.ConfigFile(primeBaseDir, m.Name)
			}
			if reconcileErr == nil {
				mergedBytes, reconcileErr = sparseSeed(m, seeded)
				if reconcileErr != nil {
					reconcileErr = primeSeedError(m, primeBaseDir, reconcileErr)
				}
			}
		} else {
			mergedBytes = []byte(configengine.SparseBaseHeader)
		}
	default:
		mergedBytes, moved, reconcileErr = moveOldKeys(m, cfgPath, existing)
		var template []byte
		if reconcileErr == nil {
			template, reconcileErr = effectiveTemplateOf(m, mergedBytes, true, cfgPath)
		}
		if reconcileErr == nil {
			mergedBytes, removed, keptExtra, preserved, reconcileErr = pruneSparse(m, template, mergedBytes, pruneUnknown)
		}
		changed = len(removed) > 0 || len(moved) > 0
		if reconcileErr == nil && len(m.PerNameMaps) > 0 {
			mergedBytes, dropped, reconcileErr = yamlengine.DropTemplateEqualNames(template, mergedBytes, m.PerNameMaps)
			changed = changed || len(dropped) > 0
		}
	}
	if reconcileErr != nil {
		var fileErr *FileError
		if errors.As(reconcileErr, &fileErr) {
			return hubBaseOutcome{}, fileErr
		}
		return hubBaseOutcome{}, &FileError{Module: m.Name, Path: cfgPath, Err: fmt.Errorf("reconcile %s: %w", m.Name, reconcileErr)}
	}

	outcome := hubBaseOutcome{result: Result{
		Module:    m.Name,
		Added:     added,
		Removed:   removed,
		Updated:   updated,
		Differs:   differs,
		KeptExtra: keptExtra,
		Dropped:   dropped,
		Preserved: preserved,
		Moved:     moved,
		Seed:      seed,
		Layer:     configengine.LayerDefault,
	}}
	if changed {
		if !m.SeedOnly && len(bytes.TrimSpace(mergedBytes)) == 0 {
			mergedBytes = []byte(configengine.SparseBaseHeader)
		}
		outcome.file = mergedBytes
	}
	if wantBase := templateBaseContent(m); m.SeedOnly && !(in.templateBasePresent && bytes.Equal(in.templateBase, wantBase)) {
		outcome.templateBase = wantBase
	}
	return outcome, nil
}

// dropDefaultedBlocksFromBase returns base without certain <profile>.<recipe> blocks,
// so that a follow keeps such a block as the operator's own.
// Dropped is a block that meets all of these:
// file holds it as base does.
// template does not hold it.
// file's defaults entry still names it once file has followed template.
// A default the file holds as base does is taken to follow template.
// base comes back unchanged when no block is to be dropped, and when base or file does not decode to that shape.
func dropDefaultedBlocksFromBase(base, template, file []byte) ([]byte, error) {
	var fileTops, baseTops, templateTops map[string]any
	if yaml.Unmarshal(file, &fileTops) != nil || yaml.Unmarshal(base, &baseTops) != nil {
		return base, nil
	}
	if err := yaml.Unmarshal(template, &templateTops); err != nil {
		return nil, fmt.Errorf("parse the template: %w", err)
	}
	defaults, _ := fileTops[runprofile.DefaultsEntry].(map[string]any)
	baseDefaults, _ := baseTops[runprofile.DefaultsEntry].(map[string]any)
	templateDefaults, _ := templateTops[runprofile.DefaultsEntry].(map[string]any)
	dropped := false
	for recipe, named := range defaults {
		profile, _ := named.(string)
		if baseProfileName, _ := baseDefaults[recipe].(string); profile == baseProfileName {
			profile, _ = templateDefaults[recipe].(string)
		}
		baseProfile, _ := baseTops[profile].(map[string]any)
		templateProfile, _ := templateTops[profile].(map[string]any)
		baseBlock, inBase := baseProfile[recipe]
		_, inTemplate := templateProfile[recipe]
		fileProfile, _ := fileTops[profile].(map[string]any)
		if inBase && !inTemplate && reflect.DeepEqual(fileProfile[recipe], baseBlock) {
			delete(baseProfile, recipe)
			dropped = true
		}
	}
	if !dropped {
		return base, nil
	}
	return yaml.Marshal(baseTops)
}

// moveSettingsBlocks moves the old keys of every second-level mapping of document, the file of the module named module.
// It returns one line per change, naming the file and its block.
// A document that is no mapping comes back unchanged.
func moveSettingsBlocks(mover *configreg.SettingsMover, module string, document []byte) ([]byte, []string, error) {
	var tops map[string]yaml.Node
	if yaml.Unmarshal(document, &tops) != nil {
		return document, nil, nil
	}
	var lines []string
	for _, top := range slices.Sorted(maps.Keys(tops)) {
		node := tops[top]
		var blocks map[string]yaml.Node
		if node.Kind != yaml.MappingNode || node.Decode(&blocks) != nil {
			continue
		}
		for _, second := range slices.Sorted(maps.Keys(blocks)) {
			block := top + "." + second
			moved, blockLines, err := mover.Move(document, []string{top, second})
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", block, err)
			}
			document = moved
			for _, line := range blockLines {
				lines = append(lines, fmt.Sprintf("%s.yaml %s %s", module, block, line))
			}
		}
	}
	return document, lines, nil
}
