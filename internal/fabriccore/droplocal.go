// droplocal.go holds the rule of which branch pairs a local drop acts on.

package fabriccore

// DropLocalPair is what a local drop knows about one branch pair before it reads any commit.
type DropLocalPair struct {
	// Prime reports whether the pair belongs to the prime checkout.
	Prime bool
	// Slug is the slug of the run the pair belongs to.
	Slug string
	// Detached reports whether the pair's code worktree has a detached HEAD.
	Detached bool
}

// DropLocalActsOn reports whether a local drop of the run slug moves the branch of pair.
// It skips the prime, a pair of another run, and a detached pair, whose reset would move the detached HEAD.
// It also skips a pair with no commit that origin lacks.
// localOnlyCommits returns how many such commits the pair holds.
// It is called only for a pair that passed the other checks, so the caller reads git only for those.
// An error from localOnlyCommits is returned unchanged.
func DropLocalActsOn(pair DropLocalPair, slug string, localOnlyCommits func() (int, error)) (bool, error) {
	if pair.Prime || pair.Slug != slug || pair.Detached {
		return false, nil
	}
	count, err := localOnlyCommits()
	if err != nil {
		return false, err
	}
	return count > 0, nil
}
