// step.go holds stepKindForBootstrapStage, which maps bootstrapStage onto shedverbs' refusal-kind vocabulary.
// The step verb's body is in arm.go.

package loomcli

import "github.com/Knatte18/loomyard/internal/shedverbs"

// stepKindForBootstrapStage returns the refusal kind for stage, which says where in the bootstrap a failure occurred:
// shedverbs.KindUnseeded for bootstrapStageSeed, shedverbs.KindOwnership for bootstrapStageOwnership,
// and shedverbs.KindBootstrap for every other value, bootstrapStageOrigin, bootstrapStageCommit and bootstrapStageNone
// included.
func stepKindForBootstrapStage(stage bootstrapStage) string {
	switch stage {
	case bootstrapStageSeed:
		return shedverbs.KindUnseeded
	case bootstrapStageOwnership:
		return shedverbs.KindOwnership
	default:
		return shedverbs.KindBootstrap
	}
}
