// clireset_test.go tables the reset verb's mode, tented refusals, records push and answer after the fabric sync.

package webstercore_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

func TestCLIResetRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	mode := func(host, opener bool) any {
		return webstercore.ChooseResetMode(webstercore.ResetModeFacts{HostReset: host, FabricOpener: opener})
	}
	// tented reduces a refusal to whether there is one and which command its way forward names.
	tented := func(target string, brokered bool) any {
		refusal := webstercore.TentedResetRefusal(target, "report-head", brokered)
		_, way, _ := strings.Cut(refusal, "way forward: ")
		switch {
		case refusal == "":
			return "run"
		case strings.Contains(way, "lym webster reset --to "+target):
			return "refused, names the verb"
		default:
			return "refused"
		}
	}
	sync := func(failed, committed bool, push webstercore.ResetPushOutcome) any {
		return webstercore.AnswerResetSync(webstercore.ResetSyncFacts{SyncFailed: failed, Committed: committed, Push: push})
	}

	tests := []struct {
		name string
		got  any
		want any
	}{
		{"HostModeAheadOfFabric", mode(true, true), webstercore.ResetModeHost},
		{"FabricMode", mode(false, true), webstercore.ResetModeFabric},
		{"StandaloneMode", mode(false, false), webstercore.ResetModeStandalone},
		{"TentedOtherTarget", tented("start", true), "refused, names the verb"},
		{"TentedNoBroker", tented("report-head", false), "refused"},
		{"TentedBrokeredReportHead", tented("report-head", true), "run"},
		{"Pushes", webstercore.PushesRecords(true, false, false), true},
		{"NoPusher", webstercore.PushesRecords(false, false, false), false},
		{"SkipGit", webstercore.PushesRecords(true, true, false), false},
		{"SkipPush", webstercore.PushesRecords(true, false, true), false},
		{"SyncFailedUncommitted", sync(true, false, webstercore.ResetPushNotRun), webstercore.ResetSyncRefuseUnpushed},
		{"SyncFailedCommittedPushed", sync(true, true, webstercore.ResetPushed), webstercore.ResetSyncRefusePushed},
		{"SyncFailedHandedOver", sync(true, true, webstercore.ResetPushHandedOver), webstercore.ResetSyncRefuseHandedOver},
		{"SyncFailedPushFailed", sync(true, true, webstercore.ResetPushFailed), webstercore.ResetSyncRefusePushFailed},
		{"Synced", sync(false, true, webstercore.ResetPushed), webstercore.ResetSyncOK},
		{"SyncedPushFailed", sync(false, true, webstercore.ResetPushFailed), webstercore.ResetSyncOKPushFailed},
		{"SyncedHandedOver", sync(false, true, webstercore.ResetPushHandedOver), webstercore.ResetSyncHandedOver},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("%s = %v; want %v", tt.name, tt.got, tt.want)
			}
		})
	}
}
