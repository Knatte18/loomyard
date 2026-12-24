package planparser

import "fmt"

// CheckFirstCard reports one rework-first-card finding when plan's first_card differs from told,
// the number the rework round's cards start at.
// An absent first_card reads as 1, so it matches a told 1.
// Neither format validation nor full validation includes this check.
func CheckFirstCard(plan *Plan, told int) []ValidationError {
	if plan.FirstCard == told {
		return nil
	}
	return []ValidationError{{
		Check:  "rework-first-card",
		Detail: fmt.Sprintf("first_card is %d, but the rework round's first card number is %d; set first_card: %d in the overview", plan.FirstCard, told, told),
	}}
}
