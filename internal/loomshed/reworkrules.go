// reworkrules.go decides which committed rework round is the live plan generation's.

package loomshed

// liveRound returns the record of the highest-numbered round whose first card is the plan's, and whether one exists.
// A firstCard below 1 reads as 1.
func liveRound(rounds []committedRound, firstCard int) (roundRecord, bool) {
	first := max(firstCard, 1)
	live, found := 0, false
	var rec roundRecord
	for _, r := range rounds {
		if r.record.FirstCard == first && r.number > live {
			live, rec, found = r.number, r.record, true
		}
	}
	return rec, found
}
