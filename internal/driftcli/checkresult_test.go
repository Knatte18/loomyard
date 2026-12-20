// checkresult_test.go — tier 0 test for the result `lym drift check` prints.
// Its verdict must agree with the drift gate's.

package driftcli

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCheckResult covers the verdict, the skip and the faults the check prints for a report.
// `would_pass` names the verdict the drift gate would reach on the same report.
func TestCheckResult(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	unexpected := []driftengine.ClassifiedCell{{Cell: driftengine.Cell{Case: "a.txt", Kind: driftengine.CellChanged}}}
	tests := []struct {
		name        string
		report      driftengine.CheckReport
		wantPass    bool
		wantSkipped string
		wantFaults  map[string]string
	}{
		{"AnUnexpectedCellFails", driftengine.CheckReport{Cells: unexpected}, false, "", map[string]string{}},
		{"AnUnexpectedCellBesideARecordsFaultFails", driftengine.CheckReport{RecordsFault: "records differ", Cells: unexpected}, false, "", map[string]string{"records": "records differ"}},
		{"AnUnexpectedCellBesideASealFaultFails", driftengine.CheckReport{SealFault: "seal edited", Cells: unexpected}, false, "", map[string]string{"seal": "seal edited"}},
		{"ACaptureFaultBesideASealFaultFails", driftengine.CheckReport{SealFault: "seal edited", CaptureFault: "capture failed"}, false, "", map[string]string{"seal": "seal edited", "capture": "capture failed"}},
		{"AnUnexpectedCellBesideABaselineFaultPasses", driftengine.CheckReport{BaselineFault: "baseline edited", Cells: unexpected}, true, "", map[string]string{"baseline": "baseline edited"}},
		{"AnUnexpectedCellUnderASkipPasses", driftengine.CheckReport{Skip: "scope off", Cells: unexpected}, true, "scope off", map[string]string{}},
		{"ARecordsFaultAlonePasses", driftengine.CheckReport{RecordsFault: "records differ"}, true, "", map[string]string{"records": "records differ"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := checkResult(tt.report)
			if got["would_pass"] != tt.wantPass {
				t.Errorf("checkResult(%+v) would_pass = %v; want %v", tt.report, got["would_pass"], tt.wantPass)
			}
			if got["skipped"] != tt.wantSkipped {
				t.Errorf("checkResult(%+v) skipped = %q; want %q", tt.report, got["skipped"], tt.wantSkipped)
			}
			if !reflect.DeepEqual(got["faults"], tt.wantFaults) {
				t.Errorf("checkResult(%+v) faults = %v; want %v", tt.report, got["faults"], tt.wantFaults)
			}
		})
	}
}
