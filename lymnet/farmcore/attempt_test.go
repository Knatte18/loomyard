// attempt_test.go covers what the end of a farm attempt makes of its tier run.

package farmcore_test

import (
	"testing"

	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestAttemptEndOf(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		facts farmcore.AttemptFacts
		want  farmcore.AttemptEnd
	}{
		{
			"AResultJudgesTheCodeWhateverEndedTheRunAfterIt",
			farmcore.AttemptFacts{Finished: true, DeadlinePassed: true, Cancelled: true, Failed: true},
			farmcore.EndVerdict,
		},
		{
			"AResultOfLowFreeSpaceJudgesNothingEvenWhenItRefuses",
			farmcore.AttemptFacts{Finished: true, LowFreeSpace: true, Refused: true},
			farmcore.EndLowFreeSpace,
		},
		{
			"AResultOfADamagedCacheJudgesNothingEvenWithItsWholeJUnitFile",
			farmcore.AttemptFacts{Finished: true, CacheFault: true, ResultsFile: true, ResultsWhole: true},
			farmcore.EndCacheFault,
		},
		{
			"ARefusalJudgesNothingBeforeItsResultsFileIsRead",
			farmcore.AttemptFacts{Finished: true, Refused: true, ResultsFile: true},
			farmcore.EndRefused,
		},
		{"AResultWhoseJUnitFileIsNotWholeJudgesNothing", farmcore.AttemptFacts{Finished: true, ResultsFile: true}, farmcore.EndNoResultsFile},
		{
			"AResultWithItsWholeJUnitFileJudgesTheCode",
			farmcore.AttemptFacts{Finished: true, ResultsFile: true, ResultsWhole: true},
			farmcore.EndVerdict,
		},
		{
			"APassedDeadlineJudgesNothingAheadOfACancelAndAnError",
			farmcore.AttemptFacts{DeadlinePassed: true, Cancelled: true, Failed: true},
			farmcore.EndDeadline,
		},
		{"ACancelledCallJudgesNothingAheadOfAnError", farmcore.AttemptFacts{Cancelled: true, Failed: true}, farmcore.EndCancelled},
		{"AnErrorWithNoResultFallsBackToThisMachine", farmcore.AttemptFacts{Failed: true}, farmcore.EndFallback},
		{"AnEndWithNoResultAndNoCauseJudgesNothing", farmcore.AttemptFacts{}, farmcore.EndNoResult},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := farmcore.AttemptEndOf(tt.facts); got != tt.want {
				t.Errorf("AttemptEndOf(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
