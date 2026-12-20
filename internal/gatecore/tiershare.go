// tiershare.go decides how much of a derived share one directory and one tier run.
// It covers a change reaching several test projects, and a share under a tier's test filter.

package gatecore

// SharedTypeFacts is what decides whether a directory's derived share counts as a shared-type change.
type SharedTypeFacts struct {
	// WholeAcrossProjects reports a scope kind that counts a change across several test projects as a shared-type one.
	WholeAcrossProjects bool
	// Projects is the number of test projects the derived share holds.
	Projects int
}

// ProjectSpread is how far a derived share's change reaches across test projects.
type ProjectSpread int

const (
	// SpreadOneProject keeps the derived share as it is.
	SpreadOneProject ProjectSpread = iota
	// SpreadSharedType makes the derived share whole, as a shared-type change.
	SpreadSharedType
)

// DecideSharedType reports whether a derived share stands or counts as a shared-type change.
func DecideSharedType(f SharedTypeFacts) ProjectSpread {
	if f.WholeAcrossProjects && f.Projects > 1 {
		return SpreadSharedType
	}
	return SpreadOneProject
}

// FilteredShareFacts is what decides what a tier keeps of a share under its test filter.
type FilteredShareFacts struct {
	// Whole and NoTests report a share that runs everything, and one that already selects no test.
	Whole, NoTests bool
	// Modules is the number of module targets the share holds.
	Modules int
	// FilterHeld reports whether the tier's command holds {filter}.
	FilterHeld bool
	// Filters is the number of filter expressions the call or the tier gives.
	Filters int
	// AnySelected reports whether some module has no class terms, or a class the joined filter may select.
	AnySelected bool
	// SharedBuild reports whether the tier has a shared build, which runs even when no test does.
	SharedBuild bool
}

// FilteredShare is what a tier runs of a share under its test filter.
type FilteredShare int

const (
	// FilteredShareKept runs the share unchanged.
	FilteredShareKept FilteredShare = iota
	// FilteredShareEmpty runs nothing, for a share that already selects no test.
	FilteredShareEmpty
	// FilteredShareNoTest runs the shared build alone, since the filter selects no class of the share.
	FilteredShareNoTest
	// FilteredShareNoTestEmpty runs nothing, since the filter selects no class of the share.
	FilteredShareNoTestEmpty
)

// DecideFilteredShare returns what a tier runs of a share under its test filter.
// Dropping some classes of a share saves no build, so a share the filter may select any class of is kept.
func DecideFilteredShare(f FilteredShareFacts) FilteredShare {
	switch {
	case f.Whole:
		return FilteredShareKept
	case f.NoTests && f.SharedBuild:
		return FilteredShareKept
	case f.NoTests:
		return FilteredShareEmpty
	case f.Modules == 0, !f.FilterHeld, f.Filters == 0, f.AnySelected:
		return FilteredShareKept
	case f.SharedBuild:
		return FilteredShareNoTest
	}
	return FilteredShareNoTestEmpty
}
