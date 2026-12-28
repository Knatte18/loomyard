// Package agentprompt composes the launch prompt of a spawned agent from its opening stencil.
// Every prompt it composes carries the edit directive of the engine it is worded for,
// and the parent directive its caller chose.
package agentprompt

import (
	"fmt"
	"maps"

	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// Opening names an agent's opening stencil and what its prompt is worded for.
type Opening struct {
	// StencilsDir is the directory the stencils are read from at call time.
	StencilsDir string
	// Engine is the name of the engine the agent launches on.
	Engine string
	// Stencil is the registered name of the opening stencil.
	Stencil string
	// ParentDirective is the rendered parent directive.
	ParentDirective string
}

// Compose returns the launch prompt of the agent that opening describes.
// The stencil's fragments and engine blocks stand in place, in the engine's wording.
// values fills every marker but those of the parent directive and the edit directive, and is left as it was.
func Compose(opening Opening, values map[string]string) (string, error) {
	editDirective, err := editdirective.Directive(opening.StencilsDir, opening.Engine)
	if err != nil {
		return "", err
	}
	template, err := stencilstore.ReadForEngine(opening.StencilsDir, opening.Engine, opening.Stencil)
	if err != nil {
		return "", fmt.Errorf("read stencil %q: %w", opening.Stencil, err)
	}
	markers := maps.Clone(values)
	markers[parentdirective.MarkerName] = opening.ParentDirective
	markers[editdirective.MarkerName] = editDirective
	filled, err := stencil.Fill(template, markers)
	if err != nil {
		return "", fmt.Errorf("fill stencil %q: %w", opening.Stencil, err)
	}
	return string(filled), nil
}
