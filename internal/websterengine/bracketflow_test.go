// bracketflow_test.go drives the batch bracket over real git:
// begin-batch, the failed-batch re-check, accept-audit and the severity of an audit finding.

package websterengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// bracketMissingTarget is the Create target of the re-check's plan, which no commit lands.
const bracketMissingTarget = "plan:internal/foo#NeverLanded"

// fabricEntry is an Uncheckable entry as record-batch writes it for a pathless fabric reference.
const fabricEntry = "fabric-reference: ran a fabric-referencing command (\"go run ./tools/tokencount -history ../x-records\")"

// readOnlyEntry is the Uncheckable entry record-batch writes for a pathless fabric reference by the command cmd.
func readOnlyEntry(cmd string) string {
	return "fabric-reference: ran a fabric-referencing command (" + strconv.Quote(cmd) + ")"
}

// bracketPlan is a one-card plan whose card names base.txt.
func bracketPlan() plankit.Plan {
	return plankit.Plan{
		Approved: true,
		Language: "go",
		Cards: []plankit.Card{
			{Number: 1, Slug: "json-flag", Summary: "add the json flag", Intent: "placeholder card.", Groups: []plankit.Group{{Label: "Prosa", Targets: []string{"base.txt"}}}},
		},
	}
}

// beginDeps declares the gate tier and the stencils begin-batch reads.
// It returns begin-batch's dependencies over st and the plan on disk.
func beginDeps(t *testing.T, r *webRig, st *websterengine.State) websterengine.BeginDeps {
	t.Helper()
	r.declareGateTier(t, "true")
	stencilkit.SeedInto(t, r.geom.StencilsDir)
	gate, err := r.geom.GateConfig()
	if err != nil {
		t.Fatalf("GateConfig: %v", err)
	}
	plan, batches := r.parsedPlan(t)
	return websterengine.BeginDeps{
		Engine:  "claude",
		Plan:    plan,
		Batches: batches,
		State:   st,
		Config:  websterengine.Config{SelfFixCap: 2},
		Gate:    gate,
		Geom:    r.geom,
	}
}

// bracketBegin begins batch 1 over st and saves it.
func bracketBegin(t *testing.T, r *webRig, st *websterengine.State) *websterengine.BeginResult {
	t.Helper()
	result, err := websterengine.BeginBatch(beginDeps(t, r, st), 1)
	if err != nil {
		t.Fatalf("BeginBatch(1) error = %v", err)
	}
	r.save(t, st)
	return result
}

// failedOnDoneCheckRun begins batch 1 of a plan whose Create target never lands and commits the batch's work.
// It then records the batch failed on that done-check with its OK report kept.
// It returns the run's state and the commit the batch failed at.
func failedOnDoneCheckRun(t *testing.T) (r *webRig, st *websterengine.State, failedAt string) {
	t.Helper()
	r = newWebRig(t)
	r.commit(t, "go.mod", "module example.com/rig\n\ngo 1.24\n", "module")
	r.commit(t, "internal/foo/impl.go", "package foo\n", "package foo")
	st = r.seedRun(t, plankit.Plan{
		Approved: true,
		Language: "go",
		Cards: []plankit.Card{
			{Number: 1, Slug: "json-flag", Summary: "add the json flag", Intent: "placeholder card.", Groups: []plankit.Group{{Label: "Create", Targets: []string{bracketMissingTarget + "` -> `func NeverLanded()"}}}},
		},
	})
	bracketBegin(t, r, st)
	failedAt = r.commit(t, "internal/foo/other.go", "package foo\n", "batch work")

	const archived = "01-json-flag-failed.yaml"
	if err := websterengine.WriteReport(filepath.Join(r.geom.ReportsDir, archived), &websterengine.Report{Status: websterengine.ReportStatusOK, HeadSHA: failedAt}); err != nil {
		t.Fatalf("WriteReport: %v", err)
	}
	bs := st.Batches[1]
	bs.MarkTerminal(websterengine.DigestStatusFailed, time.Now())
	bs.Digest = &websterengine.Digest{Batch: "01-json-flag", Status: websterengine.DigestStatusFailed, HeadSHA: failedAt}
	bs.DoneCheckReport = archived
	st.CurrentBatch = 0
	r.save(t, st)
	return r, st, failedAt
}

// dropMissingTarget records the parent's decision dropping bracketMissingTarget.
func dropMissingTarget(t *testing.T, r *webRig) {
	t.Helper()
	text := "## Decisions\n\n### Added after Discussion (parent, 2026-11-21): Drop it\n\nDecision: drop it.\nRationale: unneeded.\nDrops Create: `" + bracketMissingTarget + "`\n"
	if err := os.MkdirAll(filepath.Dir(r.geom.DecisionRecordPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.geom.DecisionRecordPath, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// recheck runs the failed-batch re-check of batch 1 as recover-batch wires it.
func recheck(t *testing.T, r *webRig, st *websterengine.State) (*websterengine.Digest, []string, error) {
	t.Helper()
	plan, batches := r.parsedPlan(t)
	return websterengine.RecheckFailedBatch(websterengine.RecoverDeps{Plan: plan, Batches: batches, State: st, Geom: r.geom, ParentBranch: r.parentBranch}, 1)
}

// auditRun is a rig whose run landed batch 1 from start to head, where head adds tracked.txt.
func auditRun(t *testing.T) (r *webRig, st *websterengine.State, start, head string) {
	t.Helper()
	r = newWebRig(t)
	start = r.commit(t, ".gitignore", "ignored.log\n", "ignore")
	st = r.seedRun(t, bracketPlan())
	head = r.commit(t, "tracked.txt", "x", "add tracked")
	st.Batches = map[int]*websterengine.BatchState{1: {
		Slug: "json-flag", StartSHA: start, Terminal: true, Status: websterengine.DigestStatusDone,
		Digest: &websterengine.Digest{Status: websterengine.DigestStatusDone, HeadSHA: head},
	}}
	return r, st, start, head
}

// pend seeds one pending audit finding naming path.
func pend(st *websterengine.State, path string) {
	st.PendingAuditFindings = []websterengine.PendingAuditFinding{{ID: "f1", Class: "parent-write", Detail: "d", Paths: []string{path}}}
}

// wantAccept runs accept-audit over the one pending finding and requires it cleared when accepted, and kept when refused.
func wantAccept(t *testing.T, r *webRig, st *websterengine.State, accepted bool) {
	t.Helper()
	got, _, err := websterengine.AcceptPendingAudit(nil, st, r.geom, r.parentBranch)
	if accepted {
		if err != nil || len(got) != 1 || len(st.PendingAuditFindings) != 0 {
			t.Errorf("AcceptPendingAudit() = %v, %v, pending %v; want the finding cleared", got, err, st.PendingAuditFindings)
		}
		return
	}
	if !errors.Is(err, websterengine.ErrAuditNotAcceptable) {
		t.Errorf("AcceptPendingAudit() error = %v; want ErrAuditNotAcceptable", err)
	}
	if len(st.PendingAuditFindings) != 1 {
		t.Errorf("PendingAuditFindings = %v; want unchanged", st.PendingAuditFindings)
	}
}

func TestBracketFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("begin records the real HEAD as the start", func(t *testing.T) {
		t.Parallel()
		r := newWebRig(t)
		head := r.commit(t, "base.txt", "base", "base")
		st := r.seedRun(t, bracketPlan())
		st.MasterSessionID, st.MasterEngine = "master-session", "claude"

		result := bracketBegin(t, r, st)

		if result.StartSHA != head {
			t.Errorf("BeginBatch() StartSHA = %s; want HEAD %s", result.StartSHA, head)
		}
		saved := r.load(t)
		bs := saved.Batches[1]
		if saved.CurrentBatch != 1 || bs == nil || bs.StartSHA != head {
			t.Fatalf("state = current %d, batch %+v; want batch 1 begun at %s", saved.CurrentBatch, bs, head)
		}
		if bs.Kind != "fork" || bs.SessionID != "master-session" || bs.Engine != "claude" || bs.SpawnedAt == "" || !slices.Equal(bs.Cards, []string{"01-json-flag"}) {
			t.Errorf("batch = %+v; want a spawned fork record of card 01-json-flag under the Master's session and engine", bs)
		}
		if _, err := os.Stat(result.PromptPath); err != nil {
			t.Errorf("fork prompt: %v", err)
		}
		if _, err := os.Stat(r.geom.ReportsDir); err != nil {
			t.Errorf("reports dir: %v", err)
		}
	})

	t.Run("begin refuses without touching the batch's record", func(t *testing.T) {
		t.Parallel()
		r := newWebRig(t)
		r.commit(t, "base.txt", "base", "base")
		st := r.seedRun(t, bracketPlan())
		refused := func(deps websterengine.BeginDeps, number int, wantIs error, wantVerb string) {
			t.Helper()
			recorded := st.Batches[number]
			_, err := websterengine.BeginBatch(deps, number)
			if err == nil || (wantIs != nil && !errors.Is(err, wantIs)) || !strings.Contains(err.Error(), wantVerb) {
				t.Errorf("BeginBatch(%d) error = %v; want a refusal wrapping %v and naming %q", number, err, wantIs, wantVerb)
			}
			if st.Batches[number] != recorded {
				t.Errorf("a refused begin replaced the record %+v with %+v", recorded, st.Batches[number])
			}
		}

		refused(beginDeps(t, r, st), 99, nil, "lym webster status")
		deps := beginDeps(t, r, st)
		deps.Batches[0].Cards[0].Pairs = []planparser.MovePair{{Old: "sub#Foo", New: "plan:sub#Bar"}}
		refused(deps, 1, websterengine.ErrRenameToolMissing, "lym config language")
		deps = beginDeps(t, r, st)
		deps.Gate.Gates["batch"] = gateslot.GateKey{Tiers: []int{7}, Scope: "card"}
		refused(deps, 1, nil, "lym config gate")
		fingerprint := st.PlanFingerprint
		st.PlanFingerprint = strings.Repeat("0", 64)
		refused(beginDeps(t, r, st), 1, websterengine.ErrFingerprintMismatch, "lym webster reset --to start")
		st.PlanFingerprint = fingerprint
		if prompts, err := filepath.Glob(filepath.Join(r.geom.PromptsDir, "*")); err != nil || len(prompts) != 0 {
			t.Errorf("prompts after refused begins = %v, %v; want none", prompts, err)
		}

		report := filepath.Join(r.geom.ReportsDir, websterengine.ReportFileName(1, "json-flag"))
		if err := os.MkdirAll(r.geom.ReportsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := websterengine.WriteReport(report, &websterengine.Report{Status: websterengine.ReportStatusOK, HeadSHA: r.head(t)}); err != nil {
			t.Fatal(err)
		}
		const recovery = "lym webster recover-batch 1"
		records := []struct {
			record   websterengine.BatchState
			wantIs   error
			wantVerb string
		}{
			{websterengine.BatchState{Kind: "fork", Terminal: true, Status: websterengine.DigestStatusDone}, nil, "way forward"},
			{websterengine.BatchState{Kind: "fork"}, nil, "lym webster record-batch 1"},
			{websterengine.BatchState{Kind: "recovery"}, nil, recovery},
			{websterengine.BatchState{Kind: "fork", Terminal: true, Status: websterengine.DigestStatusStuck}, nil, recovery},
			{websterengine.BatchState{Kind: "recovery", Terminal: true, Status: websterengine.DigestStatusDead, Recoveries: 1}, nil, "end the run stuck naming the batch"},
			{websterengine.BatchState{Kind: "recovery", Terminal: true, Status: websterengine.DigestStatusDead, Recoveries: websterengine.MaxRecoveries},
				websterengine.ErrRecoveryExhausted, "lym webster reset --to batch-start --batch 01"},
		}
		for _, row := range records {
			row.record.Slug = "json-flag"
			st.Batches = map[int]*websterengine.BatchState{1: &row.record}
			refused(beginDeps(t, r, st), 1, row.wantIs, row.wantVerb)
		}

		st.Batches = nil
		result, err := websterengine.BeginBatch(beginDeps(t, r, st), 1)
		if err != nil || result.ArchivedReport == "" {
			t.Fatalf("BeginBatch(1) over a report with no record = %+v, %v; want the report archived", result, err)
		}
		if _, err := os.Stat(report); !os.IsNotExist(err) {
			t.Errorf("stat(report) = %v; want it archived away", err)
		}
	})

	t.Run("begin keeps the record of the attempt it resumes", func(t *testing.T) {
		t.Parallel()
		r := newWebRig(t)
		r.commit(t, "go.mod", "module example.com/rig\n\ngo 1.24\n", "module")
		start := r.commit(t, "internal/foo/impl.go", "package foo\n\nfunc Existing() {}\n", "package foo")
		st := r.seedRun(t, plankit.Plan{
			Approved: true,
			Language: "go",
			Cards: []plankit.Card{
				{Number: 1, Slug: "json-flag", Summary: "create the file", Groups: []plankit.Group{{Label: "Create", Targets: []string{"internal/foo/new.go#", "internal/brandnew#Thing"}}}},
				{Number: 2, Slug: "list-tests", Summary: "use the file", Groups: []plankit.Group{{Label: "Edit", Targets: []string{"internal/foo#Existing"}}}, Uses: []string{"internal/foo/new.go#"}, ImpactSummary: "one symbol."},
			},
		})

		if result := bracketBegin(t, r, st); len(result.Advisories) == 0 {
			t.Error("BeginBatch() advisories are empty; want the new unit named")
		}
		// The created file has not landed, so a second begin must keep it forthcoming for card 2.
		bracketBegin(t, r, st)
		r.commit(t, "internal/foo/new.go", "package foo\n", "create new.go")

		earlier := websterengine.ReportSignatureChange{Target: "internal/foo#Earlier", Built: "()"}
		answer := websterengine.ParentAnswer{Need: "which flag?", Answer: "the old one"}
		warning := websterengine.AuditWarning{Identity: "s/parent:named-spawn:1", Class: "named-spawn", Detail: "spawned x"}
		bs := st.Batches[1]
		bs.Status = websterengine.DigestStatusWaiting
		bs.Digest = &websterengine.Digest{
			Status:           websterengine.DigestStatusWaiting,
			SignatureChanges: []websterengine.ReportSignatureChange{earlier},
			BatchGate:        &websterengine.ReportBatchGate{Result: websterengine.BatchGateResultFailed, Unrelated: []string{"pkg TestX: a timeout"}},
		}
		bs.Recoveries, bs.RecoverySessions, bs.RecoveryStartSHA = 1, []string{"r1"}, start
		bs.RecoveryEngines = map[string]string{"r1": "claude"}
		bs.ParentAnswers = []websterengine.ParentAnswer{answer}
		bs.AuditWarnings = []websterengine.AuditWarning{warning}
		bs.ForkTranscripts, bs.BracketTranscripts = []string{"subagents/f1.jsonl"}, []string{"subagents/f1.jsonl"}

		bracketBegin(t, r, st)

		got := st.Batches[1]
		if got.StartSHA != start || got.Terminal || got.Status != "" || got.Digest != nil || got.Recoveries != 1 || got.RecoveryStartSHA != start {
			t.Errorf("batch = %+v; want it in flight again from %s with its recovery count", got, start)
		}
		if !slices.Equal(got.RecoverySessions, []string{"r1"}) || got.RecoveryEngines["r1"] != "claude" || !slices.Equal(got.ParentAnswers, []websterengine.ParentAnswer{answer}) {
			t.Errorf("batch = %+v; want the recovery sessions, engines and parent answers carried", got)
		}
		if !slices.Equal(got.AuditWarnings, []websterengine.AuditWarning{warning}) || !slices.Equal(got.ForkTranscripts, []string{"subagents/f1.jsonl"}) || len(got.BracketTranscripts) != 0 {
			t.Errorf("batch = %+v; want the warnings and transcripts carried and the bracket list empty", got)
		}
		if !slices.Equal(got.EarlierSignatureChanges, []websterengine.ReportSignatureChange{earlier}) || len(got.EarlierBatchGates) != 1 {
			t.Errorf("batch = %+v; want the waiting attempt's signature changes and batch gate carried", got)
		}
	})

	t.Run("begin refuses a plan the tree contradicts and keeps its own rewrite of it", func(t *testing.T) {
		t.Parallel()
		r := newWebRig(t)
		r.commit(t, "go.mod", "module example.com/rig\n\ngo 1.24\n", "module")
		r.commit(t, "internal/foo/impl.go", "package foo\n", "package foo")
		st := r.seedRun(t, plankit.Plan{
			Approved: true,
			Language: "go",
			Cards: []plankit.Card{
				{Number: 1, Slug: "json-flag", Summary: "declare a draft handle", Groups: []plankit.Group{{Label: "Create", Targets: []string{"plan:internal/foo#Barr` -> `func Bar()"}}}},
				{Number: 2, Slug: "list-tests", Summary: "edit a missing symbol", Groups: []plankit.Group{{Label: "Edit", Targets: []string{"internal/foo#Missing"}}}, ImpactSummary: "none."},
			},
		})
		seeded := st.PlanFingerprint
		conflict := func(number int, wantCause string) {
			t.Helper()
			_, err := websterengine.BeginBatch(beginDeps(t, r, st), number)
			var got *websterengine.PlanConflictError
			if !errors.As(err, &got) || got.Cause != wantCause || got.Batch != number {
				t.Errorf("BeginBatch(%d) error = %v; want a plan conflict of cause %q", number, err, wantCause)
			}
		}

		conflict(1, websterengine.ConflictCausePlanDefect)
		if st.PlanFingerprint == seeded {
			t.Error("PlanFingerprint kept its old value over a plan begin-batch rewrote; every later begin would refuse the rewrite")
		}
		if prompts, err := filepath.Glob(filepath.Join(r.geom.PromptsDir, "*")); err != nil || len(prompts) != 0 || len(st.Batches) != 0 {
			t.Errorf("prompts %v, %v, batches %v; want a refused begin to leave neither", prompts, err, st.Batches)
		}
		st.Batches = map[int]*websterengine.BatchState{1: {Slug: "json-flag", Kind: "fork"}}
		conflict(2, websterengine.ConflictCauseTreeMoved)
	})

	t.Run("begin validates only unbuilt cards and names a delete ordered before its reference", func(t *testing.T) {
		t.Parallel()
		r := newWebRig(t)
		r.commit(t, "go.mod", "module example.com/rig\n\ngo 1.24\n", "module")
		r.commit(t, "internal/foo/impl.go", "package foo\n\nfunc Built() {}\n\nfunc User() { Built() }\n", "package foo")
		st := r.seedRun(t, plankit.Plan{
			Approved: true,
			Language: "go",
			Cards: []plankit.Card{
				{Number: 1, Slug: "json-flag", Summary: "create a symbol", Groups: []plankit.Group{{Label: "Create", Targets: []string{"internal/foo#Built"}}}},
				{Number: 2, Slug: "list-tests", Summary: "edit it", Groups: []plankit.Group{{Label: "Edit", Targets: []string{"internal/foo#Built"}}}, ImpactSummary: "one symbol."},
			},
		})

		if _, err := websterengine.BeginBatch(beginDeps(t, r, st), 2); !errors.Is(err, websterengine.ErrPlanConflict) {
			t.Errorf("BeginBatch(2) with card 1 pending = %v; want a plan conflict over its existing Create target", err)
		}
		st.Batches = map[int]*websterengine.BatchState{1: {Slug: "json-flag", Kind: "fork", Terminal: true, Status: websterengine.DigestStatusDone}}
		if _, err := websterengine.BeginBatch(beginDeps(t, r, st), 2); err != nil {
			t.Errorf("BeginBatch(2) with card 1 built = %v; want it begun", err)
		}

		st = r.seedRun(t, plankit.Plan{
			Approved: true,
			Language: "go",
			Cards: []plankit.Card{
				{Number: 1, Slug: "json-flag", Summary: "delete a symbol", Groups: []plankit.Group{{Label: "Delete", Targets: []string{"internal/foo#Built"}}}, ImpactSummary: "one caller."},
				{Number: 2, Slug: "list-tests", Summary: "edit its caller", Groups: []plankit.Group{{Label: "Edit", Targets: []string{"internal/foo#User"}}}, ImpactSummary: "one symbol."},
			},
		})
		_, err := websterengine.BeginBatch(beginDeps(t, r, st), 1)
		var conflict *websterengine.PlanConflictError
		if !errors.As(err, &conflict) || conflict.Cause != websterengine.ConflictCausePlanOrder {
			t.Errorf("BeginBatch(1) over a delete before its reference = %v; want cause %q", err, websterengine.ConflictCausePlanOrder)
		}
	})

	t.Run("re-check leaves other failures to the recovery", func(t *testing.T) {
		t.Parallel()
		r, st, _ := failedOnDoneCheckRun(t)
		dropMissingTarget(t, r)
		wantLeft := func(wantWarnings int) {
			t.Helper()
			digest, warnings, err := recheck(t, r, st)
			if digest != nil || err != nil || len(warnings) != wantWarnings {
				t.Errorf("RecheckFailedBatch() = %v, %q, %v; want nil, %d warning(s), nil", digest, warnings, err, wantWarnings)
			}
			if st.Batches[1].Status != websterengine.DigestStatusFailed {
				t.Errorf("batch status = %q; want it left failed", st.Batches[1].Status)
			}
		}

		st.Batches[1].SuspectPaths = []websterengine.SuspectPath{{Path: "internal/foo/impl.go"}}
		wantLeft(0)
		st.Batches[1].SuspectPaths = nil
		st.Batches[1].Uncheckable = []string{fabricEntry}
		wantLeft(0)
		st.Batches[1].Uncheckable = nil
		st.Batches[1].AmendedCards = []websterengine.AmendedCard{{Card: "01-json-flag"}}
		wantLeft(0)
		st.Batches[1].AmendedCards = nil
		kept := st.Batches[1].DoneCheckReport
		st.Batches[1].DoneCheckReport = "missing.yaml"
		wantLeft(0)
		st.Batches[1].DoneCheckReport = kept
		archived := filepath.Join(r.geom.ReportsDir, kept)
		ok, err := os.ReadFile(archived)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(archived, []byte("status: FAILED\nhead_sha: "+r.head(t)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		wantLeft(0)
		if err := os.WriteFile(archived, ok, 0o644); err != nil {
			t.Fatal(err)
		}

		loose := filepath.Join(r.root, "loose.txt")
		if err := os.WriteFile(loose, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		wantLeft(1)
		if err := os.Remove(loose); err != nil {
			t.Fatal(err)
		}

		branch := gitkit.CurrentBranch(t, r.root)
		r.git(t, "checkout", "-b", "aside")
		r.commit(t, "side.txt", "side", "side work")
		r.git(t, "checkout", branch)
		r.git(t, "merge", "--no-ff", "--no-commit", "aside")
		if digest, _, err := recheck(t, r, st); digest != nil || err == nil || st.Batches[1].Status != websterengine.DigestStatusFailed {
			t.Errorf("RecheckFailedBatch() during a merge = %v, %v, status %q; want an error and the batch left failed", digest, err, st.Batches[1].Status)
		}
		r.git(t, "merge", "--abort")

		r.commit(t, "later.txt", "later", "later work")
		wantLeft(1)
	})

	t.Run("re-check clears the batch once the cause is gone", func(t *testing.T) {
		t.Parallel()
		r, st, failedAt := failedOnDoneCheckRun(t)

		digest, _, err := recheck(t, r, st)
		if !errors.Is(err, websterengine.ErrBatchFailed) || digest != nil {
			t.Fatalf("RecheckFailedBatch() before the drop = %v, %v; want the batch failed again", digest, err)
		}
		dropMissingTarget(t, r)
		// The re-check spends no recovery, so it applies with every recovery used up.
		earlier := websterengine.ReportSignatureChange{Target: "internal/foo#Earlier", Built: "()"}
		st.Batches[1].Recoveries = websterengine.MaxRecoveries
		st.Batches[1].EarlierSignatureChanges = []websterengine.ReportSignatureChange{earlier}
		digest, _, err = recheck(t, r, st)

		if err != nil || digest == nil || digest.Status != websterengine.DigestStatusDone || digest.HeadSHA != failedAt {
			t.Fatalf("RecheckFailedBatch() = %+v, %v; want done at %s", digest, err, failedAt)
		}
		if !slices.Equal(digest.SignatureChanges, []websterengine.ReportSignatureChange{earlier}) {
			t.Errorf("digest signature changes = %+v; want the earlier attempt's %+v", digest.SignatureChanges, earlier)
		}
		if bs := st.Batches[1]; bs.Status != websterengine.DigestStatusDone || bs.Recoveries != websterengine.MaxRecoveries || bs.DoneCheckReport != "" {
			t.Errorf("batch = %+v; want done with no recovery spent and no report kept", bs)
		}
		if digest, _, err = recheck(t, r, st); digest != nil || err != nil {
			t.Errorf("RecheckFailedBatch() on the done batch = %v, %v; want nil, nil", digest, err)
		}
	})

	t.Run("re-check applies after a clean parent merge", func(t *testing.T) {
		t.Parallel()
		r, st, failedAt := failedOnDoneCheckRun(t)
		dropMissingTarget(t, r)
		r.mergeParent(t, "parent.txt")

		digest, warnings, err := recheck(t, r, st)

		if err != nil || digest == nil || digest.Status != websterengine.DigestStatusDone || digest.HeadSHA != failedAt {
			t.Fatalf("RecheckFailedBatch() = %+v, %q, %v; want done at %s", digest, warnings, err, failedAt)
		}
		if len(warnings) == 0 {
			t.Error("RecheckFailedBatch() warnings are empty; want the merge named")
		}
	})

	t.Run("accept-audit clears paths matching the last batch head", func(t *testing.T) {
		t.Parallel()
		r, st, _, head := auditRun(t)
		pend(st, "tracked.txt")
		wantAccept(t, r, st, true)

		pend(st, "tracked.txt")
		if err := os.WriteFile(filepath.Join(r.root, "tracked.txt"), []byte("edited"), 0o644); err != nil {
			t.Fatal(err)
		}
		wantAccept(t, r, st, false)
		r.git(t, "checkout", "--", "tracked.txt")

		if err := os.WriteFile(filepath.Join(r.root, "ignored.log"), []byte("log"), 0o644); err != nil {
			t.Fatal(err)
		}
		pend(st, "ignored.log")
		wantAccept(t, r, st, false)

		pend(st, "tracked.txt")
		st.Batches[1].Digest.HeadSHA = strings.Repeat("ab", 20)
		wantAccept(t, r, st, false)
		st.Batches[1].Digest.HeadSHA = head

		card := filepath.Join(r.geom.PlanDir, "01-json-flag.md")
		if err := os.WriteFile(card, []byte("edited"), 0o644); err != nil {
			t.Fatal(err)
		}
		pend(st, card)
		wantAccept(t, r, st, false)
	})

	t.Run("accept-audit and reset pick the run's commits by ancestry, not batch number", func(t *testing.T) {
		t.Parallel()
		r := newWebRig(t)
		first := r.commit(t, "base.txt", "base", "base")
		st := r.seedRun(t, bracketPlan())
		middle := r.commit(t, "tracked.txt", "one", "batch 2 work")
		last := r.commit(t, "tracked.txt", "two", "batch 1 work")
		done := func(start, head string) *websterengine.BatchState {
			return &websterengine.BatchState{
				StartSHA: start, Terminal: true, Status: websterengine.DigestStatusDone,
				Digest: &websterengine.Digest{Status: websterengine.DigestStatusDone, HeadSHA: head},
			}
		}
		st.Batches = map[int]*websterengine.BatchState{1: done(middle, last), 2: done(first, middle)}

		pend(st, "tracked.txt")
		wantAccept(t, r, st, true)

		deps := websterengine.ResetDeps{Geom: r.geom, State: st, Branch: hubforge.OpenFabric(t, r.hub).CurrentBranch}
		for to, want := range map[websterengine.ResetTarget]string{websterengine.ResetToStart: first, websterengine.ResetToLastBatchHead: last} {
			if plan, err := websterengine.PlanReset(deps, to, 0); err != nil || plan.SHA != want {
				t.Errorf("PlanReset(%s) = %+v, %v; want %s", to, plan, err, want)
			}
		}
	})

	t.Run("a relative suspect path is read against a subdirectory pane cwd", func(t *testing.T) {
		t.Parallel()
		r := newWebRig(t)
		start := r.commit(t, "outer.txt", "outer", "outer")
		st := r.seedRun(t, bracketPlan())
		head := r.commit(t, "sub/inner.txt", "inner", "inner")
		st.Batches = map[int]*websterengine.BatchState{1: {
			Slug: "json-flag", StartSHA: start, Terminal: true, Status: websterengine.DigestStatusDone,
			Digest: &websterengine.Digest{Status: websterengine.DigestStatusDone, HeadSHA: head},
		}}
		r.geom.PaneCwd = filepath.Join(r.root, "sub")

		for _, path := range []string{"inner.txt", "../outer.txt"} {
			file := filepath.Join(r.geom.PaneCwd, path)
			committed, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			pend(st, path)
			wantAccept(t, r, st, true)

			if err := os.WriteFile(file, []byte("edited"), 0o644); err != nil {
				t.Fatal(err)
			}
			pend(st, path)
			wantAccept(t, r, st, false)
			want := r.git(t, "hash-object", file)
			blobs, err := runplan.SuspectBlobs(websterengine.NewGit(), r.geom.PaneCwd, r.root, []string{path})
			if err != nil || len(blobs) != 1 || blobs[0].Blob != want {
				t.Errorf("SuspectBlobs(%s) = %+v, %v; want blob %s", path, blobs, err, want)
			}
			if err := os.WriteFile(file, committed, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("a parent write is judged by the worktree that holds it", func(t *testing.T) {
		t.Parallel()
		r := newWebRig(t)
		r.commit(t, ".gitignore", "ignored.log\n", "ignore")
		r.commit(t, "tracked.txt", "x", "tracked")
		prime := r.hub.PrimeWorktree()
		gitkit.CommitFile(t, prime, "prime-tracked.txt", "x", "prime tracked")
		nested := filepath.Join(r.root, "inner-wt")
		r.git(t, "worktree", "add", "-b", "inner-wt", nested)
		records, err := filepath.EvalSymlinks(filepath.Join(r.root, "_lym"))
		if err != nil {
			t.Fatal(err)
		}
		nestedGeom := r.geom
		nestedGeom.WorktreeRoot = nested
		// git reports a path as ignored only when a file is there.
		for _, dir := range []string{r.root, nested} {
			if err := os.WriteFile(filepath.Join(dir, "ignored.log"), []byte("log"), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		linked := t.TempDir()
		if err := os.Symlink(linked, filepath.Join(nested, "_lym")); err != nil {
			t.Fatal(err)
		}

		tests := []struct {
			name string
			geom websterengine.Geometry
			path string
			want websterengine.AuditSeverity
		}{
			{"through another worktree's _lym link's target", r.geom, filepath.Join(linked, "note.md"), websterengine.AuditSeverityCorrectness},
			{"tracked file of the pair", r.geom, filepath.Join(r.root, "tracked.txt"), websterengine.AuditSeverityCorrectness},
			{"tracked file of the prime worktree", r.geom, filepath.Join(prime, "prime-tracked.txt"), websterengine.AuditSeverityCorrectness},
			{"ignored file of the pair", r.geom, filepath.Join(r.root, "ignored.log"), websterengine.AuditSeverityPolicy},
			{"through the _lym link's target", r.geom, filepath.Join(records, "note.md"), websterengine.AuditSeverityCorrectness},
			{"ignored file of a nested worktree", nestedGeom, filepath.Join(nested, "ignored.log"), websterengine.AuditSeverityPolicy},
		}
		for _, tt := range tests {
			got, err := websterengine.ClassifyViolation(websterengine.AuditViolation{Class: websterengine.ClassParentWrite, Path: tt.path}, tt.geom, nil)
			if err != nil || got != tt.want {
				t.Errorf("ClassifyViolation(%s) = %q, %v; want %q", tt.name, got, err, tt.want)
			}
		}
	})

	t.Run("accept-audit refuses a commit past the head until HEAD is reset", func(t *testing.T) {
		t.Parallel()
		r, st, _, head := auditRun(t)
		r.commit(t, "tracked.txt", "suspect write", "master commit")
		if err := os.WriteFile(filepath.Join(r.root, "tracked.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		pend(st, "tracked.txt")
		wantAccept(t, r, st, false)

		r.git(t, "reset", "--hard", head)
		wantAccept(t, r, st, true)
	})

	t.Run("accept-audit accepts over the verify gate's fix commits", func(t *testing.T) {
		t.Parallel()
		r, st, _, head := auditRun(t)
		st.FixedBase, st.FixedHead = head, r.commit(t, "fix.txt", "fix", "fix")
		pend(st, "tracked.txt")
		wantAccept(t, r, st, true)
	})

	t.Run("accept-audit refuses a changed records-side path", func(t *testing.T) {
		t.Parallel()
		r, st, _, _ := auditRun(t)
		st.MasterRecordsBase = gitkit.RevParse(t, r.hub.PairRecordsSibling(hubforge.TemplatePairSlug), "HEAD")
		pend(st, "_lym/loom/new.md")
		wantAccept(t, r, st, true)

		if err := os.MkdirAll(filepath.Join(r.root, "_lym", "loom"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(r.root, "_lym", "loom", "new.md"), []byte("new"), 0o644); err != nil {
			t.Fatal(err)
		}
		pend(st, "_lym/loom/new.md")
		wantAccept(t, r, st, false)

		note := filepath.Join(r.geom.FrictionDir, "webster-master.md")
		if err := os.MkdirAll(r.geom.FrictionDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(note, []byte("note"), 0o644); err != nil {
			t.Fatal(err)
		}
		pend(st, note)
		wantAccept(t, r, st, true)
	})

	t.Run("accept-audit clears a fabric reference on a clean tree only", func(t *testing.T) {
		t.Parallel()
		r, st, _, head := auditRun(t)
		bs := st.Batches[1]
		bs.StartSHA, bs.Status = head, websterengine.DigestStatusFailed
		bs.Uncheckable = []string{fabricEntry}
		loose := filepath.Join(r.root, "loose.txt")
		if err := os.WriteFile(loose, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}

		_, err := websterengine.AcceptBatchFabricReference(st, r.geom, 1, fabricengine.IsReadOnlyCommand, "accept-audit --batch")
		if !errors.Is(err, websterengine.ErrAuditNotAcceptable) || len(bs.Uncheckable) != 1 {
			t.Errorf("AcceptBatchFabricReference() over a dirty tree = %v, uncheckable %v; want a refusal that mutates nothing", err, bs.Uncheckable)
		}
		if err := os.Remove(loose); err != nil {
			t.Fatal(err)
		}
		accepted, err := websterengine.AcceptBatchFabricReference(st, r.geom, 1, fabricengine.IsReadOnlyCommand, "accept-audit --batch")
		if err != nil || len(accepted) != 1 || len(bs.Uncheckable) != 0 || len(bs.AuditWarnings) != 1 {
			t.Errorf("AcceptBatchFabricReference() = %v, %v, batch %+v; want the entry cleared and recorded as a warning", accepted, err, bs)
		}
	})

	t.Run("accept-audit keeps a batch's commits only over read-only fabric references", func(t *testing.T) {
		t.Parallel()
		r, st, start, _ := auditRun(t)
		bs := st.Batches[1]
		bs.StartSHA, bs.Status = start, websterengine.DigestStatusFailed
		wantRefusal := func(entries ...string) {
			t.Helper()
			bs.Uncheckable = entries
			_, err := websterengine.AcceptBatchFabricReference(st, r.geom, 1, fabricengine.IsReadOnlyCommand, "accept-audit --batch")
			if !errors.Is(err, websterengine.ErrAuditNotAcceptable) {
				t.Errorf("AcceptBatchFabricReference(%q) error = %v; want ErrAuditNotAcceptable", entries, err)
			}
		}

		wantRefusal(readOnlyEntry("cat a > b"))
		wantRefusal(readOnlyEntry("cat a"), ".lym/webster/pause")
		wantRefusal("fabric-reference: an older record without the command")
		bs.StartSHA = ""
		wantRefusal(readOnlyEntry("cat a"))
		// A real commit with no parent is one HEAD does not descend from.
		bs.StartSHA = r.git(t, "commit-tree", "HEAD^{tree}", "-m", "unrelated")
		wantRefusal(readOnlyEntry("cat a"))
		bs.StartSHA, bs.Status = start, websterengine.DigestStatusDone
		wantRefusal(readOnlyEntry("cat a"))

		bs.Status, bs.Uncheckable = websterengine.DigestStatusFailed, []string{readOnlyEntry("cat a")}
		if _, err := websterengine.AcceptBatchFabricReference(st, r.geom, 1, fabricengine.IsReadOnlyCommand, "accept-audit --batch"); err != nil {
			t.Errorf("AcceptBatchFabricReference() over committed read-only commands = %v; want accepted", err)
		}
	})
}
