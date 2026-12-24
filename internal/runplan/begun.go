// begun.go reads which cards of a plan a run's batch records hold as begun or done.

package runplan

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// DoneCards returns the cards of plan, in plan order, that belong to a batch st records terminal with status done.
// A batch record's card ids name its cards, and a record with no card ids names the single card NN-<Slug>.
// A recorded id the plan lacks is skipped, so a card renamed since its batch ran counts as not done.
// A nil state returns nil.
//
// A done card's work is already in the tree, so it is history, not a target.
func DoneCards(plan *planparser.Plan, st *State) []planparser.Card {
	done := doneCardIDs(st)
	var cards []planparser.Card
	for _, c := range plan.Cards {
		if done[CardID(c)] {
			cards = append(cards, c)
		}
	}
	return cards
}

// FrozenPlanFiles returns, sorted, the names of the plan files st freezes, so a plan edit can leave them as they are.
// The card file of each card in a batch recorded terminal with status done is frozen.
// The overview is frozen outside its Card Index once st holds a batch record.
// A nil state, or one with no batch record, freezes nothing.
func FrozenPlanFiles(st *State) []string {
	if st == nil || len(st.Batches) == 0 {
		return nil
	}
	files := []string{PlanOverviewFile}
	for id := range doneCardIDs(st) {
		files = append(files, id+".md")
	}
	sort.Strings(files)
	return files
}

// doneCardIDs returns the NN-<slug> ids of the cards st's batch records hold terminal with status done.
func doneCardIDs(st *State) map[string]bool {
	if st == nil {
		return nil
	}

	done := make(map[string]bool)
	for number, bs := range st.Batches {
		if bs == nil || !bs.Terminal || bs.Status != DigestStatusDone {
			continue
		}
		ids := bs.Cards
		if len(ids) == 0 {
			ids = []string{fmt.Sprintf("%02d-%s", number, bs.Slug)}
		}
		for _, id := range ids {
			done[id] = true
		}
	}
	return done
}

// LastBegunCard returns the highest card number among the cards of every batch record st holds, terminal or not.
// It returns 0 when there is none, including for a nil state.
// A record's cards are its own card ids.
// A record written before those ids existed names the single card numbered by its key.
// It bounds the begun set, whose cards are frozen.
func LastBegunCard(st *State) int {
	if st == nil {
		return 0
	}

	last := 0
	for number, bs := range st.Batches {
		if bs == nil {
			continue
		}
		if len(bs.Cards) == 0 {
			last = max(last, number)
			continue
		}
		for _, id := range bs.Cards {
			last = max(last, cardIDNumber(id))
		}
	}
	return last
}

// EditedDoneCards returns, sorted, the NN-slug ids of edited cards whose batch is terminal and done.
// A card is edited when its file no longer hashes to the CardHashes entry recorded at begin.
// An overlaid plan is judged by its proposed bytes.
// A nil state contributes nothing.
// So does a record without CardHashes, a batch not terminal done, or a recorded id the plan lacks.
func EditedDoneCards(plan *planparser.Plan, st *State) ([]string, error) {
	if st == nil {
		return nil, nil
	}

	cardsByID := make(map[string]planparser.Card, len(plan.Cards))
	for _, c := range plan.Cards {
		cardsByID[CardID(c)] = c
	}

	var edited []string
	for _, bs := range st.Batches {
		if bs == nil || !bs.Terminal || bs.Status != DigestStatusDone {
			continue
		}
		var recorded []planparser.Card
		for id := range bs.CardHashes {
			if c, ok := cardsByID[id]; ok {
				recorded = append(recorded, c)
			}
		}
		now, err := CardHashesFrom(batcher.Batch{Cards: recorded}, plan.ReadFile)
		if err != nil {
			return nil, err
		}
		for id, hash := range now {
			if hash != bs.CardHashes[id] {
				edited = append(edited, id)
			}
		}
	}
	sort.Strings(edited)
	return edited, nil
}

// cardIDNumber returns the number of a NN-<slug> card id, or 0 when the id has none.
func cardIDNumber(id string) int {
	num, _, _ := strings.Cut(id, "-")
	n, _ := strconv.Atoi(num)
	return n
}
