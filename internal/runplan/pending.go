// pending.go partitions the cards a run has not yet built, and records that partition beside the batches already done.

package runplan

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// PendingPartition partitions the cards of plan that no terminal done batch record of st holds.
// A card is held by slug: each record's card ids are matched on the slug after their number,
// so a card renumbered since its batch ran still counts as done.
// It returns the done batches as st.Partition records them, in order,
// and the fresh batches b forms over the remaining cards.
// b is told that the done batches run ahead of the remaining cards.
// A plan with no remaining card returns no fresh batch.
func PendingPartition(plan *planparser.Plan, st *State, b batcher.Batcher, sizes batcher.SizeSource) ([]PartitionBatch, []batcher.Batch, error) {
	done, remaining := splitDoneCards(plan, st)
	if len(remaining) == 0 {
		return done, nil, nil
	}

	fresh, err := b.Batch(plan, remaining, sizes, len(done), batcher.StartBase{})
	if err != nil {
		return nil, nil, fmt.Errorf("runplan: batch the remaining cards of plan %s: %w", plan.Dir, err)
	}
	return done, fresh, nil
}

// PendingPartitionKeepingBegun partitions the cards not yet done while a begun batch stays as it was begun.
// The batch of the card ids begun is the first fresh batch, with the profile and estimate st.Partition records for it.
// b groups only the cards outside it, and is told that the done batches and the begun one run ahead of them.
// It refuses an id in begun that is not a card of plan.
// It also refuses a begun card that now depends on a card outside the batch and not done.
// Either refusal is an ErrPartitionMismatch whose text ends in wayForward.
func PendingPartitionKeepingBegun(plan *planparser.Plan, st *State, begun []string, b batcher.Batcher, sizes batcher.SizeSource, wayForward string) ([]PartitionBatch, []batcher.Batch, error) {
	done, remaining := splitDoneCards(plan, st)

	var kept batcher.Batch
	var missing []string
	for _, id := range begun {
		index := slices.IndexFunc(remaining, func(c planparser.Card) bool { return CardID(c) == id })
		if index < 0 {
			missing = append(missing, id)
			continue
		}
		kept.Cards = append(kept.Cards, remaining[index])
		remaining = slices.Delete(remaining, index, index+1)
	}
	if len(missing) > 0 {
		return nil, nil, fmt.Errorf("%w: a batch was begun over cards %s, of which %s are not cards of the plan; way forward: %s",
			ErrPartitionMismatch, strings.Join(begun, ", "), strings.Join(missing, ", "), wayForward)
	}
	if dependant, dependency, found := batcher.UnmetDependency(plan, kept.Cards, remaining); found {
		return nil, nil, fmt.Errorf("%w: a batch was begun over cards %s, but card %s now depends on card %s, which is not built; way forward: %s",
			ErrPartitionMismatch, strings.Join(begun, ", "), CardID(dependant), CardID(dependency), wayForward)
	}
	for _, pb := range st.Partition {
		if slices.Equal(pb.Cards, begun) {
			kept.Profile, kept.Estimate, kept.Breakdown = pb.Profile, pb.Estimate, pb.Breakdown
		}
	}
	if len(remaining) == 0 {
		return done, []batcher.Batch{kept}, nil
	}

	fresh, err := b.Batch(plan, remaining, sizes, len(done)+1, batcher.StartBase{})
	if err != nil {
		return nil, nil, fmt.Errorf("runplan: batch the remaining cards of plan %s: %w", plan.Dir, err)
	}
	return done, append([]batcher.Batch{kept}, fresh...), nil
}

// splitDoneCards returns the batches of st.Partition whose cards are all done, and the cards of plan that are not done.
func splitDoneCards(plan *planparser.Plan, st *State) (done []PartitionBatch, remaining []planparser.Card) {
	doneSlugs := doneCardSlugs(st)
	for _, pb := range st.Partition {
		if len(pb.Cards) > 0 && allSlugsDone(pb.Cards, doneSlugs) {
			done = append(done, pb)
		}
	}
	for _, c := range plan.Cards {
		if !doneSlugs[c.Slug] {
			remaining = append(remaining, c)
		}
	}
	return done, remaining
}

// RecordBeginPartition replaces st.Partition with the done batches as given, followed by the fresh batches.
// The fresh batches are recorded as RecordPartition records them.
func RecordBeginPartition(st *State, done []PartitionBatch, fresh []batcher.Batch) {
	RecordPartition(st, fresh)
	st.Partition = append(append([]PartitionBatch{}, done...), st.Partition...)
}

// doneCardSlugs returns the slugs of every card a terminal done batch record of st holds.
// A record written before card ids existed names the single card of its own slug.
func doneCardSlugs(st *State) map[string]bool {
	slugs := make(map[string]bool)
	for _, bs := range st.Batches {
		if bs == nil || !bs.Terminal || bs.Status != DigestStatusDone {
			continue
		}
		if len(bs.Cards) == 0 {
			slugs[bs.Slug] = true
			continue
		}
		for _, id := range bs.Cards {
			_, slug, _ := strings.Cut(id, "-")
			slugs[slug] = true
		}
	}
	return slugs
}

// allSlugsDone reports whether the slug of every card id is in done.
func allSlugsDone(ids []string, done map[string]bool) bool {
	for _, id := range ids {
		_, slug, _ := strings.Cut(id, "-")
		if !done[slug] {
			return false
		}
	}
	return true
}
