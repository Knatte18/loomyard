// clioutcome_test.go tables the records sync, recovery answer, validate scope and pause refusal rules.

package webstercore_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

func TestCLIOutcomeRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	recovery := func(f webstercore.RecoverAnswerFacts) any {
		return webstercore.AnswerRecover(f)
	}
	digest := func(status string) any {
		return recovery(webstercore.RecoverAnswerFacts{HasDigest: true, Status: status})
	}
	scope := func(loaded bool, begun ...int) any {
		f := webstercore.ValidateScopeFacts{StateLoaded: loaded}
		if len(begun) > 0 {
			f.Begun = &begun[0]
		}
		return webstercore.ChooseValidateScope(f)
	}
	// pause reduces a refusal to whether there is one, who holds the pair and which way forward it takes.
	pause := func(edit func(f *webstercore.PauseFacts)) any {
		f := webstercore.PauseFacts{
			GeometrySet:  true,
			RecordRead:   true,
			Covered:      true,
			Scope:        "pair-a",
			Call:         "begin-batch 2",
			Claimed:      true,
			StillCovered: true,
		}
		edit(&f)
		refusal := webstercore.BatchPauseRefusal(f)
		if refusal == "" {
			return "go on"
		}
		holder := "scope"
		if strings.Contains(refusal, "a hub-wide pause") {
			holder = "hub"
		}
		_, way, _ := strings.Cut(refusal, "way forward: ")
		if !strings.Contains(way, `lym webster begin-batch 2`) {
			return holder + ", names no verb"
		}
		if strings.Contains(way, "lym tender status") {
			return holder + ", no resume line"
		}
		return holder + ", resume line"
	}

	tests := []struct {
		name string
		got  any
		want any
	}{
		{"SyncStandalone", webstercore.StepFabricSync(true, false), webstercore.SyncSkip},
		{"SyncSkipGit", webstercore.StepFabricSync(false, true), webstercore.SyncSkip},
		{"SyncCommits", webstercore.StepFabricSync(false, false), webstercore.SyncOpenAndCommit},
		{"RecoverRechecked", recovery(webstercore.RecoverAnswerFacts{Rechecked: true}), webstercore.RecoverRechecked},
		{"RecoverBatchFailed", recovery(webstercore.RecoverAnswerFacts{BatchFailed: true, Failed: true, HasDigest: true}), webstercore.RecoverBatchFailed},
		{"RecoverPlanDrifted", recovery(webstercore.RecoverAnswerFacts{PlanDrifted: true, Failed: true, HasDigest: true}), webstercore.RecoverPlanDrifted},
		{"RecoverError", recovery(webstercore.RecoverAnswerFacts{Failed: true, HasDigest: true, Status: "done"}), webstercore.RecoverError},
		{"RecoverRunning", recovery(webstercore.RecoverAnswerFacts{}), webstercore.RecoverRunning},
		{"RecoverDone", digest("done"), webstercore.RecoverDoneOrWaiting},
		{"RecoverWaiting", digest("waiting"), webstercore.RecoverDoneOrWaiting},
		{"RecoverStuck", digest("stuck"), webstercore.RecoverNotDone},
		{"ValidateNoState", scope(false), webstercore.ValidateWholePlan},
		{"ValidateBatchesUnread", scope(true), webstercore.ValidateComputeBatches},
		{"ValidateNoneBegun", scope(true, 0), webstercore.ValidateWholePlan},
		{"ValidateBegun", scope(true, 2), webstercore.ValidatePending},
		{"PauseNoGeometry", pause(func(f *webstercore.PauseFacts) { f.GeometrySet = false }), "go on"},
		{"PauseUnreadable", pause(func(f *webstercore.PauseFacts) { f.RecordRead = false }), "go on"},
		{"PauseNotCovering", pause(func(f *webstercore.PauseFacts) { f.Covered = false }), "go on"},
		{"PauseLiftedBeforeClaim", pause(func(f *webstercore.PauseFacts) { f.StillCovered = false }), "go on"},
		{"PauseClaimedHubWide", pause(func(f *webstercore.PauseFacts) { f.HubWide = true }), "hub, resume line"},
		{"PauseClaimedByScope", pause(func(*webstercore.PauseFacts) {}), "scope, resume line"},
		{"PauseUnclaimed", pause(func(f *webstercore.PauseFacts) { f.Claimed, f.StillCovered = false, false }), "scope, no resume line"},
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
