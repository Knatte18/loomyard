// parentreview_integration_test.go proves the tracked copies of the parent-review ask record match the live files.
// It covers a write by a second process.

package burlerengine_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestParentAsks_KeptCopiesAcrossProcesses verifies a write by another process leaves the copies equal to the live files.
// This process records an ask and answers it, then records a second ask that the re-executed test binary expires.
func TestParentAsks_KeptCopiesAcrossProcesses(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	anchor := t.TempDir()
	files := burlerengine.ParentReviewFilesOf(anchor)
	if _, err := burlerengine.RecordParentAsk(files, liveParentAsk); err != nil {
		t.Fatalf("RecordParentAsk() first ask error = %v", err)
	}
	if _, err := burlerengine.AnswerParentAsk(files, 1, parentAskBase, twoParentFindings); err != nil {
		t.Fatalf("AnswerParentAsk() error = %v", err)
	}
	if _, err := burlerengine.RecordParentAsk(files, liveParentAsk); err != nil {
		t.Fatalf("RecordParentAsk() second ask error = %v", err)
	}

	child := execkit.Command(os.Args[0])
	child.Env = append(os.Environ(), burlerengine.ExpireParentAskAnchorEnv+"="+anchor)
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("the second process failed: %v\n%s", err, output)
	}

	live, found, err := burlerengine.ReadParentAsks(files)
	if err != nil || !found {
		t.Fatalf("ReadParentAsks() = found %v, error %v; want the record", found, err)
	}
	if latest, _ := live.Latest(); latest.Number != 2 || latest.State != burlerengine.ParentAskTimeout {
		t.Fatalf("latest ask = %+v; want ask 2 expired by the second process", latest)
	}
	data, err := os.ReadFile(filepath.Join(files.Kept, "asks.json"))
	if err != nil {
		t.Fatalf("read the record copy: %v", err)
	}
	var kept burlerengine.ParentAskRecord
	if err := json.Unmarshal(data, &kept); err != nil {
		t.Fatalf("decode the record copy: %v", err)
	}
	if !reflect.DeepEqual(kept, live) {
		t.Errorf("record copy = %+v; want the live record %+v", kept, live)
	}
	wantReport, err := os.ReadFile(files.ReportPath(1))
	if err != nil {
		t.Fatalf("read the live report: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(files.Kept, "ask-1.report.yaml")); err != nil || string(got) != string(wantReport) {
		t.Errorf("report copy = %q, %v; want the live report %q", got, err, wantReport)
	}
}
