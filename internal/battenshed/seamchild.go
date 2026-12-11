// seamchild.go implements NewSeedChild, the producer that seeds the task worktree's own inner shed run.
// The recipe comes from the Board task's type.
// The driver comes from the prime seed's typed child_driver, else the recipe's driver_kind, else shed.driver_kind.

package battenshed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// seedChildProducer writes, commits and pushes the child worktree's own seed file.
// It derives the recipe from the Board task's type.
// The driver comes from the prime seed's typed child_driver, else the recipe's driver_kind, else shed.driver_kind.
type seedChildProducer struct {
	name       string
	slug       string
	deps       SeedChildDeps
	scratchDir string
}

var _ shedengine.ShedProducer = (*seedChildProducer)(nil)

// NewSeedChild returns a shedengine.ShedProducer that seeds the child worktree's own inner shed run.
// Its Call reads the Board task's type, writes the run settings, then writes, commits and pushes the seed.
//
// name is passed in rather than hardcoded because a second producer list may name this row independently.
// slug is used only as a log field and in stuck-reason text; it is never compared, parsed, or used for control flow.
func NewSeedChild(name, slug string, deps SeedChildDeps, scratchDir string) shedengine.ShedProducer {
	if deps.MarkWatched == nil {
		deps.MarkWatched = func(context.Context) (bool, error) { return false, nil }
	}
	return &seedChildProducer{
		name:       name,
		slug:       slug,
		deps:       deps,
		scratchDir: scratchDir,
	}
}

// Call implements shedengine.ShedProducer.
//
// It reads the Board task's type fresh at each Call, never a value captured at wiring time,
// so a type corrected after prime was seeded is still honoured.
// It then writes the task worktree's local config overrides from the Board task's run settings.
// It reads the driver after them, so a shed.driver_kind in those settings is seen.
// Then it writes, commits and pushes the seed, in that order.
//
// Verdicts: Done on a successful write-and-commit.
// Stuck on an unreadable Board, run settings that do not validate, a refused recipe, or a failed commit.
// A refused recipe is a deps.WriteSeed error wrapping one of the three sentinels:
// ErrUnknownRecipe, ErrUnsupportedChildRecipe, or ErrDisagreeingChildSeed.
// Each stuck reason names the step that failed.
// A hard error comes from a deps.ChildDriver failure.
// A deps.WriteSeed failure that wraps none of the three sentinels is also a hard error.
// It covers a path-resolution or write failure.
// A failed push logs a warning and still returns Done:
// an offline machine must not halt a run, and the next push on that pair catches the branch up.
// It then asks deps.MarkWatched to write or remove the batten-watched marker.
// That lets the child's first driver launch already render the watched rule.
// A failure there only logs a warning.
func (p *seedChildProducer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	recipe, err := p.deps.ReadBoardType(ctx)
	if err != nil {
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		reason := fmt.Sprintf("read Board task type failed: %s", err.Error())
		reportStuck(p.name, reason, p.scratchDir, "slug", p.slug)
		return shedengine.Stuck, shedengine.OutputPointer{Reason: reason}, nil
	}
	if reason, err := p.writeRunSettings(ctx, recipe); err != nil || reason != "" {
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		if err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		reportStuck(p.name, reason, p.scratchDir, "slug", p.slug)
		return shedengine.Stuck, shedengine.OutputPointer{Reason: reason}, nil
	}

	driver, err := p.deps.ChildDriver(recipe)
	if err != nil {
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		return "", shedengine.OutputPointer{}, fmt.Errorf("battenshed: %s: read child driver: %w", p.name, err)
	}

	if err := p.deps.WriteSeed(ctx, recipe, driver); err != nil {
		if reason, refused := childRecipeRefusal(recipe, err); refused {
			if cerr := cancelErr(ctx, p.name); cerr != nil {
				return "", shedengine.OutputPointer{}, cerr
			}
			reportStuck(p.name, reason, p.scratchDir, "slug", p.slug)
			return shedengine.Stuck, shedengine.OutputPointer{Reason: reason}, nil
		}
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		return "", shedengine.OutputPointer{}, fmt.Errorf("battenshed: %s: write seed: %w", p.name, err)
	}

	if err := p.deps.CommitSeed(ctx); err != nil {
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		reason := fmt.Sprintf("commit seed failed: %s", err.Error())
		reportStuck(p.name, reason, p.scratchDir, "slug", p.slug)
		return shedengine.Stuck, shedengine.OutputPointer{Reason: reason}, nil
	}

	if err := p.deps.PushSeed(ctx); err != nil {
		logger.Warn("battenshed: push seed failed; the next push on this pair will catch the branch up", "producer", p.name, "slug", p.slug, "error", err)
	}

	if _, err := p.deps.MarkWatched(ctx); err != nil {
		logger.Warn("battenshed: could not write or remove the batten-watched marker; the child's driver keeps its own parent notifications", "producer", p.name, "slug", p.slug, "error", err)
	}

	if cerr := cancelErr(ctx, p.name); cerr != nil {
		return "", shedengine.OutputPointer{}, cerr
	}
	return shedengine.Done, shedengine.OutputPointer{}, nil
}

// writeRunSettings writes the Board task's run settings into the task worktree's local config layer.
// The settings are laid over the run profile's block for recipe.
// It writes the local file of each module the settings name.
// A file of a named module that another writer made keeps that writer's keys, and gains the settings' other keys.
// A map or entry the module carries whole stays as that writer holds it.
// The keys an earlier Call added to such a file are replaced by the current ones, or dropped with the module's settings.
// It logs one warning per such file the settings name.
// It then removes the local file of each module whose file an earlier Call made and the settings no longer name.
// It logs one warning per removed file.
// A local file another writer made is never removed.
// The scratch directory records the modules whose file it made.
// It also records the keys it added to other writers' files.
// A non-empty reason means the row stands Stuck.
// An unreadable board, an unknown profile or a profile with no block for recipe causes that.
// So does a key that no longer validates.
// So does another writer's file that does not validate with the settings laid under it.
// Any other failure is returned as an error.
// Every Call redoes the whole write.
// A Call interrupted between its writes and its removals leaves nothing the next Call does not settle.
// Both records name everything such a Call may have written.
func (p *seedChildProducer) writeRunSettings(ctx context.Context, recipe string) (reason string, err error) {
	settings, err := p.deps.ReadRunSettings(ctx)
	if err != nil {
		return fmt.Sprintf("read Board task run settings failed: %s", err.Error()), nil
	}
	settings.Recipe = recipe
	documents, err := p.deps.PrepareRunSettings(settings)
	if err != nil {
		if errors.Is(err, ErrInvalidRunSettings) {
			return fmt.Sprintf("%s; way forward: correct the task's profile or run_settings with `lym board upsert`, or the profile itself with `lym config profiles` from the hub's prime worktree, then `lym batten run %s`", err.Error(), p.slug), nil
		}
		return "", fmt.Errorf("battenshed: %s: prepare run settings: %w", p.name, err)
	}
	modules := make([]string, 0, len(documents))
	for module := range documents {
		modules = append(modules, module)
	}
	sort.Strings(modules)
	var earlier []string
	if err := p.readRecord(writtenOverridesRecord, &earlier); err != nil {
		return "", fmt.Errorf("battenshed: %s: read the record of written local overrides: %w", p.name, err)
	}
	// added maps each module whose file another writer made to the keys each Call that may have written it added.
	added := map[string][][]byte{}
	if err := p.readRecord(addedKeysRecord, &added); err != nil {
		return "", fmt.Errorf("battenshed: %s: read the record of keys added to local overrides: %w", p.name, err)
	}
	laying := slices.Concat(modules, slices.Collect(maps.Keys(added)))
	slices.Sort(laying)

	// A file another writer made is never recorded as written, so no later Call removes it or takes its keys for its own.
	var owned []string
	writes := slices.Clone(modules)
	addedAfter := map[string][][]byte{}
	for _, module := range slices.Compact(laying) {
		named := slices.Contains(modules, module)
		if !slices.Contains(earlier, module) {
			laid, nowAdded, found, err := p.deps.LayLocalOverride(ctx, module, documents[module], added[module])
			if errors.Is(err, ErrInvalidRunSettings) {
				return fmt.Sprintf("%s; way forward: correct that local override file or the task's run_settings, then `lym batten run %s`", err.Error(), p.slug), nil
			}
			if err != nil {
				return "", fmt.Errorf("battenshed: %s: lay the %s local override: %w", p.name, module, err)
			}
			if found {
				documents[module] = laid
				if named {
					added[module] = append(added[module], nowAdded)
					addedAfter[module] = [][]byte{nowAdded}
					logger.Warn("battenshed: kept the keys of a local config override this run did not make; they win over the task's run settings", "producer", p.name, "slug", p.slug, "module", module)
				} else {
					writes = append(writes, module)
				}
				continue
			}
		}
		delete(added, module)
		if named {
			owned = append(owned, module)
		}
	}
	slices.Sort(writes)
	possiblyWritten := slices.Clone(earlier)
	for _, module := range owned {
		if !slices.Contains(possiblyWritten, module) {
			possiblyWritten = append(possiblyWritten, module)
		}
	}
	if err := p.writeRecord(writtenOverridesRecord, possiblyWritten); err != nil {
		return "", fmt.Errorf("battenshed: %s: record the local overrides about to be written: %w", p.name, err)
	}
	if err := p.writeRecord(addedKeysRecord, added); err != nil {
		return "", fmt.Errorf("battenshed: %s: record the keys about to be added to local overrides: %w", p.name, err)
	}
	made := slices.Clone(earlier)
	for _, module := range writes {
		if err := p.deps.WriteLocalOverride(ctx, module, documents[module]); err != nil {
			// A module this Call did not get to has no file of this producer's, so a file made there later is another writer's.
			return "", errors.Join(fmt.Errorf("battenshed: %s: write the %s local override: %w", p.name, module, err), p.writeRecord(writtenOverridesRecord, made))
		}
		if slices.Contains(owned, module) && !slices.Contains(made, module) {
			made = append(made, module)
		}
	}
	stale := slices.DeleteFunc(slices.Clone(earlier), func(module string) bool { return slices.Contains(modules, module) })
	removed, err := p.deps.RemoveLocalOverrides(ctx, stale)
	if err != nil {
		return "", fmt.Errorf("battenshed: %s: remove stale local overrides: %w", p.name, err)
	}
	for _, path := range removed {
		logger.Warn("battenshed: removed a local config override the task's run settings no longer name", "producer", p.name, "slug", p.slug, "path", path)
	}
	if err := p.writeRecord(writtenOverridesRecord, owned); err != nil {
		return "", fmt.Errorf("battenshed: %s: record the written local overrides: %w", p.name, err)
	}
	if err := p.writeRecord(addedKeysRecord, addedAfter); err != nil {
		return "", fmt.Errorf("battenshed: %s: record the keys added to local overrides: %w", p.name, err)
	}
	return "", nil
}

// The records of a producer's local override writes, each a file name suffix under the scratch directory.
const (
	// writtenOverridesRecord lists the modules whose local override file the producer may have made.
	writtenOverridesRecord = "-local-overrides.json"
	// addedKeysRecord maps a module whose file another writer made to the keys the producer may have added to it.
	addedKeysRecord = "-added-override-keys.json"
)

// recordPath returns the path of the producer's record with the file name suffix.
func (p *seedChildProducer) recordPath(suffix string) string {
	return filepath.Join(p.scratchDir, p.name+suffix)
}

// readRecord decodes the producer's record with suffix into value.
// A missing record leaves value as it is.
// One that is not valid JSON is warned about and leaves it too, so no file is removed and no key dropped on its word.
func (p *seedChildProducer) readRecord(suffix string, value any) error {
	data, err := os.ReadFile(p.recordPath(suffix))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !json.Valid(data) {
		logger.Warn("battenshed: a record of local override writes does not decode, so it names nothing", "producer", p.name, "slug", p.slug, "path", p.recordPath(suffix))
		return nil
	}
	return json.Unmarshal(data, value)
}

// writeRecord replaces the producer's record with suffix by value, whole or not at all.
// A failed or killed write leaves the earlier record.
// A torn one would read as naming nothing and turn the producer's own files into another writer's.
func (p *seedChildProducer) writeRecord(suffix string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return fsx.AtomicWriteBytes(p.recordPath(suffix), data)
}

// childRecipeRefusal reports whether err is one of the three refusals a WriteSeed seam may raise.
// It also returns the stuck reason to record for the refusal.
// The refusals are: an unknown recipe name;
// a known recipe the task worktree cannot run as its own;
// or a pre-existing child seed that disagrees with the one being written.
// Any other error is a mechanism failure, not a refusal.
func childRecipeRefusal(recipe string, err error) (reason string, refused bool) {
	switch {
	case errors.Is(err, ErrUnknownRecipe):
		return fmt.Sprintf("unknown recipe name %q: %s", recipe, err.Error()), true
	case errors.Is(err, ErrUnsupportedChildRecipe):
		return fmt.Sprintf("Board task type %q cannot be the task worktree's own run: %s", recipe, err.Error()), true
	case errors.Is(err, ErrDisagreeingChildSeed):
		return fmt.Sprintf("the task worktree already has its own seed, and it disagrees with the one Seed-Child would write: %s", err.Error()), true
	default:
		return "", false
	}
}
