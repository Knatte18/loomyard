// junctions.go holds the rules of what each warp junction needs when it is wired and when it is removed.

package fabriccore

import (
	"fmt"
	"path/filepath"
)

// JunctionFacts is one junction and what was read of it.
type JunctionFacts struct {
	Name, Link, Target string
	// LinkPresent reports whether anything stands at Link.
	LinkPresent bool
	// IsLink reports whether what stands at Link is a link.
	IsLink bool
	// TargetResolves reports whether Target resolves, and ResolvedTarget is where to.
	TargetResolves bool
	ResolvedTarget string
	// ResolvedLink is where the link at Link resolves to, empty when it does not resolve.
	ResolvedLink string
	// DotLym reports whether Name is `.lym`, whose real directory wiring may take over.
	DotLym bool
}

// JunctionStep is what a junction needs.
type JunctionStep string

// The steps of a junction.
const (
	// JunctionKeep leaves the junction as it is.
	JunctionKeep JunctionStep = "keep"
	// JunctionCreate links an absent junction.
	JunctionCreate JunctionStep = "create"
	// JunctionRepoint replaces a dangling or wrong link.
	JunctionRepoint JunctionStep = "repoint"
	// JunctionAdopt moves a real directory's content into the target and links it.
	JunctionAdopt JunctionStep = "adopt"
	// JunctionRemove unlinks the junction.
	JunctionRemove JunctionStep = "remove"
)

// JudgeJunction says what wiring one junction needs, for a target that was already materialised.
// A non-empty stop is the whole message of a junction that cannot be wired, and the step is then empty.
func JudgeJunction(facts JunctionFacts) (step JunctionStep, stop string) {
	switch {
	case !facts.LinkPresent:
		return JunctionCreate, ""
	case !facts.TargetResolves:
		return "", unresolvedJunctionTarget(facts.Target)
	case facts.IsLink && facts.ResolvedLink == facts.ResolvedTarget:
		return JunctionKeep, ""
	case facts.IsLink:
		return JunctionRepoint, ""
	case facts.DotLym:
		// `.lym` holds only lym's own machine-local scratch, so no user content is at stake.
		return JunctionAdopt, ""
	}
	// A real directory that predates the pair may hold user content, which fabric never deletes.
	name := filepath.Base(facts.Link)
	return "", fmt.Sprintf(
		"warp repo already contains a real %s at %s; it predates weft — move its content into the paired weft worktree's own %s, or remove this directory, then re-run `lym fabric reconcile` to create the junction",
		name, facts.Link, name,
	)
}

// JudgeJunctionRemoval says what removing one junction needs.
// An absent junction is kept as it is.
// A non-empty stop is the whole message of a junction in a state no unwire may remove, and the step is then empty.
func JudgeJunctionRemoval(facts JunctionFacts) (step JunctionStep, stop string) {
	switch {
	case !facts.LinkPresent:
		return JunctionKeep, ""
	case !facts.TargetResolves:
		return "", unresolvedJunctionTarget(facts.Target)
	case !facts.IsLink:
		// Removing anything that is not a junction could delete user content.
		return "", fmt.Sprintf(
			"warp repo already contains a real %s at %s; it is not a junction — refusing to remove it",
			filepath.Base(facts.Link), facts.Link,
		)
	case facts.ResolvedLink != facts.ResolvedTarget:
		return "", fmt.Sprintf(
			"warp junction %s points to unexpected target %s (want %s); refusing to remove it",
			facts.Link, facts.ResolvedLink, facts.ResolvedTarget,
		)
	}
	return JunctionRemove, ""
}

// unresolvedJunctionTarget returns the stop message of a junction whose target does not resolve.
func unresolvedJunctionTarget(target string) string {
	return fmt.Sprintf("weft directory does not exist at %s; cannot validate junction target", target)
}
