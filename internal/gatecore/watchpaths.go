// watchpaths.go decides what a task gate's call runs of each tier that sets gate.tiers.<tier>.watch_paths.

package gatecore

// WatchPathsTier is one kept tier of a call that sets gate.tiers.<tier>.watch_paths.
type WatchPathsTier struct {
	// Number is the tier number.
	Number int
	// Touched is the first changed path a pattern of the tier matches, empty when none does.
	Touched string
	// NoCarry means the call or the tier keeps nothing carried, so the tier runs every test each time.
	NoCarry bool
}

// WatchPathsFacts are the facts that decide the shares of a call's watch_paths tiers.
type WatchPathsFacts struct {
	// Gate is the call's --gate key, empty for a call without one.
	Gate string
	// KeyScope is the scope of that key.
	KeyScope string
	// HasTargets means the call names explicit targets.
	HasTargets bool
	// ChangeRead means the task's change, the diff from the merge base with the parent branch, was read.
	ChangeRead bool
	// Tiers are the kept tiers of the call that set the key.
	Tiers []WatchPathsTier
	// KeyName is the full name of the key the lines cite.
	KeyName string
}

// Narrows reports whether the call runs its watch_paths tiers by the task's change:
// it runs a --gate key of scope card, diff or own, with no explicit targets.
func (f WatchPathsFacts) Narrows() bool {
	return f.Gate != "" && !f.HasTargets && (f.KeyScope == "card" || f.KeyScope == "diff" || f.KeyScope == "own")
}

// WatchPathsShares returns the share of each watch_paths tier of a call, and the lines the call prints.
// A tier whose patterns match a changed path runs whole, and one whose patterns match none takes the empty share.
// A tier that keeps nothing carried runs whole on any change.
// A call whose change cannot be read runs every such tier whole, so no change passes untested for want of a diff.
// A call that does not narrow returns no share, and its tiers run as any other tier.
func WatchPathsShares(facts WatchPathsFacts) (map[int]TierShare, []string) {
	if !facts.Narrows() || len(facts.Tiers) == 0 {
		return nil, nil
	}
	shares := make(map[int]TierShare, len(facts.Tiers))
	lines := make([]string, 0, len(facts.Tiers))
	for _, tier := range facts.Tiers {
		runs := "gate test: --gate " + facts.Gate + " runs " + tierName(tier.Number)
		switch {
		case !facts.ChangeRead:
			shares[tier.Number] = TierShare{Whole: true}
			lines = append(lines, runs+" whole, since the task's change cannot be read to match against "+facts.KeyName)
		case tier.Touched != "":
			shares[tier.Number] = TierShare{Whole: true}
			lines = append(lines, runs+" whole, since the change touches "+tier.Touched+", which "+facts.KeyName+" matches")
		case tier.NoCarry:
			shares[tier.Number] = TierShare{Whole: true}
			lines = append(lines, runs+" whole, since the call or the tier keeps nothing carried")
		default:
			shares[tier.Number] = TierShare{}
			lines = append(lines, "gate test: --gate "+facts.Gate+" runs no test of "+tierName(tier.Number)+", since the change touches no file "+facts.KeyName+" matches")
		}
	}
	return shares, lines
}
