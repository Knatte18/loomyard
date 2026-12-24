// parse.go implements Parse, the byte-slice recipe decoder.
// It performs every shape check a Recipe must pass before it may be built.
// It does not validate routing.

package shedbuild

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"gopkg.in/yaml.v3"
)

// supportedVersion is the only recipe version accepted.
const supportedVersion = 1

// legalVerifySources are the values accepted for a recipe's verify_source.
var legalVerifySources = []string{"plan", "tree_scope"}

// Parse decodes data into a Recipe that has passed every shape check required before it may be built.
// A recipe file is exactly one YAML document.
//
// Parse validates nothing about routing: it never checks edges, segments, acyclicity or reachability.
// Do not add those checks here, because a second copy of them drifts.
func Parse(data []byte) (Recipe, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var recipe Recipe
	if err := dec.Decode(&recipe); err != nil {
		if errors.Is(err, io.EOF) {
			return Recipe{}, errors.New("shedbuild: recipe is empty")
		}
		return Recipe{}, fmt.Errorf("shedbuild: %w", err)
	}

	// A recipe file holds exactly one YAML document.
	// KnownFields offers no protection past the first document, and decoding stops there,
	// so a later one would be dropped silently.
	var trailing yaml.Node
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return Recipe{}, fmt.Errorf("shedbuild: %w", err)
		}
		return Recipe{}, fmt.Errorf("shedbuild: recipe carries more than one YAML document (a stray \"---\" at line %d); a recipe is exactly one document, and everything after the first was being dropped silently", trailing.Line)
	}

	if err := checkRecipeShape(recipe); err != nil {
		return Recipe{}, err
	}

	return recipe, nil
}

// checkRecipeShape checks the recipe's shape and returns the first failure.
func checkRecipeShape(recipe Recipe) error {
	if recipe.Version != supportedVersion {
		return fmt.Errorf("shedbuild: unsupported recipe version %d (supported: %d)", recipe.Version, supportedVersion)
	}
	if recipe.Entry == "" {
		return errors.New("shedbuild: entry must not be empty")
	}
	if len(recipe.Terminals) == 0 {
		return errors.New("shedbuild: terminals must not be empty")
	}
	if len(recipe.Producers) == 0 {
		return errors.New("shedbuild: producers must not be empty")
	}
	if recipe.Contract != "" && recipe.Contract != loomContract {
		return fmt.Errorf("shedbuild: contract %q is not a legal value (legal: %s); way forward: set it to one of them or remove it", recipe.Contract, loomContract)
	}
	if recipe.VerifySource != "" && !slices.Contains(legalVerifySources, recipe.VerifySource) {
		return fmt.Errorf("shedbuild: verify_source %q is not a legal value (legal: %s); way forward: set it to one of them or remove it", recipe.VerifySource, strings.Join(legalVerifySources, ", "))
	}

	seen := make(map[string]int, len(recipe.Producers))
	for i, row := range recipe.Producers {
		if err := checkRowShape(i, row, seen); err != nil {
			return err
		}
		seen[row.Name] = i
	}

	return nil
}

// checkRowShape checks the shape of the row at index i.
// seen maps the name of each earlier row to its index.
func checkRowShape(i int, row Row, seen map[string]int) error {
	if row.Name == "" {
		return fmt.Errorf("shedbuild: producer %d: name must not be empty", i)
	}
	if row.Block != "" || row.BlockGate != "" {
		if err := checkBlockRowShape(i, row); err != nil {
			return err
		}
	} else {
		if row.Engine == shedrecipe.EngineBlock {
			return fmt.Errorf("shedbuild: producer %d %q: engine %s is reserved for block rows; way forward: write the row as a block row with block and block_gate", i, row.Name, shedrecipe.EngineBlock)
		}
		if row.Engine == "" {
			return fmt.Errorf("shedbuild: producer %d %q: engine must not be empty", i, row.Name)
		}
		if row.MaxBounces < 0 {
			return fmt.Errorf("shedbuild: producer %d %q: max_bounces must not be negative, got %d", i, row.Name, row.MaxBounces)
		}
	}
	if earlier, ok := seen[row.Name]; ok {
		return fmt.Errorf("shedbuild: producer %d %q: duplicate name, already defined by producer %d", i, row.Name, earlier)
	}
	if _, err := parseEntryGate(row); err != nil {
		return err
	}
	return nil
}

// checkBlockRowShape checks the shape of a block row at index i:
// it carries only name, block, block_gate and on_done, and needs both block and block_gate.
// It does not check whether its on_done is set, or whether the recipe its block names exists.
func checkBlockRowShape(i int, row Row) error {
	var set []string
	for _, key := range []struct {
		name string
		set  bool
	}{
		{"engine", row.Engine != ""},
		{"config", row.Config != nil},
		{"on_stuck", row.OnStuck != ""},
		{"on_reroute", row.OnReroute != ""},
		{"segment", row.Segment != ""},
		{"max_bounces", row.MaxBounces != 0},
		{"entry_gate", len(row.EntryGate) > 0},
	} {
		if key.set {
			set = append(set, key.name)
		}
	}
	if len(set) > 0 {
		keys := strings.Join(set, ", ")
		return fmt.Errorf("shedbuild: producer %d %q: a block row carries only name, block, block_gate and on_done, and sets %s; way forward: remove %s, since the block's rows carry their own", i, row.Name, keys, keys)
	}
	for _, key := range []struct {
		name  string
		value string
	}{
		{"block", row.Block},
		{"block_gate", row.BlockGate},
	} {
		if key.value == "" {
			return fmt.Errorf("shedbuild: producer %d %q: a block row needs %s; way forward: set %s, block_gate naming one of the shipped checks", i, row.Name, key.name, key.name)
		}
	}
	return nil
}
