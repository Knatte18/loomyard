// keys.go declares the dotted loom.yaml, arras.yaml and motif.yaml key paths that readers and messages cite.
// Each path is built from its area and leaf constants, and a message names it in full.

package loomengine

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/reviewbudget"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// The settings holding the model-spec of each writer row's session.
var (
	// DiscussionModel names the model-spec of the discussion perch's chair.
	DiscussionModel = shuttleengine.ModelKey{Module: MotifModule, Key: discussionModelKey}
	// PlanModel names the model-spec of the plan writer.
	PlanModel = shuttleengine.ModelKey{Module: ArrasModule, Key: planModelKey}
	// PartsModel names the model-spec of the parts writer.
	PartsModel = shuttleengine.ModelKey{Module: ArrasModule, Key: partsModelKey}
	// RaddleModel names the model-spec of the raddle writer.
	RaddleModel = shuttleengine.ModelKey{Module: LoomModule, Key: raddleModelKey}
)

// PerchBudgetKeyName returns the full name of the key holding perch's own bounce budget.
func PerchBudgetKeyName(perch Perch) string {
	return FullKeyName(reviewbudget.SoftKey(string(perch)))
}

// RunBudgetKeyName returns the full name of the key holding the run-wide bounce budget.
func RunBudgetKeyName() string {
	return FullKeyName(reviewbudget.RunSoftKey)
}

// shuttleRunTimeoutName returns the full name of the shuttle.yaml key bounding a run that sets no timeout of its own.
func shuttleRunTimeoutName() string {
	return configengine.KeyName("shuttle", "run_timeout_min")
}

// DarnVerifyAttemptsName returns the full name of the darn.yaml key holding the darn recipe's verify budget.
func DarnVerifyAttemptsName() string {
	return configengine.KeyName("darn", "verify_attempts")
}

// ArrasModule is the config module whose YAML file holds the plan perch's keys.
const ArrasModule = "arras"

// MotifModule is the config module whose YAML file holds the discussion perch's keys.
const MotifModule = "motif"

// retiredTapestryModule and retiredJacquardModule are the names the arras module's keys went by before.
// The module replaced the tapestry module, and it was named jacquard until its recipe took the name arras.
// Only the arras module's cross-module move table names them.
const (
	retiredTapestryModule = "tapestry"
	retiredJacquardModule = "jacquard"
)

// FullKeyName returns the full name, `<module>.<path>`, of the loom.yaml, arras.yaml or motif.yaml key at path.
// A path under the plan, parts or plan_ahead area, and the top-level gate_fixer key, belong to arras.
// A path under discussion belongs to motif, and every other path to loom.
func FullKeyName(path string) string {
	module := LoomModule
	switch area, _, _ := strings.Cut(path, "."); area {
	case areaPlan, areaParts, areaPlanAhead, weaveGateFixerKey:
		module = ArrasModule
	case areaDiscussion:
		module = MotifModule
	}
	return configengine.KeyName(module, path)
}

// The areas, each one mapping of loom.yaml, arras.yaml or motif.yaml.
const (
	areaDiscussion = "discussion"
	areaCode       = "code"
	areaRaddle     = "raddle"
	areaFriction   = "friction"
	areaPR         = "pr"
	areaReview     = "review"
	areaPlan       = "plan"
	areaParts      = "parts"
	areaPlanAhead  = "plan_ahead"
)

// The leaf names the areas hold.
const (
	leafModel                  = "model"
	leafTimeoutMin             = "timeout_min"
	leafInteractive            = "interactive"
	leafAdvisors               = "advisors"
	leafLenses                 = "lenses"
	leafGateFixer              = "gate_fixer"
	leafReviewerModel          = "reviewer_model"
	leafFixerModel             = "fixer_model"
	leafReviewerFan            = "reviewer_fan"
	leafFixerFan               = "fixer_fan"
	leafAssistReviewerModel    = "assist_reviewer_model"
	leafAssistReviewerFan      = "assist_reviewer_fan"
	leafAssistTimeoutMin       = "assist_reviewer_timeout_min"
	leafJudge                  = "judge"
	leafSeed                   = "seed"
	leafAutoAccept             = "auto_accept"
	leafAutoApprove            = "auto_approve"
	leafReviewAskParent        = "review_ask_parent"
	leafReviewParentTimeoutMin = "review_parent_timeout_min"
	leafCirclingCheckpoint     = "circling_checkpoint"
	leafReflectEvery           = "reflect_every"
	leafStalemateRounds        = "stalemate_rounds"
	leafDepth                  = "depth"
	leafMax                    = "max"
	leafWriter                 = "writer"
	leafChair                  = "chair"
	leafChairTimeoutMin        = "chair_timeout_min"
	leafSplit                  = "split"
	leafCheckModel             = "check_model"
	leafSnapshotWaitMin        = "snapshot_wait_min"
	leafRealignCap             = "realign_cap"
)

// The loom.yaml paths, and the motif.yaml paths under the discussion area.
const (
	discussionModelKey               = areaDiscussion + "." + leafModel
	discussionTimeoutMinKey          = areaDiscussion + "." + leafTimeoutMin
	discussionAdvisorsKey            = areaDiscussion + "." + leafAdvisors
	discussionLensesKey              = areaDiscussion + "." + leafLenses
	discussionGateFixerKey           = areaDiscussion + "." + leafGateFixer
	discussionReviewParentTimeoutKey = areaDiscussion + "." + leafReviewParentTimeoutMin
	codeAutoAcceptKey                = areaCode + "." + leafAutoAccept
	codeReviewParentTimeoutKey       = areaCode + "." + leafReviewParentTimeoutMin
	raddleModelKey                   = areaRaddle + "." + leafModel
	frictionModelKey                 = areaFriction + "." + leafModel
	frictionTimeoutMinKey            = areaFriction + "." + leafTimeoutMin
	frictionReflectEveryKey          = areaFriction + "." + leafReflectEvery
	reviewReviewerModelKey           = areaReview + "." + leafReviewerModel
	reviewFixerModelKey              = areaReview + "." + leafFixerModel
	reviewJudgeKey                   = areaReview + "." + leafJudge
	reviewSeedKey                    = areaReview + "." + leafSeed
	reviewTimeoutMinKey              = areaReview + "." + leafTimeoutMin
	reviewAssistTimeoutMinKey        = areaReview + "." + leafAssistTimeoutMin
	reviewCirclingCheckpointKey      = areaReview + "." + leafCirclingCheckpoint
	reviewStalemateRoundsKey         = areaReview + "." + leafStalemateRounds
	driverKey                        = "driver"
	stepIdleTimeoutMinKey            = "step_idle_timeout_min"
	// subagentModelKey names the writers' lookup subagent model; its value fills the stencil marker of the same name.
	subagentModelKey = "subagent_model"

	// DiscussionInteractiveKey is the motif.yaml path of the key that has a Discussion interview the operator.
	// RaddleAutoApproveKey is the loom.yaml path of the key that has a raddle proposal approve itself.
	// The run's autonomy forces both, and the autonomy table names them in full.
	DiscussionInteractiveKey = areaDiscussion + "." + leafInteractive
	RaddleAutoApproveKey     = areaRaddle + "." + leafAutoApprove
)

// The arras.yaml paths.
const (
	planModelKey      = areaPlan + "." + leafModel
	planTimeoutMinKey = areaPlan + "." + leafTimeoutMin
	planLensesKey     = areaPlan + "." + leafLenses
	planGateFixerKey  = areaPlan + "." + leafGateFixer
	// weaveGateFixerKey is the top-level path of the model-spec of Weave's guard pass fixer.
	weaveGateFixerKey       = leafGateFixer
	planSplitKey            = areaPlan + "." + leafSplit
	partsModelKey           = areaParts + "." + leafModel
	partsDepthKey           = areaParts + "." + leafDepth
	partsMaxKey             = areaParts + "." + leafMax
	partsWriterKey          = areaParts + "." + leafWriter
	partsChairKey           = areaParts + "." + leafChair
	partsChairTimeoutMinKey = areaParts + "." + leafChairTimeoutMin

	// PlanAheadCheckModelKey and PlanAheadSnapshotWaitKey are the arras.yaml paths of the Ahead-Check row's settings.
	// PlanAheadRealignCapKey is the path of the Dependency-Await row's setting.
	// The recipe's rows name them, so their setting lookup and this module's load read the same keys.
	PlanAheadCheckModelKey   = areaPlanAhead + "." + leafCheckModel
	PlanAheadSnapshotWaitKey = areaPlanAhead + "." + leafSnapshotWaitMin
	PlanAheadRealignCapKey   = areaPlanAhead + "." + leafRealignCap
)

// The loom.yaml and motif.yaml paths that turn a parent seat or a row notice on.
// The seats' wiring, the row notice and the orch's role render all read these same keys.
const (
	DiscussionReviewAskParentKey = areaDiscussion + "." + leafReviewAskParent
	CodeReviewAskParentKey       = areaCode + "." + leafReviewAskParent
	NotifyParentOnKey            = "notify_parent_on"
)

// segmentKey returns the path of leaf in the area of the review segment named segment.
func segmentKey(segment, leaf string) string {
	return segment + "." + leaf
}
