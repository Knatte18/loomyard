// codetipread_test.go tests how a transition's facts make a code-tip reading.

package fabriccore_test

import (
	"errors"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCodeTipFromTransition(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	boom := errors.New("boom")
	tests := []struct {
		name       string
		tip        string
		originTip  string
		machine    string
		machineErr error
		held       bool
		heldErr    error
		want       fabriclayout.CodeTipReading
		wantErr    error
		wantAsked  bool
	}{
		{name: "ANoTipTrailerReadsTheZeroReading", want: fabriclayout.CodeTipReading{}},
		{
			name: "ATipOriginHoldsIsNotMissing", tip: "t", originTip: "o", machine: "m", held: true,
			want: fabriclayout.CodeTipReading{Tip: "t", At: at, Machine: "m"}, wantAsked: true,
		},
		{
			name: "ATipOriginDoesNotHoldIsMissing", tip: "t", originTip: "o", machine: "m",
			want: fabriclayout.CodeTipReading{Tip: "t", At: at, Machine: "m", Missing: true}, wantAsked: true,
		},
		{
			name: "NoOriginTipIsMissingWithoutAskingAncestry", tip: "t", machine: "m",
			want: fabriclayout.CodeTipReading{Tip: "t", At: at, Machine: "m", Missing: true},
		},
		{name: "AMachineErrorIsReturned", tip: "t", originTip: "o", machineErr: boom, wantErr: boom},
		{name: "AnAncestryErrorIsReturned", tip: "t", originTip: "o", heldErr: boom, wantErr: boom, wantAsked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			asked := false
			got, err := fabriccore.CodeTipFromTransition(tt.tip, at, tt.originTip,
				func() (string, error) { return tt.machine, tt.machineErr },
				func() (bool, error) {
					asked = true
					return tt.held, tt.heldErr
				})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("CodeTipFromTransition() error = %v; want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("CodeTipFromTransition() = %+v; want %+v", got, tt.want)
			}
			if asked != tt.wantAsked {
				t.Errorf("CodeTipFromTransition() asked ancestry = %v; want %v", asked, tt.wantAsked)
			}
		})
	}
}
