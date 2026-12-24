// wiringseams_test.go covers how a status read is classified,
// and which recipe rows make a finished run's board entry a Sketch.

package loomcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestClassifyStatusRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name                   string
		failed, missing, found bool
		want                   loomcore.StatusRead
	}{
		{"AFileThatWasRead", false, false, true, loomcore.StatusReadPresent},
		{"NoFileAndNoError", false, false, false, loomcore.StatusReadAbsent},
		{"ARunDirectoryNotYetCreatedIsAnAbsentFile", true, true, false, loomcore.StatusReadAbsent},
		{"AnyOtherErrorFailsTheRead", true, false, false, loomcore.StatusReadFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.ClassifyStatusRead(tt.failed, tt.missing, tt.found); got != tt.want {
				t.Errorf("ClassifyStatusRead(%t, %t, %t) = %d; want %d", tt.failed, tt.missing, tt.found, got, tt.want)
			}
		})
	}
}

func TestFinishesAsSketch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name                       string
		hasFinalize, hasRaddleFile bool
		want                       bool
	}{
		{"ARecipeWithNeitherRowLandsNothing", false, false, true},
		{"AFinalizeRowLandsAndMarksTheEntryDone", true, false, false},
		{"ARaddleFileRowEndsTheEntryDoneItself", false, true, false},
		{"BothRowsLeaveTheEntryDone", true, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.FinishesAsSketch(tt.hasFinalize, tt.hasRaddleFile); got != tt.want {
				t.Errorf("FinishesAsSketch(%t, %t) = %t; want %t", tt.hasFinalize, tt.hasRaddleFile, got, tt.want)
			}
		})
	}
}
