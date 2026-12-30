// dag.go implements dagBatcher, the dependency-graph batcher.
// It groups cards that are not adjacent in the plan when no dependency edge is broken,
// and it prefers cards that touch the same files or packages so a batch reads that code once.

package batcher

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
)

// CostParams are the hard limits and weights of a batchifier that estimates a batch's cost.
type CostParams struct {
	// Budget is the estimated peak context above which a batch of two or more cards is not formed.
	Budget float64

	// MaxCards is the most cards one batch holds.
	MaxCards int

	// Weights are the estimator's coefficients.
	Weights Weights
}

// dagBatcher batches cards by dependency order and shared code rather than by plan adjacency.
type dagBatcher struct {
	name   string
	params CostParams
}

// NewDAG returns a dependency-graph batcher that reports name as its profile name.
// Each batch is priced at its position in the run with p's start coefficients:
// a non-zero p.Weights.BatchGrowth fits sessions that inherit a context growing per batch.
// A zero one fits cold sessions.
// A card whose own estimated peak context exceeds the budget runs alone, so no input leaves the grouping infeasible.
func NewDAG(name string, p CostParams) Batcher {
	return dagBatcher{name: name, params: p}
}

// Name reports the profile name this batchifier was built under.
func (b dagBatcher) Name() string {
	return b.name
}

// unplaced marks a card no batch holds yet.
const unplaced = -1

// Batch groups cards, given in plan order, into batches that respect the card dependency graph.
// A later card depends on an earlier one when any of these holds:
// it uses a ref the earlier card targets;
// the earlier card uses a ref it targets;
// both target one ref;
// it holds a Delete or Rename group;
// it covers one of the earlier card's targets;
// it names a member the earlier card re-signs;
// one of the two renames a member and the other a name that the member's glyph spells;
// its After field names the earlier card;
// or either card names a glyph-shaped ref no language of the plan can parse, whose overlap no comparison can rule out.
// Two equal refs are shared.
// So are two members when one's chain holds the other's.
// So is a member with a file or package ref that covers it.
// A shared ref makes a dependency only when the two cards, and the way each names the ref, also make one.
// Every edge runs from the earlier card to the later one, so the graph is acyclic and plan order is one valid order.
//
// The result holds every input card exactly once.
// No card lands in an earlier batch than a card it depends on,
// and a card never shares a batch with one that a cover, re-sign or owner rule keeps apart from it.
// Cards inside a batch keep plan order, so each dependency precedes its dependant.
// Batches come in the order they were formed.
// The k-th batch is at position before + k.
//
// A batch's first card is the first unplaced card whose dependencies are all placed.
// Each further card is the one sharing the most files and directories with the batch, lowest plan index on a tie.
// A card's files are those its targets and Uses name, and its directories are those of its targets.
// A card with nothing in common still joins when it fits.
// A batch of two or more cards holds at most MaxCards cards and keeps its estimated peak within Budget,
// so a card whose own peak exceeds Budget runs alone, and nothing halts or warns.
// Each returned Batch carries the profile name, its estimated peak at its own position, and the Breakdown behind it.
func (b dagBatcher) Batch(plan *planparser.Plan, cards []planparser.Card, sizes SizeSource, before int) ([]Batch, error) {
	w := b.params.Weights
	loads := make([]cardLoad, len(cards))
	for i, card := range cards {
		load, err := loadCard(plan, card, sizes, w)
		if err != nil {
			return nil, fmt.Errorf("dag batcher %q: estimate card %d: %w", b.name, card.Number, err)
		}
		loads[i] = load
	}
	graph := buildCardGraph(plan, cards)
	footprints := make([]map[string]bool, len(cards))
	for i, card := range cards {
		footprints[i] = cardFootprint(plan, card, sizes)
	}

	batchOf := make([]int, len(cards))
	for i := range batchOf {
		batchOf[i] = unplaced
	}
	var batches []Batch
	for placed := 0; placed < len(cards); {
		position := before + len(batches) + 1
		members := []int{b.openingCard(graph, batchOf)}
		batchOf[members[0]] = len(batches)
		footprint := map[string]bool{}
		for key := range footprints[members[0]] {
			footprint[key] = true
		}
		tooLarge := make([]bool, len(cards))

		for len(members) < b.params.MaxCards {
			next := bestCandidate(graph, batchOf, tooLarge, members, footprints, footprint)
			if next == unplaced {
				break
			}
			if b.peakOf(loads, append(members[:len(members):len(members)], next), position) > b.params.Budget {
				tooLarge[next] = true
				continue
			}
			members = append(members, next)
			batchOf[next] = len(batches)
			for key := range footprints[next] {
				footprint[key] = true
			}
		}

		sort.Ints(members)
		batchCards := make([]planparser.Card, len(members))
		batchLoads := make([]cardLoad, len(members))
		for i, member := range members {
			batchCards[i] = cards[member]
			batchLoads[i] = loads[member]
		}
		breakdown := breakdownOf(batchCards, batchLoads, w, position)
		batches = append(batches, Batch{
			Cards:     batchCards,
			Profile:   b.name,
			Estimate:  b.peakOf(loads, members, position),
			Breakdown: &breakdown,
		})
		placed += len(members)
	}
	return batches, nil
}

// peakOf returns the estimated peak context of the cards at the given indexes, as one batch at position.
func (b dagBatcher) peakOf(loads []cardLoad, members []int, position int) float64 {
	var peak peakAccumulator
	peak.start(b.params.Weights, position)
	for _, member := range members {
		peak.add(loads[member], b.params.Weights)
	}
	return peak.value
}

// openingCard returns the lowest-index card no batch holds whose dependencies all sit in earlier batches.
// One always exists while a card is unplaced, since every edge runs from a lower index to a higher one.
func (b dagBatcher) openingCard(graph cardGraph, batchOf []int) int {
	for card := range batchOf {
		if batchOf[card] == unplaced && graph.dependenciesPlaced(card, batchOf) {
			return card
		}
	}
	panic("dag batcher: no unplaced card has all its dependencies placed")
}

// bestCandidate returns the unplaced card with the highest affinity to footprint that may join the batch of members.
// It takes the lowest index on a tie, and returns unplaced when no card may join.
// A card may join when all its dependencies are placed and it is not kept apart from any member.
// A card marked tooLarge is skipped.
func bestCandidate(graph cardGraph, batchOf []int, tooLarge []bool, members []int, footprints []map[string]bool, footprint map[string]bool) int {
	best, bestAffinity := unplaced, -1
	for card := range batchOf {
		if batchOf[card] != unplaced || tooLarge[card] || !graph.dependenciesPlaced(card, batchOf) || graph.keptApart(card, members) {
			continue
		}
		affinity := 0
		for key := range footprints[card] {
			if footprint[key] {
				affinity++
			}
		}
		if affinity > bestAffinity {
			best, bestAffinity = card, affinity
		}
	}
	return best
}

// cardFootprint returns the files card's targets and Uses name and the directories of its targets, one key each.
func cardFootprint(plan *planparser.Plan, card planparser.Card, sizes SizeSource) map[string]bool {
	footprint := map[string]bool{}
	for _, ref := range slices.Concat(cardTargets(card), card.Targets, card.Uses) {
		if file, ok := planparser.RefFile(plan, ref); ok {
			footprint["file:"+file] = true
		}
	}
	for _, targetDir := range planparser.CardTargetDirs(plan, card, sizes.IsFile) {
		footprint["dir:"+targetDir.Dir] = true
	}
	return footprint
}

// cardGraph is the dependency graph over a plan-ordered card list, indexed by position in that list.
type cardGraph struct {
	// dependencies[j] lists the lower indexes j depends on.
	dependencies [][]int

	// apart[i][j] is set, symmetrically, when cards i and j must not share a batch.
	apart [][]bool
}

// buildCardGraph derives the dependency edges and the pairs that cannot share a batch.
func buildCardGraph(plan *planparser.Plan, cards []planparser.Card) cardGraph {
	graph := cardGraph{dependencies: make([][]int, len(cards)), apart: make([][]bool, len(cards))}
	unparsed := make([]bool, len(cards))
	for i, card := range cards {
		graph.apart[i] = make([]bool, len(cards))
		unparsed[i] = namesUnparsedGlyph(plan, card)
	}
	for i, earlier := range cards {
		targets := cardTargets(earlier)
		resigned := resignTargets(plan, earlier)
		renamed := renamedRefs(earlier)
		for j := i + 1; j < len(cards); j++ {
			conflict := conflictsWithEarlier(plan, cards[j], targets, resigned, renamed)
			// A plan may have an earlier card still reference what a later one removes,
			// and that holds only when plan order runs that earlier card first.
			if conflict || removesOrRenames(cards[j]) || unparsed[i] || unparsed[j] ||
				planparser.DeclaresDependency(cards[j], earlier) || sharesDependencyRef(plan, earlier, cards[j]) {
				graph.dependencies[j] = append(graph.dependencies[j], i)
			}
			if conflict {
				graph.apart[i][j], graph.apart[j][i] = true, true
			}
		}
	}
	return graph
}

// dependenciesPlaced reports whether every card card depends on is in some batch.
func (g cardGraph) dependenciesPlaced(card int, batchOf []int) bool {
	for _, dependency := range g.dependencies[card] {
		if batchOf[dependency] == unplaced {
			return false
		}
	}
	return true
}

// keptApart reports whether card must not share a batch with any of members.
func (g cardGraph) keptApart(card int, members []int) bool {
	for _, member := range members {
		if g.apart[card][member] {
			return true
		}
	}
	return false
}

// removesOrRenames reports whether card holds a Delete or Rename group.
func removesOrRenames(card planparser.Card) bool {
	return slices.ContainsFunc(card.TargetGroups, func(group planparser.TargetGroup) bool {
		return group.Type == planparser.CardTypeDelete || group.Type == planparser.CardTypeRename
	})
}

// namesUnparsedGlyph reports whether card's Targets or Uses hold a glyph no language of the plan can parse.
func namesUnparsedGlyph(plan *planparser.Plan, card planparser.Card) bool {
	return slices.ContainsFunc(slices.Concat(card.Targets, card.Uses), func(ref string) bool {
		return planparser.UnparsedGlyph(plan, strings.TrimSpace(ref))
	})
}

// sharesDependencyRef reports whether the refs the two cards share make later depend on earlier.
// It holds when later uses a target of earlier, when earlier uses a target of later, or when both target one ref.
// In each case the two cards, and the way each names the ref, must also make a dependency.
// Refs that name overlapping code are shared, and an empty ref is ignored.
func sharesDependencyRef(plan *planparser.Plan, earlier, later planparser.Card) bool {
	earlierTargets, laterTargets := trimmedRefs(earlier.Targets), trimmedRefs(later.Targets)
	for _, use := range trimmedRefs(later.Uses) {
		for _, target := range earlierTargets {
			if refsOverlap(plan, target, use) && planparser.DependencyEdge(earlier, planparser.CardRefKind(earlier, target), later, planparser.RefUse) {
				return true
			}
		}
	}
	for _, use := range trimmedRefs(earlier.Uses) {
		for _, target := range laterTargets {
			if refsOverlap(plan, target, use) && planparser.DependencyEdge(later, planparser.CardRefKind(later, target), earlier, planparser.RefUse) {
				return true
			}
		}
	}
	for _, first := range earlierTargets {
		for _, second := range laterTargets {
			if refsOverlap(plan, first, second) &&
				planparser.DependencyEdge(earlier, planparser.CardRefKind(earlier, first), later, planparser.CardRefKind(later, second)) {
				return true
			}
		}
	}
	return false
}

// refsOverlap reports whether two trimmed refs name overlapping code.
// They do when they are equal;
// when both are members of one unit and one's chain is a prefix of the other's, as in `pkg#T` and `pkg#T.M`;
// or when one is a path or self glyph and the other a member it may hold.
// A file may hold a member of its own package, since a member glyph names no file.
func refsOverlap(plan *planparser.Plan, a, b string) bool {
	if a == b {
		return true
	}
	memberA, aIsMember := parseMemberRef(plan, a)
	memberB, bIsMember := parseMemberRef(plan, b)
	switch {
	case aIsMember && bIsMember:
		chainA := append(slices.Clone(memberA.Owner), memberA.Name)
		chainB := append(slices.Clone(memberB.Owner), memberB.Name)
		shared := min(len(chainA), len(chainB))
		return memberA.Unit == memberB.Unit && slices.Equal(chainA[:shared], chainB[:shared])
	case aIsMember:
		return planparser.RefCovers(plan, b, a)
	case bIsMember:
		return planparser.RefCovers(plan, a, b)
	}
	return false
}

// UnmetDependency returns the first card of batch that depends on a card of pending, and that card.
// found is false when batch may run before every card of pending.
func UnmetDependency(plan *planparser.Plan, batch, pending []planparser.Card) (dependant, dependency planparser.Card, found bool) {
	cards := slices.Concat(batch, pending)
	sort.Slice(cards, func(i, j int) bool { return cards[i].Number < cards[j].Number })
	inBatch := func(number int) bool {
		return slices.ContainsFunc(batch, func(c planparser.Card) bool { return c.Number == number })
	}
	graph := buildCardGraph(plan, cards)
	for i, card := range cards {
		if !inBatch(card.Number) {
			continue
		}
		for _, d := range graph.dependencies[i] {
			if !inBatch(cards[d].Number) {
				return card, cards[d], true
			}
		}
	}
	return planparser.Card{}, planparser.Card{}, false
}

// parseMemberRef parses ref, or the body of a `plan:` handle, and reports whether it is a member glyph.
func parseMemberRef(plan *planparser.Plan, ref string) (glyph.Glyph, bool) {
	if body, isHandle := planparser.HandleBody(ref); isHandle {
		ref = body
	}
	parsed, err := planparser.ParseRef(plan, ref)
	return parsed, err == nil && !parsed.IsSelf()
}

// trimmedRefs returns refs with surrounding whitespace removed and empty entries dropped.
func trimmedRefs(refs []string) []string {
	var trimmed []string
	for _, ref := range refs {
		if ref = strings.TrimSpace(ref); ref != "" {
			trimmed = append(trimmed, ref)
		}
	}
	return trimmed
}
