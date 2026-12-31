// seed.go declares the seed.json contract: the Seed struct, the closed driver and recipe vocabularies,
// and the reading, writing and listing of seeds.
// seed.json is written once at run creation and never mutated mid-run.

package shedrun

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// ErrDisagreeingSeed is the sentinel WriteSeed wraps its own refusal in
// when an existing seed at runID disagrees with the one being written.
// It marks a recoverable verdict, distinct from a path-resolution or write failure.
var ErrDisagreeingSeed = errors.New("shedrun: disagreeing seed")

// Seed records a run's chosen recipe, driver, and parameters at seed time: the durable, write-once
// artefact this package alone parses and writes as seed.json.
type Seed struct {
	// Recipe is the recipe name this run was seeded to arm: one of RecipeNames().
	Recipe string `json:"recipe"`
	// Driver is the driver that drives the run: DriverGo.
	Driver string `json:"driver"`
	// Params carries the run's seed-time parameters, keyed by name.
	// It is omitted from the encoded JSON entirely when empty.
	Params map[string]string `json:"params,omitempty"`
	// StartedAt is the time the run was seeded, RFC 3339 in UTC.
	// WriteSeed stamps it when empty; a seed file written before the field existed has none.
	StartedAt string `json:"started_at,omitempty"`
}

// DriverGo is the one driver a Seed's Driver field may hold: the driver implemented in Go.
const DriverGo = "go"

// seedLockSuffix ends the name of the lock guarding the run's seed.
const seedLockSuffix = ".lock"

// formerDriverLLM is the removed driver that a seed written before its removal may name.
const formerDriverLLM = "llm"

// ValidateDriver returns an error unless driver is a legal Seed.Driver value.
func ValidateDriver(driver string) error {
	if driver != DriverGo {
		return fmt.Errorf("shedrun: unknown driver %q; must be %q", driver, DriverGo)
	}
	return nil
}

// The closed recipe-name vocabulary a Seed's Recipe field may hold.
// Declare recipe names here only.
const (
	// RecipeTapestry names the tapestry recipe, the run that discusses and plans a task before building it.
	RecipeTapestry = "tapestry"
	// RecipeBatten names the batten recipe.
	RecipeBatten = "batten"
	// RecipeDarn names the darn recipe.
	RecipeDarn = "darn"
	// RecipePawl names the pawl recipe, a beam's life.
	RecipePawl = "pawl"
	// RecipeSampler names the sampler recipe, a run whose build is one interactive agent session with the operator.
	RecipeSampler = "sampler"
	// RecipeMotif names the motif recipe, the run that makes a sketch, the decision record, from a task and lands no code.
	// The tapestry recipe also runs it as its Motif block.
	RecipeMotif = "motif"
	// RecipeArras names the arras recipe.
	// It is the run that plans, builds and lands a task from its approved decision record.
	// Discussion never runs in it; the tapestry recipe also runs it as its Arras block, after Discussion.
	RecipeArras = "arras"
	// RecipeRaddle names the raddle recipe.
	// It is the run that splits a Sketch into entries and files them on the board once they are approved.
	// It is the one recipe whose task may carry a Sketch's decision record and its sketch type label.
	RecipeRaddle = "raddle"
	// RecipeHardener names the hardener recipe.
	// It is the run that drives a module of the repository on the substrate its campaign names, round after round.
	// It lands the fixes its rounds make.
	RecipeHardener = "hardener"
)

// formerRecipeArras is the arras recipe's former name, which a seed or board entry written before the rename holds.
const formerRecipeArras = "jacquard"

// CurrentRecipeName returns the recipe a stored recipe name names today:
// RecipeArras for the arras recipe's former name, and name itself for any other.
// Pass a stored recipe name through it, so a seed or board entry written before the rename still runs.
func CurrentRecipeName(name string) string {
	if name == formerRecipeArras {
		return RecipeArras
	}
	return name
}

// RecipeNames returns the closed recipe-name vocabulary as a freshly allocated, sorted slice.
// Changing the returned slice affects no other caller.
func RecipeNames() []string {
	return []string{RecipeArras, RecipeBatten, RecipeDarn, RecipeHardener, RecipeMotif, RecipePawl, RecipeRaddle, RecipeSampler, RecipeTapestry}
}

// ValidateRecipe reports whether name is a legal Seed.Recipe value.
func ValidateRecipe(name string) error {
	for _, candidate := range RecipeNames() {
		if name == candidate {
			return nil
		}
	}
	return fmt.Errorf("shedrun: unknown recipe %q; available recipes: %v", name, RecipeNames())
}

// ReadSeed reads the seed for runID under l, returning (Seed{}, false, nil) when no seed has been written yet.
// It accepts an unknown key, which WriteSeed never rewrites away.
// It reads a recipe stored under a recipe's former name under its current name.
// It reads an absent or empty Driver, and the removed driver's name, as DriverGo.
// A seed it finds has a legal Driver and no empty Params key.
func ReadSeed(l *lymcwd.Location, runID string) (Seed, bool, error) {
	if err := ValidateRunID(ResolveRunID(l, runID)); err != nil {
		return Seed{}, false, err
	}

	data, err := os.ReadFile(SeedFile(l, runID))
	if err != nil {
		if os.IsNotExist(err) {
			return Seed{}, false, nil
		}
		return Seed{}, false, fmt.Errorf("shedrun: read seed for run %q: %w", runID, err)
	}

	seed, err := ParseSeed(data)
	if err != nil {
		return Seed{}, false, fmt.Errorf("shedrun: seed for run %q: %w", runID, err)
	}
	return seed, true, nil
}

// ParseSeed decodes data, the bytes of a seed.json read elsewhere, such as from a git tree.
// It accepts an unknown key, which WriteSeed never rewrites away.
// It reads a recipe stored under a recipe's former name under its current name.
// It reads an absent or empty Driver, and the removed driver's name, as DriverGo.
// A seed it returns without an error has a legal Driver and no empty Params key.
func ParseSeed(data []byte) (Seed, error) {
	seed, err := decodeSeed(data)
	if err != nil {
		return Seed{}, fmt.Errorf("decode: %w", err)
	}

	seed.Recipe = CurrentRecipeName(seed.Recipe)
	if err := ValidateDriver(seed.Driver); err != nil {
		return Seed{}, err
	}
	for key := range seed.Params {
		if key == "" {
			return Seed{}, errors.New("params key must not be empty")
		}
	}

	return seed, nil
}

// decodeSeed decodes data as a Seed, accepting a JSON key Seed does not declare.
// The recipe is decoded as written.
// An absent or empty driver, and the removed driver's name, are decoded as DriverGo.
func decodeSeed(data []byte) (Seed, error) {
	var seed Seed
	if err := json.Unmarshal(data, &seed); err != nil {
		return Seed{}, err
	}
	if seed.Driver == "" || seed.Driver == formerDriverLLM {
		seed.Driver = DriverGo
	}
	return seed, nil
}

// WriteSeed writes seed for runID under l, creating the run's directory.
// Writing the same seed twice is a no-op the second time.
// A disagreeing existing seed is left in place, and the error wraps ErrDisagreeingSeed.
// Of several concurrent writers of disagreeing seeds, exactly one writes its own.
// Agreement means recipe, driver and params only, so a re-written agreeing seed keeps its original StartedAt.
// An agreeing seed is left byte for byte, unknown keys included.
// A seed with no StartedAt is stamped with the current time;
// a given one is kept.
func WriteSeed(l *lymcwd.Location, runID string, seed Seed) error {
	if err := ValidateRunID(ResolveRunID(l, runID)); err != nil {
		return err
	}
	if err := ValidateRecipe(seed.Recipe); err != nil {
		return err
	}
	if err := ValidateDriver(seed.Driver); err != nil {
		return err
	}

	if err := os.MkdirAll(RunDir(l, runID), 0o755); err != nil {
		return fmt.Errorf("shedrun: create run directory for run %q: %w", runID, err)
	}

	if seed.StartedAt == "" {
		seed.StartedAt = time.Now().UTC().Format(time.RFC3339)
	}

	encoded, err := json.MarshalIndent(seed, "", "  ")
	if err != nil {
		return fmt.Errorf("shedrun: encode seed for run %q: %w", runID, err)
	}

	path := SeedFile(l, runID)
	lockPath := lock.TrackedFileLockPath(path, seedLockSuffix)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return fmt.Errorf("shedrun: create the seed lock's directory for run %q: %w", runID, err)
	}
	held, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		return fmt.Errorf("shedrun: lock the seed of run %q: %w", runID, err)
	}
	defer func() { _ = held.Release() }()
	return writeSeedOnce(path, runID, seed, encoded)
}

// writeSeedOnce writes encoded, the JSON of seed, at path unless a seed stands there.
// A standing seed that agrees with seed is left as it is, and one that disagrees is an ErrDisagreeingSeed.
// The caller must hold the seed's lock.
func writeSeedOnce(path, runID string, seed Seed, encoded []byte) error {
	existing, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("shedrun: read existing seed for run %q: %w", runID, err)
		}
	} else {
		existingSeed, decodeErr := decodeSeed(existing)
		if decodeErr != nil {
			return fmt.Errorf("shedrun: decode existing seed for run %q: %w", runID, decodeErr)
		}
		if existingSeed.Recipe == seed.Recipe && existingSeed.Driver == seed.Driver && paramsEqual(existingSeed.Params, seed.Params) {
			return nil
		}
		return fmt.Errorf("%w: run %q is already seeded with %+v; refusing to overwrite with %+v; way forward: keep the existing seed and drive it (\"%s status %s\" shows it), or address a different run-id", ErrDisagreeingSeed, runID, existingSeed, seed, commandsOf(existingSeed.Recipe), runID)
	}

	if err := fsx.AtomicWriteInExistingDir(path, encoded, 0o644); err != nil {
		return fmt.Errorf("shedrun: write seed for run %q: %w", runID, err)
	}
	return nil
}

// commandsOf returns the command group whose verbs drive a run of recipe.
func commandsOf(recipe string) string {
	if recipe == RecipeBatten {
		return "lym batten"
	}
	return "lym loom"
}

// paramsEqual reports whether a and b hold the same set of key-value pairs.
func paramsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		other, ok := b[key]
		if !ok || other != value {
			return false
		}
	}
	return true
}

// List returns every run-id under l that has a readable seed.json, sorted.
// It returns an empty slice with no error when the directory holding the runs does not exist at all.
func List(l *lymcwd.Location) ([]string, error) {
	parent := filepath.Join(l.AnchorPath(), lymdirs.LymDirName, shedDirName)

	entries, err := os.ReadDir(parent)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("shedrun: list runs: %w", err)
	}

	var runIDs []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := os.ReadFile(filepath.Join(parent, entry.Name(), "seed.json")); err != nil {
			continue
		}
		runIDs = append(runIDs, entry.Name())
	}

	sort.Strings(runIDs)
	return runIDs, nil
}

// MissingSeedMessage renders the one shared "no seed at this run-id" refusal:
// it names the addressed runID, lists existing sorted, says that no run is seeded yet when existing is empty,
// and closes with remedy.
// The rendered text carries no "kind" field and no structure a caller could mistake for one, and none may be added:
// the step refusal-kind vocabulary is closed, and a missing run is not one of its values.
func MissingSeedMessage(prefix, runID string, existing []string, remedy string) string {
	sorted := append([]string(nil), existing...)
	sort.Strings(sorted)

	if len(sorted) == 0 {
		return fmt.Sprintf("%s: no seed found for run %q; no run is seeded yet. %s", prefix, runID, remedy)
	}
	return fmt.Sprintf("%s: no seed found for run %q; seeded runs: %v. %s", prefix, runID, sorted, remedy)
}
