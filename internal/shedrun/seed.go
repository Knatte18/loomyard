// seed.go declares the seed.json contract: the Seed struct, the closed driver and recipe
// vocabularies, and ReadSeed/WriteSeed/List, the sole parser and writer of the file anywhere in this
// repository. seed.json is written once at run creation and never mutated mid-run, so ReadSeed reads
// it with no lock. The driver vocabulary is closed at two values; whether a given recipe can honour
// DriverLLM is decided at the seeding sites by that recipe's bootstrap-verb capability, not here.

package shedrun

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// ErrDisagreeingSeed is the sentinel WriteSeed wraps its own refusal in when an existing seed at
// runID disagrees with the one being written -- a business judgment a caller can route to a
// recoverable verdict, distinct from a path-resolution or write failure.
var ErrDisagreeingSeed = errors.New("shedrun: disagreeing seed")

// Seed records a run's chosen recipe, driver, and parameters at seed time: the durable, write-once
// artefact this package alone parses and writes as seed.json.
type Seed struct {
	// Recipe is the recipe name this run was seeded to arm: one of RecipeNames().
	Recipe string `json:"recipe"`
	// Driver is the driver this run's child uses: one of DriverGo or DriverLLM.
	Driver string `json:"driver"`
	// Params carries the run's seed-time parameters, keyed by name.
	// It is omitted from the encoded JSON entirely when empty.
	Params map[string]string `json:"params,omitempty"`
	// StartedAt is the time the run was seeded, RFC 3339 in UTC.
	// WriteSeed stamps it when empty; a seed file written before the field existed has none.
	StartedAt string `json:"started_at,omitempty"`
}

// The closed driver vocabulary a Seed's Driver field may hold.
const (
	// DriverGo is the shipped driver: a Go-implemented producer arming the run's child directly.
	DriverGo = "go"
	// DriverLLM names a loom driver session inside the run's own worktree, booted by the recipe's
	// bootstrap verb. Whether a given recipe can honour it is decided at the seeding sites by that
	// recipe's bootstrap-verb capability, not by ValidateDriver.
	DriverLLM = "llm"
)

// ValidateDriver reports whether driver is a legal Seed.Driver value.
// It accepts DriverGo and DriverLLM, and refuses any other value as unknown by naming both legal
// values.
func ValidateDriver(driver string) error {
	switch driver {
	case DriverGo, DriverLLM:
		return nil
	default:
		return fmt.Errorf("shedrun: unknown driver %q; must be %q or %q", driver, DriverGo, DriverLLM)
	}
}

// The closed recipe-name vocabulary a Seed's Recipe field may hold.
// internal/shedrun is the sole declarer of this vocabulary, per the overview's
// shedrun-owns-the-recipe-name-vocabulary Shared Decision; internal/shedcli's recipes map is the sole
// name-to-arming-function table and stays in sync with this vocabulary via a meta-test there.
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
// A reader of a stored recipe name passes it through, so a seed or board entry written before the rename still runs.
func CurrentRecipeName(name string) string {
	if name == formerRecipeArras {
		return RecipeArras
	}
	return name
}

// RecipeNames returns the closed recipe-name vocabulary as a freshly allocated, sorted slice.
// Callers must not rely on a fixed order beyond "sorted" and must not mutate the vocabulary through
// the returned slice affecting any other caller, since each call allocates its own.
func RecipeNames() []string {
	return []string{RecipeArras, RecipeBatten, RecipeDarn, RecipeHardener, RecipeMotif, RecipePawl, RecipeRaddle, RecipeSampler, RecipeTapestry}
}

// ValidateRecipe reports whether name is a legal Seed.Recipe value.
// On refusal, the error names every recipe.
func ValidateRecipe(name string) error {
	for _, candidate := range RecipeNames() {
		if name == candidate {
			return nil
		}
	}
	return fmt.Errorf("shedrun: unknown recipe %q; available recipes: %v", name, RecipeNames())
}

// ReadSeed reads the seed for runID under l, returning (Seed{}, false, nil) when no seed has been written yet.
// It validates runID first, reads SeedFile(l, runID) with no lock -- the seed is write-once and never mutated mid-run.
// It accepts an unknown key, which WriteSeed never rewrites away.
// It defaults an absent or empty Driver to DriverGo, and validates the decoded Driver and every Params key being non-empty.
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

// ParseSeed decodes data, the bytes of a seed.json a caller read elsewhere, such as from a git tree.
// It accepts an unknown key, which WriteSeed never rewrites away.
// It reads a recipe stored under a recipe's former name under its current name.
// It defaults an absent or empty Driver to DriverGo, and validates the decoded Driver and every Params key being non-empty.
func ParseSeed(data []byte) (Seed, error) {
	seed, err := decodeSeed(data)
	if err != nil {
		return Seed{}, fmt.Errorf("decode: %w", err)
	}

	seed.Recipe = CurrentRecipeName(seed.Recipe)
	if seed.Driver == "" {
		seed.Driver = DriverGo
	}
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
func decodeSeed(data []byte) (Seed, error) {
	var seed Seed
	if err := json.Unmarshal(data, &seed); err != nil {
		return Seed{}, err
	}
	return seed, nil
}

// WriteSeed writes seed for runID under l.
// It validates runID, seed.Recipe, and seed.Driver first, creates RunDir(l, runID), and is idempotent
// against a byte-identical existing seed -- calling WriteSeed twice with the same seed is a no-op the
// second time -- while refusing a disagreeing existing seed with an ErrDisagreeingSeed-wrapped
// message naming both the existing and the incoming values.
// Agreement means recipe, driver and params only, so a re-written agreeing seed keeps its original StartedAt.
// An agreeing seed is left byte for byte, unknown keys included.
// A seed with no StartedAt is stamped with the current time before it is encoded; a given one is kept.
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

	path := SeedFile(l, runID)
	encoded, err := json.MarshalIndent(seed, "", "  ")
	if err != nil {
		return fmt.Errorf("shedrun: encode seed for run %q: %w", runID, err)
	}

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
		if existingSeed.Driver == "" {
			existingSeed.Driver = DriverGo
		}
		if existingSeed.Recipe == seed.Recipe && existingSeed.Driver == seed.Driver && paramsEqual(existingSeed.Params, seed.Params) {
			return nil
		}
		return fmt.Errorf("%w: run %q is already seeded with %+v; refusing to overwrite with %+v; way forward: keep the existing seed and drive it (\"lym shed status %s\" shows it), or address a different run-id", ErrDisagreeingSeed, runID, existingSeed, seed, runID)
	}

	if err := os.WriteFile(path, encoded, 0o644); err != nil {
		return fmt.Errorf("shedrun: write seed for run %q: %w", runID, err)
	}
	return nil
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
// It enumerates directories directly under filepath.Join(l.AnchorPath(), lymdirs.LymDirName, shedDirName), keeps only those holding a readable seed.json, and returns an empty slice with no error when that parent directory does not exist at all.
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

// MissingSeedMessage renders the one shared "no seed at this run-id" refusal: it names the addressed
// runID, lists existing sorted, says plainly that no run is seeded yet when existing is empty, and
// closes with remedy.
// Both internal/loomcli and internal/battencli call it so the two paths word the refusal identically;
// neither may import the other.
// The rendered text carries no "kind" field and no structure a caller could mistake for one -- the
// step refusal-kind vocabulary is pinned closed at five values, and a missing run is not a sixth.
func MissingSeedMessage(prefix, runID string, existing []string, remedy string) string {
	sorted := append([]string(nil), existing...)
	sort.Strings(sorted)

	if len(sorted) == 0 {
		return fmt.Sprintf("%s: no seed found for run %q; no run is seeded yet. %s", prefix, runID, remedy)
	}
	return fmt.Sprintf("%s: no seed found for run %q; seeded runs: %v. %s", prefix, runID, sorted, remedy)
}
