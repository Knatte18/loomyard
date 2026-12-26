// serverkeeper_test.go covers which step is taken next about a machine's farm server.

package farmserve

import (
	"testing"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestTheFarmServersNextStepNeverEndsARunAndNeverRepeatsAFailedRelease(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	refused := []farmwire.ReleaseRefusal{{Serial: 7, Cause: "its probe failed"}}
	tests := []struct {
		name  string
		facts serverFacts
		want  serverStep
	}{
		{"AStoppedServerIsStarted", serverFacts{farms: true}, stepStart},
		{"AServerStillStartingIsLeft", serverFacts{farms: true, settling: true}, stepLeave},
		{"AServingServerIsLeft", serverFacts{farms: true, serving: true, running: 7, offered: 7}, stepLeave},

		{"WithNoFarmRoleAnIdleServerIsStopped", serverFacts{serving: true}, stepStop},
		{"WithNoFarmRoleARunIsWaitedFor", serverFacts{serving: true, runs: 1}, stepLeave},
		{"WithNoFarmRoleAServerThatHoldsFilesOnDiskIsLeft", serverFacts{serving: true, holdsDisk: true}, stepLeave},
		{"WithNoFarmRoleAnUpdateIsWaitedFor", serverFacts{serving: true, updating: true}, stepLeave},
		{"WithNoFarmRoleNoServerIsStarted", serverFacts{offered: 7}, stepLeave},

		{"AStoppedServerGetsANewerRelease", serverFacts{farms: true, running: 6, offered: 7}, stepPutIn},
		{"AReleasePutInBeforeIsOnlyStarted", serverFacts{farms: true, running: 6, offered: 7, putIn: 7}, stepStart},
		{"ARefusedReleaseIsNotPutIn", serverFacts{farms: true, running: 6, offered: 7, refused: refused}, stepStart},

		{"AFailedReleaseKeepsTheFarmDown", serverFacts{farms: true, running: 6, offered: 7, failed: 7}, stepLeave},
		{"AReleaseNewerThanTheFailedOneIsPutIn", serverFacts{farms: true, running: 6, offered: 8, failed: 7}, stepPutIn},

		{"AnIdleServerHasTheBoundToTakeARelease",
			serverFacts{farms: true, serving: true, running: 6, offered: 7, waited: releaseTakeBound - 1}, stepLeave},
		{"AnIdleServerThatLetTheBoundPassGetsTheRelease",
			serverFacts{farms: true, serving: true, running: 6, offered: 7, waited: releaseTakeBound}, stepPutIn},
		{"AServerWithARunIsNeverEndedForARelease",
			serverFacts{farms: true, serving: true, runs: 1, running: 6, offered: 7, waited: releaseTakeBound}, stepLeave},
		{"AServerThatRefusedTheReleaseServesOn",
			serverFacts{farms: true, serving: true, running: 6, offered: 7, refused: refused, waited: releaseTakeBound}, stepLeave},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideServerStep(tt.facts); got != tt.want {
				t.Errorf("decideServerStep(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
