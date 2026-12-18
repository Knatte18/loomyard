// landrecheck.go words the failed landing re-check of a beam and names the dobby that asks a beam's landing.

package loomcore

import (
	"fmt"
	"strings"
)

// LandRecheckFacts are what the landing re-check of one beam read.
type LandRecheckFacts struct {
	// Slug names the beam.
	Slug string
	// Ready reports whether the beam's ready record flags it.
	Ready bool
	// Refused reports whether the land check refused.
	Refused bool
	// RefusalText is the refusal's text, read only when Refused.
	RefusalText string
	// WorkRemains reports whether members or pairs still work under the beam.
	WorkRemains bool
	// MachineName names this machine.
	MachineName string
	// BeamOwner is the beam's owner and BeamSubject is what `lym adopt` moves it with.
	// BeamElsewhere says another machine owns it.
	BeamOwner     string
	BeamSubject   string
	BeamElsewhere bool
	// ParentOwner is the parent's owner and ParentSubject is what `lym adopt` moves it with, `root` for the prime.
	// ParentElsewhere says another machine owns it.
	ParentOwner     string
	ParentSubject   string
	ParentElsewhere bool
}

// LandRecheckLines words the failed landing re-check as lines, empty when every check passes.
// Each way forward in a refusal is a line of its own; without a refusal, remaining work under the beam is one line.
// A beam this machine does not own names `lym adopt <BeamSubject>`.
// That subject is the beam itself, or what a root-driven beam moves with.
// A parent another machine owns names `lym adopt <ParentSubject>`.
// A beam not flagged ready names `lym beam ready <slug>`.
func LandRecheckLines(facts LandRecheckFacts) []string {
	var lines []string
	switch {
	case facts.Refused:
		lines = append(lines, RefusalWays(facts.RefusalText)...)
	case facts.WorkRemains:
		lines = append(lines, fmt.Sprintf("work remains under the beam %s; run `lym beam land %s` again once it is gone", facts.Slug, facts.Slug))
	}
	if facts.BeamElsewhere {
		lines = append(lines, fmt.Sprintf("the beam %s is owned by %s, not this machine (%s): run `lym adopt %s` to take it", facts.Slug, facts.BeamOwner, facts.MachineName, facts.BeamSubject))
	}
	if facts.ParentElsewhere {
		lines = append(lines, fmt.Sprintf("the beam's parent is owned by %s, not this machine (%s): run `lym adopt %s` to take it", facts.ParentOwner, facts.MachineName, facts.ParentSubject))
	}
	if !facts.Ready {
		lines = append(lines, fmt.Sprintf("the beam %s is not flagged ready to merge: run `lym beam ready %s` to flag it", facts.Slug, facts.Slug))
	}
	return lines
}

// RefusalWays splits the text of a refusal into the ways forward it names, one string per way.
// A text that names no way forward is returned whole, as one string.
func RefusalWays(text string) []string {
	if _, ways, found := strings.Cut(text, "way forward: "); found {
		return strings.Split(ways, "; ")
	}
	return []string{text}
}

// LandingDobbyWorktree names the worktree whose dobby asks the landing of the beam slug.
// A beam that is not root-driven asks with its own dobby.
// A root-driven beam asks with the dobby of the worktree that drives its tasks, and with the prime's when none does.
// driver is that worktree and is read only for a root-driven beam.
func LandingDobbyWorktree(slug string, rootDriven bool, driver, primeName string) string {
	switch {
	case !rootDriven:
		return slug
	case driver != "":
		return driver
	}
	return primeName
}

// BeamStartCommand returns the command that starts the dobby of worktree.
func BeamStartCommand(worktree string) string {
	return "lym beam start " + worktree
}

// LandingDobbyStartCommand returns the command that starts the dobby of worktree, `lym beam start root` for the prime's.
func LandingDobbyStartCommand(worktree, primeName string) string {
	if worktree == primeName {
		return BeamStartCommand("root")
	}
	return BeamStartCommand(worktree)
}
