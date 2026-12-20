// verifyflow_test.go drives the verify gate over real git, its verify run being the built `lym`.

package websterengine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// verifyRun is a rig whose webster run is done and whose gate command appends one line to runsFile per run.
type verifyRun struct {
	*webRig
	runsFile string
}

// newVerifyRun returns a verifyRun whose gate command then runs the shell fragment then, empty for a passing command.
func newVerifyRun(t *testing.T, then string) *verifyRun {
	t.Helper()
	r := &verifyRun{webRig: newWebRig(t), runsFile: filepath.ToSlash(filepath.Join(t.TempDir(), "runs"))}
	command := "echo run >> '" + r.runsFile + "'"
	if then != "" {
		command += "; " + then
	}
	r.setGateCommand(t, command)
	r.writeOutcome(t, "done")
	return r
}

// runs returns how often the gate command ran.
func (r *verifyRun) runs(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(r.runsFile)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

// gate builds the verify gate over the rig, accepting clean merges of parent; a nil parent accepts none.
func (r *verifyRun) gate(parent websterengine.ParentBranchFunc) (shuttleengine.Gate, *websterengine.VerifyGateNotes) {
	return websterengine.NewVerifyGate(r.geom, 3, nil, parent, nil, "", filepath.Join(r.geom.PromptsDir, "verify-fix.md"))
}

// arrive evaluates gate once and requires no error.
func arrive(t *testing.T, gate shuttleengine.Gate) shuttleengine.GateResult {
	t.Helper()
	res, err := gate()
	if err != nil {
		t.Fatalf("gate() error = %v", err)
	}
	return res
}

// afterDirtyArrival makes one dirty arrival, which records the pre-fix head.
// It then cleans the tree, lets move add the fixer's commits and arrives again.
func (r *verifyRun) afterDirtyArrival(t *testing.T, gate shuttleengine.Gate, move func()) shuttleengine.GateResult {
	t.Helper()
	loose := filepath.Join(r.root, "loose.txt")
	if err := os.WriteFile(loose, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	preFix := r.head(t)
	if res := arrive(t, gate); res.Passed || res.Terminal || !strings.Contains(res.Findings, "loose.txt") {
		t.Fatalf("gate() over a dirty tree = %+v; want a plain failure naming the path", res)
	}
	if got := r.load(t).PreFixHead; got != preFix {
		t.Errorf("PreFixHead = %q; want %q", got, preFix)
	}
	if n := r.runs(t); n != 0 {
		t.Errorf("the command ran %d time(s) over a dirty tree; want none", n)
	}
	if err := os.Remove(loose); err != nil {
		t.Fatal(err)
	}
	move()
	return arrive(t, gate)
}

// TestVerifyGateFlow is not parallel, nor are its steps: each puts the built `lym` first on the process-global PATH.
func TestVerifyGateFlow(t *testing.T) {
	tiergate.Require(t, 1)

	t.Run("dirty tree fails, then the clean tree passes and is recorded", func(t *testing.T) {
		r := newVerifyRun(t, "")
		r.save(t, &websterengine.State{})
		gate, _ := r.gate(nil)

		res := r.afterDirtyArrival(t, gate, func() {})

		if !res.Passed || r.runs(t) != 1 {
			t.Fatalf("gate() = %+v after %d run(s); want a pass after one", res, r.runs(t))
		}
		if st := r.load(t); st.PreFixHead != "" || st.FixedHead != "" {
			t.Errorf("state after the pass = pre-fix %q, fixed head %q; want both empty", st.PreFixHead, st.FixedHead)
		}
		if res := arrive(t, gate); !res.Passed || r.runs(t) != 1 {
			t.Errorf("gate() again = %+v after %d run(s); want the recorded tree passed without a run", res, r.runs(t))
		}
	})

	t.Run("a failure that passes on rerun is flaky", func(t *testing.T) {
		failed := filepath.ToSlash(filepath.Join(t.TempDir(), "failed-once"))
		r := newVerifyRun(t, "[ -e '"+failed+"' ] || { : > '"+failed+"'; exit 1; }")
		summary := summaryparser.Path(r.geom.WebsterDir)
		if err := os.WriteFile(summary, []byte("# Summary\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		waits := 0
		r.geom.VerifyHold = &verifytree.PauseHold{
			PastGrace: func() bool { return false },
			Wait: func(context.Context, func()) error {
				waits++
				return nil
			},
			Poll: time.Hour,
		}
		gate, notes := r.gate(nil)

		res := arrive(t, gate)

		if !res.Passed || r.runs(t) != 2 || waits != 2 {
			t.Fatalf("gate() = %+v after %d run(s) and %d hold(s); want a pass on the rerun, held before each", res, r.runs(t), waits)
		}
		warnings, err := notes.Apply(r.geom.WebsterDir)
		if err != nil || len(warnings) == 0 {
			t.Fatalf("Apply() = %q, %v; want the flaky warning", warnings, err)
		}
		data, err := os.ReadFile(summary)
		if err != nil || !strings.Contains(string(data), "## Integration suite triage") {
			t.Errorf("summary.md = %q, %v; want the triage section appended", data, err)
		}
	})

	t.Run("a failing verify writes its report and goes cold with no fix commit", func(t *testing.T) {
		r := newVerifyRun(t, "exit 1")
		r.save(t, &websterengine.State{})
		gate, _ := r.gate(nil)

		for i, fixer := range []string{websterengine.FixerFork, websterengine.FixerCold} {
			res := arrive(t, gate)

			if res.Passed || res.Terminal || r.runs(t) != 2*(i+1) {
				t.Fatalf("gate() = %+v after %d run(s); want a plain failure after a run and its rerun", res, r.runs(t))
			}
			report, err := websterengine.ReadVerifyGateReport(websterengine.VerifyGateReportPath(r.geom.ReportsDir))
			if err != nil || report.Attempt != i+1 || report.Fixer != fixer {
				t.Errorf("verify-gate report = %+v, %v; want attempt %d with fixer %q", report, err, i+1, fixer)
			}
		}
	})

	t.Run("a merge other than a clean parent merge above the fix base fails Terminal", func(t *testing.T) {
		r := newVerifyRun(t, "")
		r.save(t, &websterengine.State{})
		gate, _ := r.gate(r.parentBranch)

		res := r.afterDirtyArrival(t, gate, func() { r.mergeSide(t, "unrelated") })

		if res.Passed || !res.Terminal || r.runs(t) != 0 {
			t.Errorf("gate() = %+v after %d run(s); want a Terminal failure without a run", res, r.runs(t))
		}
	})

	t.Run("a clean parent merge above the fix base passes", func(t *testing.T) {
		r := newVerifyRun(t, "")
		r.save(t, &websterengine.State{})
		gate, _ := r.gate(r.parentBranch)

		res := r.afterDirtyArrival(t, gate, func() {
			r.commit(t, "fix.txt", "fix", "fix")
			r.mergeParent(t, "parent.txt")
		})

		if !res.Passed || r.runs(t) != 1 {
			t.Errorf("gate() = %+v after %d run(s); want a pass", res, r.runs(t))
		}
		if st := r.load(t); st.FixedHead != r.head(t) {
			t.Errorf("FixedHead = %q; want HEAD %q", st.FixedHead, r.head(t))
		}
	})

	t.Run("a gate with no parent branch accepts no merge", func(t *testing.T) {
		r := newVerifyRun(t, "")
		r.save(t, &websterengine.State{})
		gate, _ := r.gate(nil)

		res := r.afterDirtyArrival(t, gate, func() { r.mergeParent(t, "parent.txt") })

		if res.Passed || !res.Terminal {
			t.Errorf("gate() = %+v; want a Terminal failure", res)
		}
	})

	earlierRuns := []struct {
		name string
		// batchAbove records a batch head above the persisted pre-fix head.
		batchAbove bool
		// rejectedMergeAbove merges a branch that is not the parent above the persisted pre-fix head.
		rejectedMergeAbove bool
	}{
		{name: "an earlier run's pre-fix head is taken over"},
		{name: "an earlier run's pre-fix head below a batch head is dropped", batchAbove: true},
		{name: "an earlier run's pre-fix head below a rejected merge is dropped", rejectedMergeAbove: true},
	}
	for _, tt := range earlierRuns {
		t.Run(tt.name, func(t *testing.T) {
			r := newVerifyRun(t, "")
			preFix := r.head(t)
			head := r.commit(t, "fix.txt", "fix", "fix")
			if tt.rejectedMergeAbove {
				r.mergeSide(t, "unrelated")
			}
			st := &websterengine.State{PreFixHead: preFix}
			if tt.batchAbove {
				st.Batches = map[int]*websterengine.BatchState{1: {
					Slug: "one", StartSHA: preFix, Terminal: true, Status: websterengine.DigestStatusDone,
					Digest: &websterengine.Digest{HeadSHA: head},
				}}
			}
			r.save(t, st)
			gate, _ := r.gate(nil)

			if res := arrive(t, gate); !res.Passed {
				t.Fatalf("gate() = %+v; want a pass", res)
			}

			wantBase, wantHead := preFix, head
			if tt.batchAbove || tt.rejectedMergeAbove {
				wantBase, wantHead = "", ""
			}
			if got := r.load(t); got.FixedBase != wantBase || got.FixedHead != wantHead {
				t.Errorf("FixedBase, FixedHead = %q, %q; want %q, %q", got.FixedBase, got.FixedHead, wantBase, wantHead)
			}
		})
	}
}
