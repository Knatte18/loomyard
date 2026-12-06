// disagreeingseed.go words the refusal of a seed that disagrees with the parent branch a run records.

package loomcore

import "fmt"

// DisagreeingSeed is an existing seed that disagrees with what the bootstrap writes for the recorded parent branch.
type DisagreeingSeed struct {
	// SeedPath is the seed file on disk.
	SeedPath string
	// Recipe, Driver and Params are what the existing seed records.
	Recipe, Driver string
	Params         map[string]string
	// Parent is the parent branch the run's origin record names.
	Parent string
	// ParentParam is the seed param that carries the parent branch.
	ParentParam string
}

// DisagreeingSeedRefusal renders the refusal for the seed s, wrapping sentinel so a caller can match it.
// Its way forward clears the one file and re-seeds with the existing recipe, driver and recorded parent.
// Following it therefore cannot loop on the same refusal.
func DisagreeingSeedRefusal(sentinel error, s DisagreeingSeed) error {
	return fmt.Errorf("%w: loom: the seed at %s records recipe %q, driver %q and params %v, which disagree with the recorded parent branch %q; way forward: rm '%s', then lym shed seed self --recipe %s --driver %s --param %s=%s",
		sentinel, s.SeedPath, s.Recipe, s.Driver, s.Params, s.Parent, s.SeedPath, s.Recipe, s.Driver, s.ParentParam, s.Parent)
}
