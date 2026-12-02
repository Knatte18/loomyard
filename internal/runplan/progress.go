// progress.go reads how far a run has come through its batches: one entry per batch, with its cards, phase and times.

package runplan

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/planparser"
)

// BatchProgress is how far one batch of a run has come.
type BatchProgress struct {
	// Number is the batch's number, its first card's.
	Number int
	// Cards is the batch's NN-<slug> card ids, in card order: the begun set once the batch has a record.
	Cards []string
	// Begun reports whether the batch has a record.
	Begun bool
	// Terminal reports whether the batch's record is terminal.
	Terminal bool
	// Status is the record's status: empty while an attempt runs, DigestStatusWaiting while it waits on the parent,
	// and the terminal status once Terminal is set.
	Status string
	// BegunAt is when the batch's first attempt started; zero when the batch is not begun or the time does not read.
	BegunAt time.Time
	// EndedAt is when the batch reached its terminal status; zero when it is not terminal or the time does not read.
	EndedAt time.Time
}

// Progress returns one entry per batch of st, in execution order.
// The recorded partition's batches come first.
// Each batch record the partition does not hold follows, by number.
// A nil state has none.
func Progress(st *State) []BatchProgress {
	if st == nil {
		return nil
	}

	var progress []BatchProgress
	seen := map[int]bool{}
	for _, pb := range st.Partition {
		if len(pb.Cards) == 0 {
			continue
		}
		number := cardIDNumber(pb.Cards[0])
		seen[number] = true
		progress = append(progress, batchProgress(number, pb.Cards, st.Batches[number]))
	}

	var unpartitioned []int
	for number, bs := range st.Batches {
		if bs != nil && !seen[number] {
			unpartitioned = append(unpartitioned, number)
		}
	}
	slices.Sort(unpartitioned)
	for _, number := range unpartitioned {
		progress = append(progress, batchProgress(number, nil, st.Batches[number]))
	}
	return progress
}

// batchProgress builds the progress of the batch numbered number from its partition cards and its record.
// The record is nil while the batch is not begun.
// A record's own cards win over the partition's,
// and a record holding none names the single card of its number and slug.
func batchProgress(number int, cards []string, bs *BatchState) BatchProgress {
	progress := BatchProgress{Number: number, Cards: cards}
	if bs == nil {
		return progress
	}
	progress.Begun = true
	progress.Terminal = bs.Terminal
	progress.Status = bs.Status
	switch {
	case len(bs.Cards) > 0:
		progress.Cards = bs.Cards
	case len(cards) == 0:
		progress.Cards = []string{CardID(planparser.Card{Number: number, Slug: bs.Slug})}
	}
	begun := bs.BegunAt
	if begun == "" {
		begun = bs.SpawnedAt
	}
	progress.BegunAt = parseStamp(begun)
	if bs.Terminal {
		progress.EndedAt = parseStamp(bs.EndedAt)
	}
	return progress
}

// parseStamp parses an RFC 3339 stamp, and returns the zero time for an empty or malformed one.
func parseStamp(stamp string) time.Time {
	parsed, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return time.Time{}
	}
	return parsed
}
