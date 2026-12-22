package fabriccore_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAnchorOwnerRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pair := func(f fabriccore.AnchorOwnerFacts) fabriccore.AnchorOwnerFacts {
		f.Slug, f.Target, f.Anchor = "pair1", "sub", "."
		return f
	}
	const foreign = fabriccore.AnchorCheckForeignOwner

	tests := []struct {
		name  string
		facts fabriccore.AnchorOwnerFacts
		// want is the step due; it is ignored when the move is refused.
		want fabriccore.AnchorCheckStep
		// refusal are texts the refusal carries; none means the move goes on.
		refusal []string
		omits   string
	}{
		{name: "NoOwnerGoesToReed", facts: pair(fabriccore.AnchorOwnerFacts{}), want: fabriccore.AnchorCheckReed},
		{name: "AForeignOwnerReadsTheUpstreamTip", facts: pair(fabriccore.AnchorOwnerFacts{Owner: "elsewhere"}), want: foreign},
		{name: "AStandingRecordSkipsTheOwner", facts: pair(fabriccore.AnchorOwnerFacts{Owner: "elsewhere", Standing: true}), want: fabriccore.AnchorCheckReed},
		{
			name:  "TheUpstreamTipAtTheTargetLetsTheMoveThrough",
			facts: pair(fabriccore.AnchorOwnerFacts{Last: foreign, Owner: "elsewhere", Upstream: "sub/", HasUpstream: true}),
			want:  fabriccore.AnchorCheckReed,
		},
		{
			name:  "APairReadsItsAdoptSubject",
			facts: pair(fabriccore.AnchorOwnerFacts{Last: foreign, Owner: "elsewhere"}),
			want:  fabriccore.AnchorCheckAdoptSubject,
		},
		{
			name:    "AForeignPairNamesAdoptAndTheOwnerMachine",
			facts:   pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckAdoptSubject, Owner: "elsewhere", AdoptSubject: "beam1", Upstream: ".", HasUpstream: true}),
			refusal: []string{"`lym adopt beam1` here", "lym fabric anchor pair1 --set sub` on elsewhere"},
			omits:   "the marker at the fetched upstream tip",
		},
		{
			name:    "AnotherUpstreamAnchorIsAWayForward",
			facts:   pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckAdoptSubject, Owner: "elsewhere", AdoptSubject: "beam1", Upstream: "backend", HasUpstream: true}),
			refusal: []string{"lym fabric anchor pair1 --set backend`, the marker at the fetched upstream tip"},
		},
		{
			name:    "AForeignPrimeNamesAdoptRoot",
			facts:   pair(fabriccore.AnchorOwnerFacts{Last: foreign, Prime: true, Owner: "elsewhere"}),
			refusal: []string{"`lym adopt root` here"},
		},
		{name: "ReedPassedReadsTheDriverLock", facts: pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckReed}), want: fabriccore.AnchorCheckDriverLock},
		{
			name:    "AHeldDriverLockRefuses",
			facts:   pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckDriverLock, DriverLocked: true}),
			refusal: []string{"driver lock", "lym batten cancel pair1"},
		},
		{name: "AFreeDriverLockGoesToBatten", facts: pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckDriverLock}), want: fabriccore.AnchorCheckBatten},
		{name: "OwnRunStatusAfterBatten", facts: pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckBatten}), want: fabriccore.AnchorCheckRunStatus},
		{
			name:  "UpstreamRunStatusForAForeignOwner",
			facts: pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckBatten, Owner: "elsewhere"}),
			want:  fabriccore.AnchorCheckUpstreamRunStatus,
		},
		{
			name:    "AnUnfinishedRunRefuses",
			facts:   pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckRunStatus, RunUnfinished: true}),
			refusal: []string{"unfinished run", "lym batten cancel pair1"},
		},
		{
			name:    "AnUnfinishedRunUpstreamNamesTheOwnerMachine",
			facts:   pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckUpstreamRunStatus, Owner: "elsewhere", RunUnfinished: true}),
			refusal: []string{"lym batten cancel pair1` on elsewhere", "lym fabric pull"},
		},
		{name: "AFinishedPairRunReadsThePrime", facts: pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckRunStatus}), want: fabriccore.AnchorCheckPrimeRun},
		{name: "TheFinishedPrimeRunPasses", facts: pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckRunStatus, Prime: true}), want: fabriccore.AnchorCheckPassed},
		{
			name:    "AnUnfinishedPrimeStatusRefuses",
			facts:   pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckPrimeRun, PrimeRunUnfinished: true}),
			refusal: []string{"unfinished in the prime", "lym batten cancel pair1"},
		},
		{name: "AFinishedPrimeStatusPasses", facts: pair(fabriccore.AnchorOwnerFacts{Last: fabriccore.AnchorCheckPrimeRun}), want: fabriccore.AnchorCheckPassed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			step, refusal := fabriccore.AnchorOwnerRefusal(tt.facts)
			if len(tt.refusal) == 0 {
				if refusal != "" || step != tt.want {
					t.Errorf("AnchorOwnerRefusal() = %d, %q; want step %d", step, refusal, tt.want)
				}
				return
			}
			for _, text := range tt.refusal {
				if !strings.Contains(refusal, text) {
					t.Errorf("refusal %q lacks %q", refusal, text)
				}
			}
			if tt.omits != "" && strings.Contains(refusal, tt.omits) {
				t.Errorf("refusal %q carries %q", refusal, tt.omits)
			}
		})
	}
}

func TestAnchorFailChoice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		facts fabriccore.AnchorFailFacts
		want  fabriccore.AnchorFailOutcome
	}{
		{"AnUnreadableRecordStartsNothing", fabriccore.AnchorFailFacts{Unreadable: true}, fabriccore.AnchorFailUnreadRecord},
		{"AStandingRecordStartsNothing", fabriccore.AnchorFailFacts{Standing: true, Finishing: true}, fabriccore.AnchorFailStandingRecord},
		{"NoRecordRestartsTheDobbies", fabriccore.AnchorFailFacts{}, fabriccore.AnchorFailRestartDobbies},
		{"AFailedFinishWithNoRecordIsAPushError", fabriccore.AnchorFailFacts{Finishing: true}, fabriccore.AnchorFailPushError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := fabriccore.AnchorFailChoice(tt.facts); got != tt.want {
				t.Errorf("AnchorFailChoice(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
