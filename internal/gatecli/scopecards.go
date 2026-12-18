// scopecards.go reads the plan's cards that a `lym gate test --card` call names.
// It resolves the card ids to cards and the cards to the Go packages they touch per module.

package gatecli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// cardPackages returns the Go packages of the named cards per module, read from the plan at the worktree's anchor.
func cardPackages(location *lymcwd.Location, root string, ids []string) ([]planparser.ModulePackages, error) {
	plan, cards, err := readCards(location, ids)
	if err != nil {
		return nil, err
	}
	return planparser.CardPackages(plan, cards, root), nil
}

// readCards reads the plan at the worktree's anchor and returns it with the named cards, in the order of ids.
// An id is a card's number, or its number and slug as `N-slug`, with leading zeros ignored.
// An unknown id is refused naming the plan's ids,
// and a worktree with no plan is refused naming --all and explicit targets.
func readCards(location *lymcwd.Location, ids []string) (*planparser.Plan, []planparser.Card, error) {
	planDir := planparser.PlanDir(location.AnchorPath())
	if _, err := os.Stat(planparser.PlanOverview(location.AnchorPath())); errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("gate test: --card needs the plan at %s, which this worktree does not hold; way forward: run the call from the task worktree that holds the plan, or use --all or explicit targets, then re-run the same command", planDir)
	}
	plan, err := planparser.ParsePlan(planDir)
	if err != nil {
		return nil, nil, fmt.Errorf("gate test: cannot read the plan at %s: %w; way forward: fix the plan, or use --all or explicit targets, then re-run the same command", planDir, err)
	}
	var cards []planparser.Card
	for _, id := range ids {
		index := slices.IndexFunc(plan.Cards, func(card planparser.Card) bool { return cardMatches(card, id) })
		if index < 0 {
			known := make([]string, len(plan.Cards))
			for i, card := range plan.Cards {
				known[i] = card.ID()
			}
			return nil, nil, errors.New(gatecore.UnknownCardRefusal(id, known))
		}
		cards = append(cards, plan.Cards[index])
	}
	return plan, cards, nil
}

// cardMatches reports whether id names card: its number alone, or its number and slug as `N-slug`, leading zeros ignored.
func cardMatches(card planparser.Card, id string) bool {
	return gatecore.CardMatches(card.Number, card.Slug, id)
}
