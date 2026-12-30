// memoryparts.go decides which test packages of one command run apart,
// so that the heaviest of them never hold more memory together than the run has room for.

package gatecore

import (
	"cmp"
	"slices"
)

// maxMemoryParts is the most parts a command is split into, since each part starts the test runner anew.
const maxMemoryParts = 4

// MemoryFacts are the facts that decide whether the packages of one command run apart.
type MemoryFacts struct {
	// Packages are the packages the command runs, in the order it names them.
	Packages []string
	// Peaks holds the most memory each package held in earlier runs, in bytes; a package with no earlier value has no entry.
	Peaks map[string]int64
	// Parallel is how many packages the command runs at once.
	Parallel int
	// Room is the bytes the run may take; 0 for a run with no known limit.
	Room int64
}

// MemoryParts returns the packages of one command as the parts to run one after another, each in the order of Packages.
// It returns one part, all of Packages, when the heaviest packages that can run at once fit in the room together.
// It does so too when the room is not known or the command runs fewer than two packages at once.
// Otherwise the heaviest packages of each part fit in the room together, as far as a few parts allow.
// A package that alone passes the room gets a part of its own, as far as they allow.
// A package with no earlier value decides nothing and goes to the last part.
func MemoryParts(facts MemoryFacts) [][]string {
	var known []string
	for _, pkg := range facts.Packages {
		if facts.Peaks[pkg] > 0 {
			known = append(known, pkg)
		}
	}
	whole := [][]string{facts.Packages}
	if facts.Room <= 0 || facts.Parallel < 2 || len(known) < 2 {
		return whole
	}
	slices.SortStableFunc(known, func(a, b string) int { return cmp.Compare(facts.Peaks[b], facts.Peaks[a]) })
	// Heaviest first, so a part's first packages are the ones that hold the most at once.
	together := func(part []string) int64 {
		var held int64
		for _, pkg := range part[:min(len(part), facts.Parallel)] {
			held += facts.Peaks[pkg]
		}
		return held
	}
	if together(known) <= facts.Room {
		return whole
	}
	var parts [][]string
	for _, pkg := range known {
		fits := func(part []string) bool { return together(append(slices.Clone(part), pkg)) <= facts.Room }
		index := slices.IndexFunc(parts, fits)
		switch {
		case index >= 0:
		case len(parts) < maxMemoryParts:
			parts = append(parts, nil)
			index = len(parts) - 1
		default:
			// The package joins the part that holds the least with it.
			for i := range parts {
				if index < 0 || together(append(slices.Clone(parts[i]), pkg)) < together(append(slices.Clone(parts[index]), pkg)) {
					index = i
				}
			}
		}
		parts[index] = append(parts[index], pkg)
	}
	if len(parts) < 2 {
		return whole
	}
	partOf := make(map[string]int, len(known))
	for i, part := range parts {
		for _, pkg := range part {
			partOf[pkg] = i
		}
	}
	ordered := make([][]string, len(parts))
	for _, pkg := range facts.Packages {
		index, held := partOf[pkg]
		if !held {
			index = len(parts) - 1
		}
		ordered[index] = append(ordered[index], pkg)
	}
	return ordered
}
