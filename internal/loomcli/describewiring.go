// describewiring.go builds the Describe row's session table from the run's records and branches.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// describeTable returns the Describe session's table for the task at location, from the records as they stand now.
// It opens the fabric, so it is for a row's call and never for a verb that only reads or pauses a run.
func describeTable(location *lymcwd.Location, geom weaverengine.Geometry, runState weaverengine.StateDeps, cfg landingshed.Config, registry modelspec.Registry) (seatengine.Table, error) {
	handle, err := fabricengine.Open(location)
	if err != nil {
		return seatengine.Table{}, err
	}
	taskBranch, parentBranch, err := landingBranches(handle, location)
	if err != nil {
		return seatengine.Table{}, err
	}
	mergeBase, err := taskMergeBase(location)()
	if err != nil {
		return seatengine.Table{}, err
	}
	priorDirs, err := loomshed.ArchivedRunRecordDirs(loomengine.LoomReworkDir(location))
	if err != nil {
		return seatengine.Table{}, err
	}
	priorRecords := make([]string, len(priorDirs))
	for i, dir := range priorDirs {
		priorRecords[i] = summaryparser.Path(dir)
	}
	verdict, err := driftengine.Verdict(driftRecordsDeps(location))
	if err != nil {
		return seatengine.Table{}, err
	}
	unrunTests, err := verifytree.ReadUnrunTests(verifytree.Dir(location.AnchorPath()))
	if err != nil {
		return seatengine.Table{}, err
	}
	// A state file that cannot be read refuses the row, so its description never reads a record of unknown standing.
	if _, err := weaverengine.RunState(runState); err != nil {
		return seatengine.Table{}, err
	}
	return landingshed.DescribeTable(landingshed.DescribeInputs{
		DriftVerdict:        verdict,
		UnrunTests:          unrunTests,
		StencilsDir:         geom.StencilsDir,
		DecisionRecordPath:  loomengine.DiscussionDecisionRecord(location),
		RunRecordPath:       summaryparser.Path(geom.RunDir),
		PriorRunRecordPaths: priorRecords,
		DescriptionPath:     summaryparser.Path(loomengine.LandingDir(location)),
		ReviewDir:           loomengine.DescribeReviewDir(location),
		TaskBranch:          taskBranch,
		ParentBranch:        parentBranch,
		MergeBase:           mergeBase,
		Slug:                seedSlug(location.WorktreeName),
	}, cfg, registry)
}
