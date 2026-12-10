// dobbybeamland.go fills the landing seams of a dobby over a hub:
// a beam's landing reading, land request and recorded pull request, and the root-driven beams whose landing it asks.

package beamcli

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pawlengine"
)

// beamPullRequestRecorded reports whether the landing record of the beam slug, kept in its worktree, holds a pull request.
func beamPullRequestRecorded(worktree *lymcwd.Location, slug string) (bool, error) {
	record, found, err := pawlengine.ReadLanding(loomengine.BeamLandingPath(worktree), loomengine.BeamLandingLockPath(worktree), slug)
	return found && record.PullRequest != nil, err
}

// hubLandSeams returns the CanLand, Land and DrivenBeams seams of the dobby of geom over the hub of prime.
// CanLand and Land read and write the landing of the beam they are asked for, the dobby's own or a driven one.
func hubLandSeams(prime *lymcwd.Location, geom dobbyengine.Geometry) (func(slug string) (dobbyengine.LandReading, error), func(slug string) error, func() ([]string, error)) {
	canLand := func(slug string) (dobbyengine.LandReading, error) { return beamLandReading(prime, slug) }
	askLanding := func(slug string) error {
		// The dobby asks for the landing only once the review is over, so no agent strand judges the call.
		_, err := land(hubLandDeps(prime), "", slug)
		return err
	}
	driven := func() ([]string, error) { return drivenBeams(prime, geom) }
	return canLand, askLanding, driven
}

// drivenBeams lists, sorted, the open root-driven beams whose tasks the dobby of geom drives and whose pair stands here.
// The beams are read from the local board at geom.BoardDir, and a beam with no pair here has no land request to write.
func drivenBeams(prime *lymcwd.Location, geom dobbyengine.Geometry) ([]string, error) {
	tasks, err := boardengine.ReadTasks(geom.BoardDir)
	if err != nil {
		return nil, fmt.Errorf("read the board: %w", err)
	}
	var beams []string
	for slug := range boardengine.RootDrivenBeams(tasks) {
		if boardengine.DrivingBeam(tasks, slug) != geom.Slug {
			continue
		}
		stands, err := fileExists(fabricengine.WorktreePath(prime, slug))
		if err != nil {
			return nil, fmt.Errorf("read whether the pair of %s stands here: %w", slug, err)
		}
		if stands {
			beams = append(beams, slug)
		}
	}
	slices.Sort(beams)
	return beams, nil
}
