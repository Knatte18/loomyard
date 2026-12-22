// finalize_land.go implements the land check of Finalize.
// The check halts the landing of a beam while an open member or a pair forked from it remains.

package landingshed

import (
	"context"

	"github.com/Knatte18/loomyard/internal/landingcore"
)

// LandHaltPrefix opens the reason of every land halt,
// so a reader of a halt note or a test tells a land halt from any other stop.
const LandHaltPrefix = "land check: "

// LandBlocker is one thing that still works under a beam: a local pair forked from it, or an open member entry.
// Pair reports whether the blocker is a forked pair.
// For a member, HasPair reports whether this machine holds its pair.
// Running reports whether a run is in flight on the member's board entry.
type LandBlocker struct {
	Slug    string
	Pair    bool
	HasPair bool
	Running bool
}

// landCheck halts the landing of a beam while a blocker remains.
// It backstops an open member the run's earlier re-check missed, such as one a stale board on another machine added.
// It returns nil when the landing may go on: with no LandBlockers seam, or with no blocker.
// It also returns nil for a Finalize already past its parent-side merge, as held reports.
// Such a Finalize finishes whatever remains under the beam.
// Otherwise it returns the halt, whose reason opens with LandHaltPrefix.
// Its reason names each blocker's way forward, or, when a read failed, the re-run.
func (fz *Finalize) landCheck(ctx context.Context, held bool) *ending {
	facts := landingcore.LandFacts{
		Wired:          fz.deps.LandBlockers != nil,
		Held:           held,
		Beam:           fz.deps.Slug,
		ParentWorktree: fz.deps.ParentWorktree,
		Prefix:         LandHaltPrefix,
	}
	verdict := landingcore.LandHalt(facts)
	if verdict.Next == landingcore.StepReadBlockers {
		blockers, err := fz.deps.LandBlockers()
		facts.Last, facts.ReadError = verdict.Next, err
		for _, blocker := range blockers {
			facts.Blockers = append(facts.Blockers, landingcore.Blocker(blocker))
		}
		verdict = landingcore.LandHalt(facts)
	}
	return stopEnding(ctx, finalizeName, verdict)
}
