// bracketflow_test.go drives the batch bracket through the cobra verbs over real git:
// begin-batch, recover-batch's re-check path and accept-audit.

package webstercli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// bracketDroppableTarget is the Create target of the re-check's plan, which no commit lands.
const bracketDroppableTarget = "plan:internal/foo#NeverLanded"

// oneCardPlan is a plan of one card that names base.txt.
func oneCardPlan() plankit.Plan {
	return plankit.Plan{
		Approved: true,
		Language: "go",
		Cards: []plankit.Card{
			{Number: 1, Slug: "json-flag", Summary: "add the json flag", Intent: "placeholder card.", Groups: []plankit.Group{{Label: "Prosa", Targets: []string{"base.txt"}}}},
		},
	}
}

// recordsSubject returns the subject of the pair's records HEAD commit.
func (r *cliRig) recordsSubject(t *testing.T) string {
	t.Helper()
	return gitkit.Git(t, fabricengine.RecordsWorktree(r.loc), "log", "-1", "--format=%s")
}

// state returns the run's state.json.
func (r *cliRig) state(t *testing.T) *websterengine.State {
	t.Helper()
	st, err := websterengine.LoadState(r.cli.geom.WebsterDir, r.cli.geom.ScratchDir)
	if err != nil || st == nil {
		t.Fatalf("LoadState() = %v, %v; want the run's state", st, err)
	}
	return st
}

// save writes st as the run's state.json.
func (r *cliRig) save(t *testing.T, st *websterengine.State) {
	t.Helper()
	if err := websterengine.SaveState(r.cli.geom.WebsterDir, r.cli.geom.ScratchDir, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
}

// requireKeys fails unless envelope holds ok set to want and every one of keys.
func requireKeys(t *testing.T, envelope map[string]any, want bool, keys ...string) {
	t.Helper()
	if envelope["ok"] != want {
		t.Fatalf("envelope = %v; want ok %v", envelope, want)
	}
	for _, key := range keys {
		if _, has := envelope[key]; !has {
			t.Errorf("envelope = %v; want the key %q", envelope, key)
		}
	}
}

func TestBracketVerbsFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("begin-batch refuses with no run, then begins and commits the batch", func(t *testing.T) {
		t.Parallel()
		r := newCLIRig(t)
		r.setConfig(t, "gate", "tiers.tier0", `{command: "true", timeout_min: 1, counter: go-json}`)
		head := r.commit(t, "base.txt", "base", "base")
		plankit.Write(t, r.cli.geom.PlanDir, oneCardPlan())

		requireKeys(t, r.run(t, "begin-batch", "1"), false)
		if st, err := websterengine.LoadState(r.cli.geom.WebsterDir, r.cli.geom.ScratchDir); st != nil || err != nil {
			t.Fatalf("LoadState() after a refused begin = %v, %v; want no run", st, err)
		}
		r.seedRun(t, oneCardPlan())
		envelope := r.run(t, "begin-batch", "1")

		requireKeys(t, envelope, true, "batch", "prompt_path", "start_sha", "warnings", "advisories")
		if _, has := envelope["model"]; has || envelope["batch"] != "01-json-flag" || envelope["start_sha"] != head {
			t.Errorf("envelope = %v; want batch 01-json-flag started at %s and no model", envelope, head)
		}
		if bs := r.state(t).Batches[1]; bs == nil || bs.Kind != "fork" || bs.StartSHA != head {
			t.Errorf("batch 1 = %+v; want a fork record started at %s", bs, head)
		}
		if got := r.recordsSubject(t); got != "webster: begin-batch 01-json-flag" {
			t.Errorf("records HEAD subject = %q; want the begin-batch commit", got)
		}
	})

	t.Run("recover-batch records a batch done once its done-check cause is gone", func(t *testing.T) {
		t.Parallel()
		r := newCLIRig(t)
		r.setConfig(t, "gate", "tiers.tier0", `{command: "true", timeout_min: 1, counter: go-json}`)
		r.commit(t, "go.mod", "module example.com/rig\n\ngo 1.24\n", "module")
		r.commit(t, "internal/foo/impl.go", "package foo\n", "package foo")
		r.seedRun(t, plankit.Plan{
			Approved: true,
			Language: "go",
			Cards: []plankit.Card{
				{Number: 1, Slug: "json-flag", Summary: "add the json flag", Intent: "placeholder card.", Groups: []plankit.Group{{Label: "Create", Targets: []string{bracketDroppableTarget + "` -> `func NeverLanded()"}}}},
			},
		})
		requireKeys(t, r.run(t, "begin-batch", "1"), true)
		failedAt := r.commit(t, "internal/foo/other.go", "package foo\n", "batch work")

		const archived = "01-json-flag-failed.yaml"
		report := &websterengine.Report{Status: websterengine.ReportStatusOK, HeadSHA: failedAt}
		if err := websterengine.WriteReport(filepath.Join(r.cli.geom.ReportsDir, archived), report); err != nil {
			t.Fatalf("WriteReport: %v", err)
		}
		st := r.state(t)
		bs := st.Batches[1]
		bs.MarkTerminal(websterengine.DigestStatusFailed, time.Now())
		bs.Digest = &websterengine.Digest{Batch: "01-json-flag", Status: websterengine.DigestStatusFailed, HeadSHA: failedAt}
		bs.DoneCheckReport = archived
		st.CurrentBatch = 0
		r.save(t, st)
		record := r.cli.geom.DecisionRecordPath
		if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
			t.Fatal(err)
		}
		text := "## Decisions\n\n### Added after Discussion (parent, 2026-11-21): Drop it\n\nDecision: drop it.\nRationale: unneeded.\nDrops Create: `" + bracketDroppableTarget + "`\n"
		if err := os.WriteFile(record, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}

		envelope := r.run(t, "recover-batch", "1")

		requireKeys(t, envelope, true, "recovery_retry", "recoveries", "warnings")
		if envelope["rechecked"] != true || envelope["status"] != websterengine.DigestStatusDone || envelope["recoveries"] != float64(0) {
			t.Errorf("envelope = %v; want the batch re-checked done with no recovery", envelope)
		}
		if got := r.state(t).Batches[1]; got.Status != websterengine.DigestStatusDone || got.Recoveries != 0 {
			t.Errorf("batch 1 = %+v; want done with no recovery spent", got)
		}
		if got := r.recordsSubject(t); got != "webster: recover-batch 01-json-flag rechecked done" {
			t.Errorf("records HEAD subject = %q; want the re-check's commit", got)
		}
	})

	t.Run("accept-audit accepts once and refuses a differing path", func(t *testing.T) {
		t.Parallel()
		r := newCLIRig(t)
		start := r.commit(t, ".gitignore", "ignored.log\n", "ignore")
		st := r.seedRun(t, oneCardPlan())
		head := r.commit(t, "tracked.txt", "x", "add tracked")
		st.Batches = map[int]*websterengine.BatchState{1: {
			Slug: "json-flag", StartSHA: start, Terminal: true, Status: websterengine.DigestStatusDone,
			Digest: &websterengine.Digest{Status: websterengine.DigestStatusDone, HeadSHA: head},
		}}
		pending := []websterengine.PendingAuditFinding{{ID: "f1", Class: "parent-write", Detail: "d", Paths: []string{"tracked.txt"}}}
		st.PendingAuditFindings = pending
		r.save(t, st)

		envelope := r.run(t, "accept-audit")

		requireKeys(t, envelope, true, "accepted")
		if accepted, _ := envelope["accepted"].([]any); len(accepted) != 1 {
			t.Errorf("accepted = %v; want the one finding", envelope["accepted"])
		}
		if got := r.state(t).PendingAuditFindings; len(got) != 0 {
			t.Errorf("PendingAuditFindings = %v; want none", got)
		}
		if got := r.recordsSubject(t); got != "webster: accept-audit" {
			t.Errorf("records HEAD subject = %q; want the accept-audit commit", got)
		}

		envelope = r.run(t, "accept-audit")
		requireKeys(t, envelope, true, "accepted")
		if accepted, _ := envelope["accepted"].([]any); len(accepted) != 0 {
			t.Errorf("accepted on the second call = %v; want none", envelope["accepted"])
		}

		st = r.state(t)
		st.PendingAuditFindings = pending
		r.save(t, st)
		if err := os.WriteFile(filepath.Join(r.root, "tracked.txt"), []byte("edited"), 0o644); err != nil {
			t.Fatal(err)
		}
		requireKeys(t, r.run(t, "accept-audit"), false)
		if got := r.state(t).PendingAuditFindings; len(got) != 1 {
			t.Errorf("PendingAuditFindings after a refusal = %v; want the finding kept", got)
		}
	})
}
