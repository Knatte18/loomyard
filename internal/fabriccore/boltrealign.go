// boltrealign.go holds the verdict on a board branch whose origin tip does not descend from the tip it last held.
// That happens once origin's board history was squashed.
// It also gathers the facts that verdict reads.

package fabriccore

import (
	"slices"
	"time"
)

// RealignKind is what the realign verdict does with the board branch.
type RealignKind string

const (
	// RealignKeep leaves the board branch to the replay it takes when no squash is involved.
	RealignKeep RealignKind = ""
	// RealignMove moves the board branch, which holds nothing past its last-held tip, onto origin's tip.
	RealignMove RealignKind = "move"
	// RealignReplay replays the board branch's commits past its last-held tip onto origin's tip, from that tip.
	RealignReplay RealignKind = "replay"
)

// RealignFacts is what the realign verdict reads of the board branch.
type RealignFacts struct {
	// Head is the local branch's tip, and OriginTip origin's tip of it.
	Head      string
	OriginTip string
	// Values are every value of the branch's remote-tracking reflog, newest first.
	Values []string
	// LastHeld is the newest of Values that Head descends from or equals, empty when there is none.
	LastHeld string
	// OriginDescends reports that OriginTip descends from or equals LastHeld.
	OriginDescends bool

	// The fields below are read only when LastHeld is set and OriginDescends is false.

	// LastHeldDay is LastHeld's effective day on the first-parent chain that ends at it, as yyyy-mm-dd.
	// It is read only when Head equals LastHeld.
	LastHeldDay string
	// Twin reports that origin's first-parent chain holds a twin of LastHeld:
	// a commit with its tree, message, author and dates, whatever its SHA and parents.
	// TwinCommit is that twin's SHA, once Twin is set.
	Twin       bool
	TwinCommit string
	// Folded reports that origin's first-parent chain has folded LastHeldDay.
	// It is read only when Head equals LastHeld.
	Folded bool
	// Local are the commits Head holds past LastHeld.
	Local []string
}

// RealignReads are the reads of the board's repository that gathering the realign facts goes through.
type RealignReads struct {
	// Ancestors returns every commit reachable from head, head included, as a set.
	Ancestors func(head string) (map[string]bool, error)
	// IsAncestor reports whether its first commit is an ancestor of, or equal to, its second.
	IsAncestor func(commit, of string) (bool, error)
	// Chain returns the first-parent chain that ends at tip, the root first.
	Chain func(tip string) ([]ChainCommit, error)
	// CommitsNotIn lists the commits reachable from its first commit and not from its second.
	CommitsNotIn func(tip, base string) ([]string, error)
}

// GatherRealignFacts reads through reads what the realign verdict on the board branch at head needs against originTip.
// values are every value of the branch's remote-tracking reflog, newest first.
// The last-held tip is the newest value head descends from or equals, found in one read of every commit head holds.
// Once originTip does not descend from that tip, the commits head holds past the tip are read.
// So is whether origin's chain holds the tip's twin.
// A head at the tip also has the tip's effective day on its own chain read as of now.
// Whether origin's chain has folded that day is read too.
// That head reads both whole chains, every message included, on each call while the verdict keeps the diverged path.
// The first error a read returns ends the gathering and is returned unchanged.
func GatherRealignFacts(head, originTip string, values []string, reads RealignReads, now time.Time) (RealignFacts, error) {
	facts := RealignFacts{Head: head, OriginTip: originTip, Values: values}
	held, err := reads.Ancestors(head)
	if err != nil {
		return RealignFacts{}, err
	}
	for _, value := range values {
		if held[value] {
			facts.LastHeld = value
			break
		}
	}
	if facts.LastHeld == "" {
		return facts, nil
	}
	descends, err := reads.IsAncestor(facts.LastHeld, originTip)
	if err != nil {
		return RealignFacts{}, err
	}
	if facts.OriginDescends = descends; descends {
		return facts, nil
	}

	heldChain, err := reads.Chain(facts.LastHeld)
	if err != nil {
		return RealignFacts{}, err
	}
	originChain, err := reads.Chain(originTip)
	if err != nil {
		return RealignFacts{}, err
	}
	lastHeld := heldChain[len(heldChain)-1]
	twin := slices.IndexFunc(originChain, func(commit ChainCommit) bool { return twins(commit, lastHeld) })
	if facts.Twin = twin >= 0; facts.Twin {
		facts.TwinCommit = originChain[twin].SHA
	}
	if head == facts.LastHeld {
		facts.LastHeldDay = EffectiveDays(heldChain, now)[len(heldChain)-1]
		facts.Folded = ChainFoldsDay(originChain, EffectiveDays(originChain, now), facts.LastHeldDay)
	}
	if facts.Local, err = reads.CommitsNotIn(head, facts.LastHeld); err != nil {
		return RealignFacts{}, err
	}
	return facts, nil
}

// twins reports whether two commits hold the same tree, message, author and dates, whatever their SHAs and parents.
func twins(a, b ChainCommit) bool {
	return a.Tree == b.Tree && a.Message == b.Message && a.AuthorName == b.AuthorName && a.AuthorEmail == b.AuthorEmail &&
		a.Authored.Equal(b.Authored) && a.Committed.Equal(b.Committed)
}

// RealignVerdict says what to do with a board branch whose origin tip may not descend from the tip it last held.
// An origin tip that descends from the last-held tip keeps the ordinary replay.
// So does a head that descends from no reflog value.
// A head at the last-held tip moves onto origin's tip when origin's chain holds the tip's twin or has folded its day.
// A head past it has its own commits replayed from it onto origin's tip when origin's chain holds the tip's twin.
// Every other case keeps the ordinary replay, so the verdict drops no local commit:
// a rollback to an older squash holds no twin of a newer tip and has not folded its day,
// and a head past a tip whose day origin folded has no twin to replay onto.
func RealignVerdict(facts RealignFacts) RealignKind {
	switch {
	case facts.LastHeld == "" || facts.OriginDescends:
		return RealignKeep
	case facts.Head == facts.LastHeld && (facts.Twin || facts.Folded):
		return RealignMove
	case facts.Head != facts.LastHeld && facts.Twin:
		return RealignReplay
	}
	return RealignKeep
}

// RealignBase returns the commit a realign of the board branch counts and replays its own commits from:
// the last-held tip when the verdict moves or replays the branch, and empty when it keeps the ordinary replay.
func RealignBase(facts RealignFacts) string {
	if RealignVerdict(facts) == RealignKeep {
		return ""
	}
	return facts.LastHeld
}
