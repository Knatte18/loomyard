// batcher.go defines Batch, one ordered group of cards, and Batcher, the interface every batchifier implements.

package batcher

import "github.com/Knatte18/loomyard/internal/planparser"

// Batch is one ordered group of cards, the unit one implementer executes.
type Batch struct {
	Cards []planparser.Card

	// Profile is the registry key of the batchifier that formed this batch.
	Profile string

	// Estimate is the estimated peak context of the session that builds this batch, under that batchifier's weights;
	// zero when the batchifier does not estimate.
	Estimate float64

	// Breakdown records the components of the batch's estimate;
	// nil when the batchifier does not estimate.
	Breakdown *Breakdown
}

// Batcher groups a plan's flat card list into Batches.
type Batcher interface {
	// Batch groups cards, given in plan card order, into an ordered list of Batches.
	// No card runs in an earlier batch than a card it depends on, and each batch keeps card order.
	// A batchifier that groups only adjacent cards also returns its batches in card order.
	// plan carries the glyph language the estimator maps refs to files with.
	// sizes reads the worktree facts it weighs.
	// before is the number of batches the run executes ahead of cards[0],
	// so the k-th returned batch is the run's batch at position before + k.
	Batch(plan *planparser.Plan, cards []planparser.Card, sizes SizeSource, before int) ([]Batch, error)

	// Name reports this batchifier's registry key.
	Name() string
}
