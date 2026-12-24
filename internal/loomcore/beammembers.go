// beammembers.go chooses the pairs and worktrees a beam's decision reaches.

package loomcore

// BeamMember is one open member of a beam, with whether it has a pair of its own.
type BeamMember struct {
	// Slug names the member and its pair.
	Slug string
	// HasPair reports whether the member has a pair.
	HasPair bool
}

// MemberPairNames returns the names of the pairs working under a beam, each once, in first-seen order.
// Those are each member that has a pair, then each pair forked from the beam.
func MemberPairNames(members []BeamMember, childPairs []string) []string {
	var names []string
	seen := map[string]bool{}
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for _, member := range members {
		if member.HasPair {
			add(member.Slug)
		}
	}
	for _, name := range childPairs {
		add(name)
	}
	return names
}

// ReceiverWorktrees returns the worktrees whose live runs a decision on target's record reaches, target's first.
// A project record reaches the runs of every member pair under the beam as well.
// Every member works under the project's scope.
// Any other record reaches target's own runs alone.
func ReceiverWorktrees(target string, project bool, memberPairs []string) []string {
	worktrees := []string{target}
	if project {
		worktrees = append(worktrees, memberPairs...)
	}
	return worktrees
}
