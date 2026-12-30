// cardorder.go holds the checks and reads of the order a plan's cards run in:
// a Uses entry a later card targets, the **After:** entries that declare a dependency, and the cards an Intent names.

package planparser

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// checkUsesLaterTarget implements uses-later-target:
// a card's Uses: entry that a card with a higher number lists among its targets.
// A plan runs in card-number order, so such an entry is read before the card that produces it.
// Entries match by exact string equality after trimming whitespace;
// an entry that trims to empty is ignored.
func checkUsesLaterTarget(plan *Plan) []ValidationError {
	var findings []ValidationError

	for _, consumer := range plan.Cards {
		for _, producer := range plan.Cards {
			if producer.Number <= consumer.Number {
				continue
			}

			targets := make(map[string]bool, len(producer.Targets))
			for _, t := range producer.Targets {
				targets[strings.TrimSpace(t)] = true
			}

			seen := make(map[string]bool)
			for _, u := range consumer.Uses {
				entry := strings.TrimSpace(u)
				if entry == "" || !targets[entry] || seen[entry] {
					continue
				}
				seen[entry] = true
				findings = append(findings, ValidationError{
					Check: "uses-later-target",
					Card:  cardID(consumer),
					Detail: fmt.Sprintf(
						"card %d Uses %q, which card %d targets; a plan runs in card-number order, so move that work or reorder the cards so card %d's change comes before card %d",
						consumer.Number, entry, producer.Number, producer.Number, consumer.Number,
					),
				})
			}
		}
	}

	return findings
}

// checkAfterEntries implements after-card-unknown and after-card-not-earlier over every card's **After:** entries.
// An entry must spell the id, `N-<slug>`, of a card of the plan that comes before the card holding it.
func checkAfterEntries(plan *Plan) []ValidationError {
	numberOf := make(map[string]int, len(plan.Cards))
	for _, c := range plan.Cards {
		numberOf[c.ID()] = c.Number
	}

	var findings []ValidationError
	for _, c := range plan.Cards {
		for _, raw := range c.After {
			entry := strings.TrimSpace(raw)
			number, known := numberOf[entry]
			switch {
			case !known:
				findings = append(findings, ValidationError{
					Check:  "after-card-unknown",
					Card:   cardID(c),
					Ref:    entry,
					Detail: fmt.Sprintf("card %d's After: entry %q names no card of the Card Index; way forward: spell the card's id as the Card Index gives it, `<number>-<slug>`, or drop the entry when that card was removed", c.Number, entry),
				})
			case number >= c.Number:
				findings = append(findings, ValidationError{
					Check:  "after-card-not-earlier",
					Card:   cardID(c),
					Ref:    entry,
					Detail: fmt.Sprintf("card %d's After: entry %q names a card that does not come before it, and a plan runs in card-number order; way forward: move the work card %d needs into a card before it, or drop the entry", c.Number, entry, c.Number),
				})
			}
		}
	}
	return findings
}

// DeclaresDependency reports whether later's **After:** field names earlier by its card id.
// A declared dependency keeps such a pair in plan order even when no ref of the two cards shows it.
func DeclaresDependency(later, earlier Card) bool {
	id := earlier.ID()
	return slices.ContainsFunc(later.After, func(entry string) bool {
		return strings.TrimSpace(entry) == id
	})
}

// UndeclaredDependencies returns the cards before card that its Intent names and its **After:** field lacks.
// They come in card order.
// The Intent names a card by its id, `N-<slug>`, or by a bare reference such as `card 3` or `cards 1, 2 to 4`.
// An earlier card the Intent names is read as one whose result card relies on.
// A bare reference glued to a preceding hyphen, as in `insert-card 3`, names no card.
// A line in a fenced code block that is closed names no card.
func UndeclaredDependencies(plan *Plan, card Card) []Card {
	slugs := make(map[int]string, len(plan.Cards))
	for _, c := range plan.Cards {
		slugs[c.Number] = c.Slug
	}
	lines := strings.Split(card.Intent, "\n")
	blanked := codefence.Lines(lines)
	// The Intent's lines are trimmed, so one may open a fence that the card does not; that fence must hide nothing.
	if open := codefence.Unclosed(lines); open >= 0 {
		blanked = blanked[:open]
	}
	for i, fenced := range blanked {
		if fenced {
			// No reference runs across a full stop, so none wraps across the block.
			lines[i] = "."
		}
	}
	spans := mentionedCardSpans(strings.Join(lines, "\n"), func(number int) (string, bool) {
		slug, ok := slugs[number]
		return slug, ok
	})

	var undeclared []Card
	for _, c := range plan.Cards {
		named := slices.ContainsFunc(spans, func(span cardSpan) bool { return span.first <= c.Number && c.Number <= span.last })
		if c.Number < card.Number && named && !DeclaresDependency(card, c) {
			undeclared = append(undeclared, c)
		}
	}
	return undeclared
}

// cardSpan is the inclusive run of card numbers one reference names: one card, or every card of a range.
type cardSpan struct {
	first, last int
}

// mentionedCardSpans returns the card numbers text names:
// each card id slugOf knows, and each number or range of a bare card reference.
// A reference may wrap across lines, as in `cards 1 and` followed by `3`.
// A range word after the singular `card` opens no range: what follows it may be a count.
func mentionedCardSpans(text string, slugOf func(number int) (string, bool)) []cardSpan {
	var spans []cardSpan
	for _, tok := range cardIDTokens(text, slugOf) {
		spans = append(spans, cardSpan{first: tok.number, last: tok.number})
	}
	masked := maskCardIDs(text, slugOf)
	for _, match := range cardMentionSpans(masked) {
		ref := masked[match[0]:match[1]]
		if at := singularWordRangeStart(ref); at >= 0 {
			ref = ref[:at]
		}
		previous, inRange := 0, false
		for _, tok := range mentionNumberRe().FindAllString(ref, -1) {
			number, err := strconv.Atoi(tok)
			if err != nil {
				inRange = true
				continue
			}
			first := number
			if inRange {
				first = previous + 1
			}
			spans = append(spans, cardSpan{first: first, last: number})
			previous, inRange = number, false
		}
	}
	return spans
}
