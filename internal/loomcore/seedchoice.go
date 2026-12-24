// seedchoice.go decides what a run's bootstrap records in its seed and which paths its bootstrap commit names.

package loomcore

// SeedChoice returns the value a run records for one seed field when it is seeded.
// A recorded seed keeps its own value, so editing the config or the defaults after seeding has no effect on that run.
// unseeded is the value a run with no seed yet takes.
func SeedChoice(recorded string, seedFound bool, unseeded string) string {
	if !seedFound {
		return unseeded
	}
	return recorded
}

// BootstrapPaths are the anchor-relative paths a run's bootstrap may commit, and what was read of the optional ones.
type BootstrapPaths struct {
	// Status, Seed and Origin are the status file, the seed and the origin record, always committed.
	Status, Seed, Origin string
	// Friction is the friction directory, and FrictionHasContent whether it holds tracked or untracked content.
	Friction           string
	FrictionHasContent bool
	// StencilPins is the stencil pins record, and StencilPinsOnDisk whether its file exists.
	StencilPins       string
	StencilPinsOnDisk bool
}

// BootstrapCommitPaths returns the pathspec of the bootstrap commit.
// The friction directory is named only with content and the pins record only when it is on disk.
// A first seed's clear of already tracked notes is so committed with the seed.
func BootstrapCommitPaths(p BootstrapPaths) []string {
	// Git refuses a commit pathspec that matches nothing, so an optional path is named only when it can match.
	paths := []string{p.Status, p.Seed, p.Origin}
	if p.FrictionHasContent {
		paths = append(paths, p.Friction)
	}
	if p.StencilPinsOnDisk {
		paths = append(paths, p.StencilPins)
	}
	return paths
}
