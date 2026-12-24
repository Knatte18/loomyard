// recipe.go declares the types of a recipe document: Recipe, its producer Row, and EntryChecks.

package shedbuild

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Recipe is a decoded recipe document: the whole graph of producer rows plus its graph metadata.
//
// Entry and Terminals are graph metadata: the graph's stated entry and terminals, never inferred.
// AmendmentTarget names the row a plan amendment routes to; it is empty when the recipe sets none.
// Contract is empty or `loom`; `loom` declares the recipe a loom, which must satisfy the loom contract.
// VerifySource is empty, `plan` or `tree_scope`, and a loom recipe must set it.
type Recipe struct {
	Version         int      `yaml:"version"`
	Entry           string   `yaml:"entry"`
	AmendmentTarget string   `yaml:"amendment_target"`
	Contract        string   `yaml:"contract"`
	VerifySource    string   `yaml:"verify_source"`
	Terminals       []string `yaml:"terminals"`
	Producers       []Row    `yaml:"producers"`
}

// Row is one producer entry in a Recipe.
//
// Config is the row's portable configuration, and it must reach the row's engine as written,
// never normalised, lowercased, or key-walked, since each engine validates its own keys.
//
// A block row sets Block and BlockGate instead of an engine:
// Block names the recipe it runs, and BlockGate names the check that gates it.
// SkipTo and BlockPath sit outside the recipe format: only the expansion of block rows sets them.
// SkipTo is the row a skipped block row routes to.
// BlockPath lists the names of the enclosing block rows, outermost first, joined by "/".
type Row struct {
	Name       string         `yaml:"name"`
	Engine     string         `yaml:"engine"`
	Config     map[string]any `yaml:"config"`
	OnDone     string         `yaml:"on_done"`
	OnStuck    string         `yaml:"on_stuck"`
	OnReroute  string         `yaml:"on_reroute"`
	Segment    string         `yaml:"segment"`
	MaxBounces int            `yaml:"max_bounces"`
	EntryGate  EntryChecks    `yaml:"entry_gate"`
	Block      string         `yaml:"block"`
	BlockGate  string         `yaml:"block_gate"`
	SkipTo     string         `yaml:"-"`
	BlockPath  string         `yaml:"-"`
}

// EntryChecks is a row's entry_gate value: one check written as a scalar, or a list of checks that must all hold.
// Each check is raw text.
type EntryChecks []string

// UnmarshalYAML decodes a scalar into a one-check list and a sequence into the list of its scalars.
func (c *EntryChecks) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		var text string
		if err := node.Decode(&text); err != nil {
			return err
		}
		*c = EntryChecks{text}
		return nil
	case yaml.SequenceNode:
		var texts []string
		if err := node.Decode(&texts); err != nil {
			return err
		}
		*c = texts
		return nil
	default:
		return fmt.Errorf("line %d: entry_gate must be one check or a list of checks", node.Line)
	}
}
