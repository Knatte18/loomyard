// landrecheck_test.go covers the words of a beam's failed landing re-check.
// It also covers the choice of the dobby that asks the beam's landing.

package loomcore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLandRecheckLines(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const refusal = "battencli: the beam b cannot land while work remains under it; way forward: end m with `lym batten cancel m --remove`; end the pair p with `lym batten cancel p --remove`"
	passing := loomcore.LandRecheckFacts{Slug: "b", Ready: true, MachineName: "here", ParentSubject: "root"}
	with := func(change func(*loomcore.LandRecheckFacts)) loomcore.LandRecheckFacts {
		facts := passing
		change(&facts)
		return facts
	}
	tests := []struct {
		name  string
		facts loomcore.LandRecheckFacts
		want  []string
	}{
		{"NothingBlocksAndBothOwnersAreHere", passing, nil},
		{
			"ARefusalGivesEachWayForward",
			with(func(f *loomcore.LandRecheckFacts) { f.Refused, f.RefusalText, f.WorkRemains = true, refusal, true }),
			[]string{"end m with `lym batten cancel m --remove`", "end the pair p with `lym batten cancel p --remove`"},
		},
		{
			"ARefusalNamingNoWayForwardIsOneLine",
			with(func(f *loomcore.LandRecheckFacts) { f.Refused, f.RefusalText = true, "the beam cannot land" }),
			[]string{"the beam cannot land"},
		},
		{
			"RemainingWorkWithoutARefusalIsOneLine",
			with(func(f *loomcore.LandRecheckFacts) { f.WorkRemains = true }),
			[]string{"work remains under the beam b; run `lym beam land b` again once it is gone"},
		},
		{
			"ABeamAnotherMachineOwnsNamesAdoptOfItsSubject",
			with(func(f *loomcore.LandRecheckFacts) {
				f.BeamElsewhere, f.BeamOwner, f.BeamSubject = true, "other", "root"
			}),
			[]string{"the beam b is owned by other, not this machine (here): run `lym adopt root` to take it"},
		},
		{
			"AParentAnotherMachineOwnsNamesAdoptOfItsSubject",
			with(func(f *loomcore.LandRecheckFacts) {
				f.ParentElsewhere, f.ParentOwner, f.ParentSubject = true, "other", "outer-beam"
			}),
			[]string{"the beam's parent is owned by other, not this machine (here): run `lym adopt outer-beam` to take it"},
		},
		{
			"AnUnflaggedBeamNamesReady",
			with(func(f *loomcore.LandRecheckFacts) { f.Ready = false }),
			[]string{"the beam b is not flagged ready to merge: run `lym beam ready b` to flag it"},
		},
		{
			"EveryFailureGivesItsOwnLineInOrder",
			with(func(f *loomcore.LandRecheckFacts) {
				f.Refused, f.RefusalText = true, "battencli: the beam b cannot land; way forward: end m"
				f.BeamElsewhere, f.BeamOwner, f.BeamSubject = true, "other", "b"
				f.ParentElsewhere, f.ParentOwner = true, "third"
				f.Ready = false
			}),
			[]string{
				"end m",
				"the beam b is owned by other, not this machine (here): run `lym adopt b` to take it",
				"the beam's parent is owned by third, not this machine (here): run `lym adopt root` to take it",
				"the beam b is not flagged ready to merge: run `lym beam ready b` to flag it",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.LandRecheckLines(tt.facts); !slices.Equal(got, tt.want) {
				t.Errorf("LandRecheckLines() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestLandingDobbyWorktree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		rootDriven bool
		driver     string
		want       string
	}{
		{"ABeamThatIsNotRootDrivenAsksWithItsOwnDobby", false, "ignored", "b"},
		{"ARootDrivenBeamAsksWithTheDriversDobby", true, "driver", "driver"},
		{"ARootDrivenBeamWithNoDriverAsksWithThePrimes", true, "", "prime"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.LandingDobbyWorktree("b", tt.rootDriven, tt.driver, "prime"); got != tt.want {
				t.Errorf("LandingDobbyWorktree(b, %t, %q, prime) = %q; want %q", tt.rootDriven, tt.driver, got, tt.want)
			}
		})
	}
}

func TestLandingDobbyStartCommand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		worktree string
		want     string
	}{
		{"ThePrimesDobbyStartsAsRoot", "prime", "lym beam start root"},
		{"AnotherWorktreesDobbyStartsByName", "driver", "lym beam start driver"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.LandingDobbyStartCommand(tt.worktree, "prime"); got != tt.want {
				t.Errorf("LandingDobbyStartCommand(%q, prime) = %q; want %q", tt.worktree, got, tt.want)
			}
		})
	}
	if got, want := loomcore.BeamStartCommand("b"), "lym beam start b"; got != want {
		t.Errorf("BeamStartCommand(b) = %q; want %q", got, want)
	}
}
