// reentry_test.go pins how a call of Run re-enters a stop: a stopped batch recorded done with no spawn,
// an attempt or fixer on the last rung, the needs-parent step, the drift a batch hands to the parent,
// and the verify and a plan whose cards changed since the partition was recorded.

package weaverengine_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// stopFirstBatch runs fx until its first batch stops on the last rung after three failed attempts.
func stopFirstBatch(t *testing.T, fx *runFixture) {
	t.Helper()
	failed := attemptScript{report: runplan.Report{Status: runplan.ReportStatusFailed, Journal: "tried"}}
	fx.runner.scripts = []attemptScript{failed, failed, failed}
	requireStuck(t, mustRun(t, fx), "batch 01-one")
}

// rewritePlan writes the fixture's plan again with the given card slugs, numbered from one.
func rewritePlan(t *testing.T, fx *runFixture, slugs ...string) {
	t.Helper()
	cards := make([]plankit.Card, len(slugs))
	for i, slug := range slugs {
		cards[i] = plankit.Card{Number: i + 1, Slug: slug, Groups: []plankit.Group{{Label: "Create", Targets: []string{"internal/x/" + slug + ".go"}}}}
	}
	plankit.Write(t, fx.deps.Geom.PlanDir, plankit.Plan{Approved: true, Language: "none", Framing: "A test plan.", Cards: cards})
}

// appendToCard appends text to the card file name of the fixture's plan, which ends the plan's approval.
func appendToCard(t *testing.T, fx *runFixture, name, text string) {
	t.Helper()
	path := filepath.Join(fx.deps.Geom.PlanDir, name)
	if err := os.WriteFile(path, []byte(readFile(t, path)+text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// approvePlan approves the fixture's plan as it stands, as plan review does.
func approvePlan(t *testing.T, fx *runFixture) {
	t.Helper()
	if err := planparser.RecordApproval(fx.deps.Geom.PlanDir); err != nil {
		t.Fatal(err)
	}
}

func TestRun_Reentry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("StoppedBatchIsRecordedDoneWithNoSpawnOnceItsGateJudgesAndPassesAlsoAfterAPendingCardIsEdited", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one", "two")
		stopFirstBatch(t, fx)
		fx.git.commit("the parent repaired the batch")
		appendToCard(t, fx, "02-two.md", "\nAn edit plan review made.\n")
		approvePlan(t, fx)
		fx.runner.scripts = append(fx.runner.scripts, attemptScript{commit: true})
		// The state is that of a crash between an attempt whose gate judged no code and the record of its stop.
		crashed := fx.loadState()
		crashed.Stop, crashed.Attempts = nil, crashed.Attempts[:1]
		crashed.Attempts[0].Outcome, crashed.Attempts[0].Cause = "unjudged", "the farm takes no run"
		if err := weaverengine.SaveState(fx.deps.Geom.RunDir, fx.deps.Geom.ScratchDir, crashed); err != nil {
			t.Fatal(err)
		}
		rename := runplan.ReportRename{Old: "internal/x#Old", New: "internal/x#New", Reason: "the old name collides"}
		reported := runplan.Report{Status: runplan.ReportStatusOK, HeadSHA: "abc123", Renames: []runplan.ReportRename{rename}}
		if err := writeReport(crashed.Attempts[0].ReportPath, &reported); err != nil {
			t.Fatal(err)
		}
		fx.deps.Gate = shuttleengine.GateSpec{{Name: "drift", Attempts: 1, Gate: func() (shuttleengine.GateResult, error) {
			return shuttleengine.GateResult{Passed: true}, nil
		}}}
		requireStuck(t, mustRun(t, fx), "the farm takes no run")
		fx.verify.scripts = []verifyScript{{rawLog: `{"error":"no gate slot","ok":false}` + "\n"}, {crash: true}}
		requireStuck(t, mustRun(t, fx), "no gate slot", "way forward: clear that cause")
		requireStuck(t, mustRun(t, fx), "no test judged the code", "way forward: clear that cause")

		requireDone(t, fx, mustRun(t, fx), 2)

		if got := len(fx.runner.specs); got != 4 {
			t.Errorf("strands started = %d; want the stopped batch's three and the next batch's one, none to re-enter", got)
		}
		st := fx.loadState()
		first := st.Batches[1]
		head, _ := fx.git.HeadSHA("")
		if !first.Terminal || first.Status != "done" || first.Digest == nil || st.Stop != nil {
			t.Fatalf("batch 1 = %+v, Stop = %+v; want it recorded done with a digest and no stop", first, st.Stop)
		}
		if first.Digest.HeadSHA == "" || first.Digest.HeadSHA == head {
			t.Errorf("batch 1 head = %q, HEAD = %q; want the end commit of the repaired batch", first.Digest.HeadSHA, head)
		}
		if got := first.Digest.Renames; !slices.Equal(got, []runplan.ReportRename{rename}) {
			t.Errorf("batch 1 renames = %v; want the one the unjudged attempt reported", got)
		}
		if got := len(fx.verify.calls); got != 4 {
			t.Errorf("verify calls = %d; want the batch's gate three times and the plan-level verify", got)
		}
	})

	t.Run("StoppedBatchWithADroppedCreateIsRecordedDoneWithNoSpawn", func(t *testing.T) {
		t.Parallel()
		const target = "internal/x/one.go"
		fx := newRunFixture(t, 1, "one")
		stopFirstBatch(t, fx)
		fx.git.commit("the parent repaired the batch")
		fx.index.notDone = []planindex.Finding{{Check: "create-not-done", Card: "1-one", Severity: planindex.SeverityBlocking, Detail: target + " does not resolve"}}
		fx.index.notDoneTarget = target
		record := "## Decisions\n\n### Added after Discussion (parent, 2026-11-21): Drop it\n\nDecision: drop it.\nRationale: unneeded.\nDrops Create: `" + target + "`\n"
		if err := os.WriteFile(fx.deps.Geom.DecisionRecordPath, []byte(record), 0o644); err != nil {
			t.Fatal(err)
		}

		requireDone(t, fx, mustRun(t, fx), 1)

		if got := len(fx.runner.specs); got != 3 {
			t.Errorf("strands started = %d; want the stopped batch's three, none to re-enter", got)
		}
	})

	reentered := []struct {
		name  string
		setup func(fx *runFixture)
	}{
		{"DirtyTree", func(fx *runFixture) { fx.git.dirty = []string{"x.go"} }},
		{"FailingBatchGateAtHead", func(fx *runFixture) { fx.verify.scripts = []verifyScript{{failing: "TestBroken"}} }},
		{"RowWithGateEntries", func(fx *runFixture) {
			fx.deps.Gate = shuttleengine.GateSpec{{Name: "drift", Attempts: 1, Gate: func() (shuttleengine.GateResult, error) {
				return shuttleengine.GateResult{Passed: true}, nil
			}}}
		}},
		{"UnjudgedStopWithAFailingGateEntry", func(fx *runFixture) {
			st := fx.loadState()
			st.Attempts[len(st.Attempts)-1].Outcome = "unjudged"
			if err := weaverengine.SaveState(fx.deps.Geom.RunDir, fx.deps.Geom.ScratchDir, st); err != nil {
				fx.t.Fatal(err)
			}
			fx.deps.Gate = shuttleengine.GateSpec{{Name: "drift", Attempts: 1, Gate: func() (shuttleengine.GateResult, error) {
				return shuttleengine.GateResult{Findings: "coverage changed"}, nil
			}}}
		}},
	}
	for _, tt := range reentered {
		t.Run("NotRecordedDoneAndGetsALastRungAttempt_"+tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newRunFixture(t, 1, "one")
			stopFirstBatch(t, fx)
			tt.setup(fx)
			fx.runner.scripts = append(fx.runner.scripts, attemptScript{commit: true})

			requireDone(t, fx, mustRun(t, fx), 1)

			if len(fx.runner.specs) != 4 || fx.runner.specs[3].Model != "model-c" {
				t.Fatalf("started = %d strand(s); want a fourth attempt on the last rung", len(fx.runner.specs))
			}
			st := fx.loadState()
			if !st.Attempts[3].Reentry || st.Attempts[3].Number != 4 || st.Stop != nil {
				t.Errorf("attempt 4 = reentry %v number %d, Stop = %+v; want the marked re-entry attempt and the stop cleared", st.Attempts[3].Reentry, st.Attempts[3].Number, st.Stop)
			}
		})
	}

	t.Run("EditToTheStoppedBatchsOwnCardIsRefusedUntilApprovedThenRefreshesItsRecordedHash", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		stopFirstBatch(t, fx)
		before := fx.loadState().Batches[1].CardHashes["01-one"]
		fx.git.dirty = []string{"x.go"}
		cardPath := filepath.Join(fx.deps.Geom.PlanDir, "01-one.md")
		appendToCard(t, fx, "01-one.md", "\nAn edit to the stopped card.\n")
		fx.runner.scripts = append(fx.runner.scripts, attemptScript{commit: true})

		requireStuck(t, mustRun(t, fx), "is not approved", "through its review")
		if got := len(fx.runner.specs); got != 3 {
			t.Fatalf("strands started = %d; want the stopped batch's three, none over the unapproved edit", got)
		}
		approvePlan(t, fx)

		requireDone(t, fx, mustRun(t, fx), 1)

		sum := sha256.Sum256([]byte(readFile(t, cardPath)))
		after := fx.loadState().Batches[1].CardHashes["01-one"]
		if after == before || after != hex.EncodeToString(sum[:]) {
			t.Errorf("card hash = %q after the edit, %q before; want the hash of the edited card", after, before)
		}
	})

	t.Run("NeedsParentStartsOnTheAskingRungAndNeverRecordsDoneWithNoSpawn", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		// The drift entry fails too, yet a need naming another step awaits no amendment.
		fx.deps.DriftGate = "drift"
		fx.deps.Gate = shuttleengine.GateSpec{{Name: "drift", Attempts: 1, Gate: func() (shuttleengine.GateResult, error) {
			return shuttleengine.GateResult{Passed: true}, nil
		}}}
		fx.runner.scripts = []attemptScript{{report: runplan.Report{Status: runplan.ReportStatusNeedsParent, Need: "run lym fabric merge"}, failGate: "drift"}, {commit: true}}
		requireStuck(t, mustRun(t, fx), "run lym fabric merge")

		requireDone(t, fx, mustRun(t, fx), 1)

		if len(fx.runner.specs) != 2 || fx.runner.specs[1].Model != "model-a" {
			t.Fatalf("started = %d strand(s); want a second attempt on the asking rung", len(fx.runner.specs))
		}
		if !fx.loadState().Attempts[1].Reentry || len(fx.verify.calls) != 1 {
			t.Errorf("verify calls = %d; want the plan-level verify alone, with no re-entry gate run", len(fx.verify.calls))
		}
	})

	t.Run("NeedsParentOverAFailingDriftGateRefusesTheReStepUntilTheParentAmendsThenTellsTheAttempt", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		var amendments []string
		fx.deps.DriftGate = "drift"
		fx.deps.DriftAmendments = func() ([]string, error) { return amendments, nil }
		fx.deps.Gate = shuttleengine.GateSpec{{Name: "drift", Attempts: 3, Gate: func() (shuttleengine.GateResult, error) {
			return shuttleengine.GateResult{Passed: true}, nil
		}}}
		asked := runplan.Report{Status: runplan.ReportStatusNeedsParent, Need: "lym drift amend: coverage changed as the card intends"}
		failed := attemptScript{report: runplan.Report{Status: runplan.ReportStatusFailed, Journal: "tried"}}
		other := attemptScript{report: runplan.Report{Status: runplan.ReportStatusNeedsParent, Need: "run lym fabric merge"}}
		fx.runner.scripts = []attemptScript{{report: asked, failGate: "drift", commit: true}, other, failed, failed, failed, {commit: true}}
		requireStuck(t, mustRun(t, fx), "coverage changed as the card intends")

		requireStuck(t, mustRun(t, fx), "no drift amendment has been recorded since", "lym drift amend <slug> --entries <file>", "lym drift amend <slug> --reject <why>")

		if got := len(fx.runner.specs); got != 1 {
			t.Fatalf("strands started = %d; want no attempt before the parent amends", got)
		}
		amendments = []string{"- a `entries` amendment by parent at 2026-12-11T10:00:00Z"}

		requireStuck(t, mustRun(t, fx), "run lym fabric merge")
		requireStuck(t, mustRun(t, fx), "batch 01-one")
		requireDone(t, fx, mustRun(t, fx), 1)

		if got := len(fx.runner.specs); got != 6 {
			t.Fatalf("strands started = %d; want both asking attempts, one per rung and the re-entry of the spent ladder", got)
		}
		if prompt := fx.runner.specs[1].Prompt; !strings.Contains(prompt, asked.Need) {
			t.Errorf("re-entry prompt lacks %q", asked.Need)
		}
		for i := 1; i < 6; i++ {
			if !strings.Contains(fx.runner.specs[i].Prompt, amendments[0]) {
				t.Errorf("prompt %d lacks the amendment %q", i+1, amendments[0])
			}
		}
	})

	t.Run("DriftGateFailureEndsTheAttemptWithNoRepromptOnceTheReportAsksTheParent", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		fx.deps.DriftGate = "drift"
		fx.deps.Gate = shuttleengine.GateSpec{{Name: "drift", Attempts: 3, Gate: func() (shuttleengine.GateResult, error) {
			return shuttleengine.GateResult{Findings: "unexpected cell: coverage changed"}, nil
		}}}
		fx.runner.scripts = []attemptScript{{commit: true}}
		requireDone(t, fx, mustRun(t, fx), 1)
		drift := fx.runner.gates[0][1]
		reportPath := fx.runner.specs[0].OutputFiles[0]

		if got, err := drift.Gate(); err != nil || got.Passed || got.Terminal {
			t.Errorf("drift gate under an OK report = %+v, %v; want a failure the attempt is re-prompted with", got, err)
		}
		other := runplan.Report{Status: runplan.ReportStatusNeedsParent, HeadSHA: "abc123", Need: "amend the plan"}
		if err := writeReport(reportPath, &other); err != nil {
			t.Fatal(err)
		}
		if got, err := drift.Gate(); err != nil || got.Passed || got.Terminal {
			t.Errorf("drift gate under a NEEDS_PARENT report for another step = %+v, %v; want a failure the attempt is re-prompted with", got, err)
		}
		asked := runplan.Report{Status: runplan.ReportStatusNeedsParent, HeadSHA: "abc123", Need: "lym drift amend: coverage is intended"}
		if err := writeReport(reportPath, &asked); err != nil {
			t.Fatal(err)
		}
		got, err := drift.Gate()
		if err != nil || !got.Terminal || !strings.Contains(got.Findings, asked.Need) || !strings.Contains(got.Findings, "unexpected cell: coverage changed") {
			t.Errorf("drift gate under a NEEDS_PARENT report = %+v, %v; want a terminal failure naming the need and the drift", got, err)
		}
	})

	failed := attemptScript{report: runplan.Report{Status: runplan.ReportStatusFailed}}
	removeCard := func(t *testing.T, fx *runFixture, name string) {
		t.Helper()
		if err := os.Remove(filepath.Join(fx.deps.Geom.PlanDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	planEdits := []struct {
		name string
		// scripts are the attempts of the call that stops, over a plan of the cards one and two, a batch each.
		scripts []attemptScript
		// failVerify makes the plan-level verify of that call fail until the row stops on it.
		failVerify bool
		// fixCommit is the subject of the commit the first verify fixer makes, empty for none.
		fixCommit string
		stop      string
		edit      func(t *testing.T, fx *runFixture)
		// wantRefusal lists what the re-entry's refusal names; empty expects a done run of wantBatches batches.
		wantRefusal []string
		wantBatches int
		wantStarted int
	}{
		{
			name:        "AddedCardAfterAVerifyStopIsBuilt",
			scripts:     []attemptScript{{commit: true}, {commit: true}},
			failVerify:  true,
			fixCommit:   "fix: repair before the added card",
			stop:        "plan-level verify",
			edit:        func(t *testing.T, fx *runFixture) { rewritePlan(t, fx, "one", "two", "three") },
			wantBatches: 3,
			wantStarted: 1,
		},
		{
			name:        "AddedCardAfterABatchStopIsBuilt",
			scripts:     []attemptScript{{commit: true}, failed, failed, failed},
			stop:        "batch 02-two",
			edit:        func(t *testing.T, fx *runFixture) { rewritePlan(t, fx, "one", "two", "three") },
			wantBatches: 3,
			wantStarted: 1,
		},
		{
			name:    "LostUnbegunCardIsDropped",
			scripts: []attemptScript{failed, failed, failed},
			stop:    "batch 01-one",
			edit: func(t *testing.T, fx *runFixture) {
				rewritePlan(t, fx, "one")
				removeCard(t, fx, "02-two.md")
			},
			wantBatches: 1,
		},
		{
			name:    "LostBegunCardIsRefused",
			scripts: []attemptScript{{commit: true}, failed, failed, failed},
			stop:    "batch 02-two",
			edit: func(t *testing.T, fx *runFixture) {
				rewritePlan(t, fx, "other", "two", "three")
				removeCard(t, fx, "01-one.md")
			},
			wantRefusal: []string{"batch 1 recorded [01-one], plan now no longer in the plan", "put the plan's card set", "lym weaver reset", "re-step the row"},
		},
		{
			name:       "EditedDoneCardIsRefused",
			scripts:    []attemptScript{{commit: true}, {commit: true}},
			failVerify: true,
			stop:       "plan-level verify",
			edit: func(t *testing.T, fx *runFixture) {
				rewritePlan(t, fx, "one", "two", "three")
				path := filepath.Join(fx.deps.Geom.PlanDir, "01-one.md")
				if err := os.WriteFile(path, []byte(readFile(t, path)+"\nAn edit to built work.\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantRefusal: []string{"the plan edits card(s) 01-one whose work is already built", "lym weaver reset", "re-step the row"},
		},
	}
	for _, tt := range planEdits {
		t.Run("PlanThatChangedItsCardSet_"+tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newRunFixture(t, 1, "one", "two")
			fx.runner.scripts = tt.scripts
			fx.fixer.scripts = []fixerScript{{commit: tt.fixCommit}}
			if tt.failVerify {
				for range 8 {
					fx.verify.scripts = append(fx.verify.scripts, verifyScript{failing: "TestBroken"})
				}
			}
			requireStuck(t, mustRun(t, fx), tt.stop)
			fx.verify.scripts = fx.verify.scripts[:min(len(fx.verify.scripts), len(fx.verify.calls))]
			started := len(fx.runner.specs)
			first := *fx.loadState().Batches[1]
			tt.edit(t, fx)

			result := mustRun(t, fx)

			if got := len(fx.runner.specs) - started; got != tt.wantStarted {
				t.Errorf("strands started by the re-entry = %d; want %d", got, tt.wantStarted)
			}
			if len(tt.wantRefusal) > 0 {
				requireStuck(t, result, tt.wantRefusal...)
				return
			}
			requireDone(t, fx, result, tt.wantBatches)
			summary := readFile(t, filepath.Join(fx.deps.Geom.RunDir, "summary.md"))
			if !strings.Contains(summary, tt.fixCommit) {
				t.Errorf("summary.md lacks the fixer's commit %q:\n%s", tt.fixCommit, summary)
			}
			st := fx.loadState()
			if got := st.Batches[1]; got.StartSHA != first.StartSHA || !slices.Equal(got.Cards, first.Cards) || st.Stop != nil {
				t.Errorf("batch 1 = %+v, Stop = %+v; want the begun batch %+v kept and the stop cleared", *got, st.Stop, first)
			}
		})
	}

	t.Run("StoppedBatchKeepsItsCardsWhenAPlanEditWouldRegroupThem", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 2, "one", "two", "three")
		stopFirstBatch(t, fx)
		appendToCard(t, fx, "03-three.md", "\n**Uses:**\n- `internal/x/one.go`\n")
		approvePlan(t, fx)
		// The fixture's batcher reads no card text, so its new size stands for the regrouping the edit causes.
		fx.deps.Batcher = chunkBatcher{size: 1}
		fx.git.dirty = []string{"x.go"}
		fx.runner.scripts = append(fx.runner.scripts, attemptScript{commit: true}, attemptScript{commit: true})

		requireDone(t, fx, mustRun(t, fx), 2)

		if got, want := fx.loadState().Batches[1].Cards, []string{"01-one", "02-two"}; !slices.Equal(got, want) {
			t.Errorf("re-entered batch cards = %v; want the recorded %v", got, want)
		}
		if got := len(fx.runner.specs); got != 5 {
			t.Errorf("strands started = %d; want the stopped batch's four and card three's one", got)
		}
	})

	t.Run("LostLastRungAttemptsThenReentryRetriesOnceOnTheLastRung", func(t *testing.T) {
		t.Parallel()
		for _, secondLost := range []bool{false, true} {
			fx := newRunFixture(t, 1, "one")
			failed := attemptScript{report: runplan.Report{Status: runplan.ReportStatusFailed}}
			lost := attemptScript{dieAfterStart: true}
			fx.runner.scripts = []attemptScript{failed, failed, lost, lost}
			requireStuck(t, mustRun(t, fx), "batch 01-one")
			fx.git.dirty = []string{"x.go"}
			fx.runner.scripts = append(fx.runner.scripts, lost, attemptScript{commit: true})
			if secondLost {
				fx.runner.scripts[5] = lost
			}

			result := mustRun(t, fx)

			var models []string
			for _, spec := range fx.runner.specs {
				models = append(models, spec.Model)
			}
			if want := []string{"model-a", "model-b", "model-c", "model-c", "model-c", "model-c"}; !slices.Equal(models, want) {
				t.Errorf("models = %v; want the re-entry attempt and its one retry on the last rung %v", models, want)
			}
			st := fx.loadState()
			if !st.Attempts[4].Reentry || st.Attempts[5].Reentry || st.Attempts[5].Number != 6 {
				t.Errorf("attempts 5 and 6 = reentry %v and %v, number %d; want only the first marked", st.Attempts[4].Reentry, st.Attempts[5].Reentry, st.Attempts[5].Number)
			}
			if secondLost {
				requireStuck(t, result, "batch 01-one")
				continue
			}
			requireDone(t, fx, result, 1)
		}
	})

	t.Run("VerifyReentryRunsTheVerifyAgainAndAFailureGetsOneLastRungFixer", func(t *testing.T) {
		t.Parallel()
		stopVerify := func(t *testing.T) *runFixture {
			fx := newRunFixture(t, 1, "one")
			for range 8 {
				fx.verify.scripts = append(fx.verify.scripts, verifyScript{failing: "TestBroken"})
			}
			requireStuck(t, mustRun(t, fx), "plan-level verify")
			fx.verify.scripts = fx.verify.scripts[:len(fx.verify.calls)]
			return fx
		}

		t.Run("FailsAgain", func(t *testing.T) {
			fx := stopVerify(t)
			for range 6 {
				fx.verify.scripts = append(fx.verify.scripts, verifyScript{failing: "TestBroken"})
			}
			// A re-entry whose fixer cannot be prepared must leave the stop to be re-entered again.
			record := fx.deps.Geom.DecisionRecordPath
			if err := os.Mkdir(record, 0o755); err != nil {
				t.Fatalf("make the decision record unreadable: %v", err)
			}
			requireStuck(t, mustRun(t, fx), "read the declared PATTERN changes for fixer 4")
			if err := os.Remove(record); err != nil {
				t.Fatalf("remove the unreadable decision record: %v", err)
			}

			requireSpentFixersStop(t, fx, mustRun(t, fx), "every verify fixer is spent (4 ran)")

			if len(fx.fixer.specs) != 4 || fx.fixer.specs[3].ModelChoice.Model != "model-c" {
				t.Fatalf("fixers spawned = %d; want one more, on the last rung", len(fx.fixer.specs))
			}
			st := fx.loadState()
			if len(st.Fixers) != 4 {
				t.Errorf("fixers recorded = %d; want 4, none for the fault", len(st.Fixers))
			}
			if !st.Fixers[3].Reentry || st.Stop == nil || st.Stop.Kind != "verify" {
				t.Errorf("fixer 4 reentry = %v, Stop = %+v; want it marked and a new verify stop", st.Fixers[3].Reentry, st.Stop)
			}
		})

		t.Run("Passes", func(t *testing.T) {
			fx := stopVerify(t)

			requireDone(t, fx, mustRun(t, fx), 1)

			if len(fx.fixer.specs) != 3 || fx.loadState().Stop != nil {
				t.Errorf("fixers spawned = %d, Stop = %+v; want no new fixer and the stop cleared", len(fx.fixer.specs), fx.loadState().Stop)
			}
		})
	})

	t.Run("LastBatchWhoseFinalRecordCommitFailsStartsNoSecondReentry", func(t *testing.T) {
		t.Parallel()
		fx := newRunFixture(t, 1, "one")
		stopFirstBatch(t, fx)
		fx.git.dirty = []string{"x.go"}
		fx.runner.scripts = append(fx.runner.scripts, attemptScript{commit: true})
		fx.commitErr = func(msg string) error {
			if msg == "weaver: run record" {
				return os.ErrPermission
			}
			return nil
		}

		requireStuck(t, mustRun(t, fx), "re-step the row")
		if st := fx.loadState(); st.Stop != nil || len(st.Attempts) != 4 {
			t.Fatalf("Stop = %+v, attempts = %d; want the stop cleared by the re-entry attempt's done", st.Stop, len(st.Attempts))
		}

		fx.commitErr = nil
		requireDone(t, fx, mustRun(t, fx), 1)

		if len(fx.runner.specs) != 4 {
			t.Errorf("strands started = %d; want no second re-entry", len(fx.runner.specs))
		}
	})
}
