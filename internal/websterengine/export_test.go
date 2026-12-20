// export_test.go exposes the unexported done-check failure seams of record-batch to the package's external tests.
// It also exposes the composed prompt templates and the verify-gate report reader.
// It gives the package's internal tests webster's names for the run-plan helpers that moved to internal/runplan.

package websterengine

import (
	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// NewVerifyGateRunning is the production verify gate, running command in place of the hub's `webster` gate call.
func NewVerifyGateRunning(geom Geometry, command string, parentBranch ParentBranchFunc, mergeParent verifytree.ParentMerge) shuttleengine.Gate {
	seams := productionVerifyGateSeams(geom, nil, parentBranch, mergeParent)
	seams.verifyCommand = func() (string, error) { return command, nil }
	return newVerifyGate(geom.ReportsDir, 3, &VerifyGateNotes{}, "verify-fix.md", seams)
}

// ImplementerBodyTemplate returns the shared implementer job body read from stencilsDir, worded for Claude.
func ImplementerBodyTemplate(stencilsDir string) ([]byte, error) {
	return stencilstore.ReadForEngine(stencilsDir, "claude", "webster-body-implementer")
}

// ForkTemplate returns the composed thin in-session fork prompt template, read from stencilsDir.
var ForkTemplate = composeForkTemplate

// RecoveryTemplate returns the composed full cold-start recovery prompt template, read from stencilsDir.
var RecoveryTemplate = composeRecoveryTemplate

// ReadVerifyGateReport exposes readVerifyGateReport.
var ReadVerifyGateReport = readVerifyGateReport

// MaxRecoveries is how many counted recovery spawns one batch gets.
const MaxRecoveries = maxRecoveries

// CardNotDoneInputs is the input failCardNotDone takes.
type CardNotDoneInputs = cardNotDoneInputs

// FailCardNotDone exposes failCardNotDone.
var FailCardNotDone = failCardNotDone

// CardNotDoneFor returns the error the post-batch checks build from findings, or nil when findings is empty.
func CardNotDoneFor(findings []planindex.Finding) error {
	notDone := runplan.CardNotDoneFor(0, nil, findings)
	if notDone == nil {
		return nil
	}
	return notDone
}

// The run-plan helpers the internal tests call by their webster names.
var (
	fingerprint         = runplan.Fingerprint
	planFileHashes      = runplan.PlanFileHashes
	overviewFrameHash   = runplan.OverviewFrameHash
	batchCardHashes     = runplan.BatchCardHashes
	storePlanBaseline   = runplan.StorePlanBaseline
	planBaselinePath    = runplan.PlanBaselinePath
	parseVerifyFailures = runplan.ParseVerifyRun
	canonicalPath       = runplan.CanonicalPath
)

// planBaselineDirName is the plan baseline store's directory under the run directory.
const planBaselineDirName = runplan.PlanBaselineDirName

// opaqueFailureID is the id of the identity a verify run with nothing parseable reports.
const opaqueFailureID = runplan.OpaqueFailureID

// completedCards returns the cards of every terminal batch in batches, counting exclude as completed too.
func completedCards(batches []batcher.Batch, st *State, exclude int) []planparser.Card {
	if st == nil {
		return nil
	}
	return runplan.CompletedCards(batches, &st.State, exclude)
}

// restampBaseline records planDir's baseline into st.
func restampBaseline(st *State, planDir, websterDir string) error {
	return runplan.RestampBaseline(&st.State, planDir, websterDir)
}
