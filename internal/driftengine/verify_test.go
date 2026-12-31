// verify_test.go — tier 0 tests for the Drift-Verify producer over the in-memory records store.
// It uses two fake checkouts, a scripted capture, and a judge that runs the judgement gate.

package driftengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakeChair is a live chair handle that does nothing.
type fakeChair struct{}

func (fakeChair) StrandGUID() string { return "guid" }
func (fakeChair) StrandName() string { return "ly:task:drift-judge" }
func (fakeChair) RunDir() string     { return "" }
func (fakeChair) SessionState() (shuttleengine.RunSessionState, error) {
	return shuttleengine.RunSessionState{}, nil
}
func (fakeChair) Wait() (shuttleengine.Result, error) { return shuttleengine.Result{}, nil }
func (fakeChair) Send(string) error                   { return nil }
func (fakeChair) Stop() error                         { return nil }

// gateLoopSeats returns a seat runner whose run and resume evaluate the table's gate entries in order.
// It does so at each arrival, which stands for a turn end.
// Before each arrival it runs the next scripted agent action, a commit, an Accept or dirt.
// A failing entry with attempts left is re-prompted and arrives again;
// a terminal result or a spent entry ends the run.
// The result's chair carries a gate outcome with each entry's state and attempts.
func gateLoopSeats(t *testing.T, actions []func()) *shedfake.SeatRunner {
	t.Helper()
	arrival := 0
	loop := func(table seatengine.Table) (seatengine.Result, error) {
		attempts := make([]int, len(table.Gate))
		for {
			if arrival < len(actions) && actions[arrival] != nil {
				actions[arrival]()
			}
			arrival++

			entries := make([]shuttleengine.GateEntryOutcome, len(table.Gate))
			failed := -1
			var failure shuttleengine.GateResult
			for i, entry := range table.Gate {
				entries[i] = shuttleengine.GateEntryOutcome{Name: entry.Name, Attempts: attempts[i]}
				switch {
				case entry.Attempts <= 0:
					entries[i].State = shuttleengine.GateEntryOff
				case failed >= 0:
					entries[i].State = shuttleengine.GateEntryNotReached
				default:
					result, err := entry.Gate()
					if err != nil {
						return seatengine.Result{}, err
					}
					entries[i].State = shuttleengine.GateEntryPassed
					if !result.Passed {
						entries[i].State = shuttleengine.GateEntryFailed
						failed, failure = i, result
					}
				}
			}

			total := 0
			for _, n := range attempts {
				total += n
			}
			outcome := &shuttleengine.GateOutcome{Passed: failed < 0, Entries: entries, Attempts: total}
			if failed >= 0 {
				outcome.FindingsPath, outcome.Findings = "gate-findings.md", failure.Findings
				if failure.Terminal {
					outcome.Reason = failure.Findings
				}
			}
			if failed < 0 || failure.Terminal || attempts[failed] >= table.Gate[failed].Attempts {
				return seatengine.Result{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: outcome}, ChairOutputs: table.Chair().Outputs}, nil
			}
			attempts[failed]++
		}
	}
	return &shedfake.SeatRunner{
		RunFn:    loop,
		ResumeFn: func(table seatengine.Table, _ seatengine.LiveTable) (seatengine.Result, error) { return loop(table) },
	}
}

var (
	// verifyBaseline and verifyChanged are a capture's files before and after the task changes the value of the key y.
	verifyBaseline = map[string]string{"a.txt": "x=1\ny=2\n"}
	verifyChanged  = map[string]string{"a.txt": "x=1\ny=3\n"}

	// darnRows, samplerRows and tapestryRows are the row orders a run of each recipe holds around the Drift rows.
	darnRows     = []string{"Record-Write", "Drift-Baseline", "Drift-Await", expectRow, darnWriteRow, "Drift-Verify", "Drift-Recheck"}
	samplerRows  = []string{"Record-Write", "Drift-Baseline", "Drift-Await", expectRow, samplerSessionRow, "Drift-Verify", "Code-Bouncer", "Drift-Recheck"}
	tapestryRows = []string{"Drift-Baseline", "Drift-Await", expectRow, weaveRow, "Drift-Verify", "Code-Bouncer", "Drift-Recheck"}

	passingCompare = CompareResult{Passed: true}
	failingCompare = CompareResult{ExitCode: 1, Log: "compare-1.log", Reason: "exit 1; log compare-1.log"}
)

// expectsX is an expectation covering the key `x` of `a.txt` alone, which leaves a change of `y` uncovered.
const expectsX = "cases:\n  a.txt:\n    keys:\n      - key: x\n        why: x is expected to move\n"

// checkedAt is the time the fixture's clock stamps on what a pass records.
const checkedAt = "2026-01-02T03:04:05Z"

// judgedReason is the reason the fixture's judge gives when the row sets none.
const judgedReason = "compared the old and the new value"

// requireStuck checks the outcome is Stuck and the reason names every fragment;
// prefixed says whether the reason opens with the decision halt prefix.
func requireStuck(t *testing.T, outcome shedengine.Outcome, pointer shedengine.OutputPointer, err error, prefixed bool, fragments ...string) {
	t.Helper()
	if err != nil || outcome != shedengine.Stuck {
		t.Fatalf("Call() = %q, %v; want Stuck", outcome, err)
	}
	if got := strings.HasPrefix(pointer.Reason, shedadapters.DecisionHaltPrefix); got != prefixed {
		t.Errorf("reason %q opens with the decision halt prefix = %v; want %v", pointer.Reason, got, prefixed)
	}
	for _, fragment := range fragments {
		if !strings.Contains(pointer.Reason, fragment) {
			t.Errorf("reason %q does not name %q", pointer.Reason, fragment)
		}
	}
}

// requireDeferPrefix checks the reason carries DeferHaltPrefix right after the decision halt prefix exactly when deferred is set.
func requireDeferPrefix(t *testing.T, reason string, deferred bool) {
	t.Helper()
	got := strings.HasPrefix(reason, shedadapters.DecisionHaltPrefix+DeferHaltPrefix)
	if got != deferred || (!deferred && strings.Contains(reason, DeferHaltPrefix)) {
		t.Errorf("reason %q carries the defer prefix after the decision prefix = %v; want %v", reason, got, deferred)
	}
}

// requireDone runs one pass of f and checks it is Done.
func requireDone(f *verifyFixture) {
	f.t.Helper()
	outcome, pointer, err := f.call()
	if err != nil || outcome != shedengine.Done {
		f.t.Fatalf("Call() = %q, %v (%s); want Done", outcome, err, pointer.Reason)
	}
}

// verifyCase is one case of the verify table.
type verifyCase struct {
	name string
	// asks gives the row a judge that asks the parent orch, and noStrand a parent seat that records no orch strand.
	asks, noStrand bool
	// seed sets the recorded state and the judge's scripted answers before the first pass.
	seed   func(t *testing.T, a *askingJudge)
	passes []verifyPass
}

// verifyPass is one pass of a row and what it must end with.
// A pass that names no halt, shedStuck, fails or anyOutcome must be Done.
type verifyPass struct {
	// before changes the world ahead of the pass.
	before func(t *testing.T, a *askingJudge)
	// halt holds the fragments of a Stuck that opens with the decision halt prefix.
	halt []string
	// absent holds text the reason must not name.
	absent []string
	// deferred says the halt carries DeferHaltPrefix.
	deferred bool
	// shedStuck is a Stuck with no decision prefix.
	// fails is a pass that returns an error.
	// anyOutcome is a pass whose outcome the row leaves open.
	shedStuck, fails, anyOutcome bool
	// reason is a fragment of a Done reason.
	reason string
	// judges is the number of judge runs the seat runner has counted after the pass.
	judges int
	check  func(t *testing.T, a *askingJudge, reason string)
}

// run plays the row's passes over a fresh fixture.
func (row verifyCase) run(t *testing.T) {
	var a *askingJudge
	if row.asks {
		a = newAskingJudge(t, row.noStrand)
	} else {
		a = &askingJudge{verifyFixture: newVerifyFixture(t)}
	}
	if row.seed != nil {
		row.seed(t, a)
	}
	for i, pass := range row.passes {
		if pass.before != nil {
			pass.before(t, a)
		}
		outcome, pointer, err := a.call()
		switch {
		case pass.anyOutcome:
			if err != nil {
				t.Fatalf("pass %d: Call() error = %v; want nil", i+1, err)
			}
		case pass.fails:
			if err == nil {
				t.Fatalf("pass %d: Call() error = nil; want an error", i+1)
			}
		case pass.shedStuck:
			if err != nil || outcome != shedengine.Stuck || strings.HasPrefix(pointer.Reason, shedadapters.DecisionHaltPrefix) {
				t.Fatalf("pass %d: Call() = %q, %v (%s); want the shed's Stuck with no decision prefix", i+1, outcome, err, pointer.Reason)
			}
		case pass.halt != nil:
			requireStuck(t, outcome, pointer, err, true, pass.halt...)
			requireDeferPrefix(t, pointer.Reason, pass.deferred)
		default:
			if err != nil || outcome != shedengine.Done || !strings.Contains(pointer.Reason, pass.reason) {
				t.Fatalf("pass %d: Call() = %q, %v (%s); want Done naming %q", i+1, outcome, err, pointer.Reason, pass.reason)
			}
		}
		for _, text := range pass.absent {
			if strings.Contains(pointer.Reason, text) {
				t.Errorf("pass %d: reason %q names %q; want it left out", i+1, pointer.Reason, text)
			}
		}
		if a.seats.Calls != pass.judges {
			t.Fatalf("pass %d: %d judge runs; want %d", i+1, a.seats.Calls, pass.judges)
		}
		if pass.check != nil {
			pass.check(t, a, pointer.Reason)
		}
	}
}

func TestDriftVerify(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := slices.Concat(
		noJudgeRows(),
		preJudgeHaltRows(),
		rulingRows(),
		haltFindingsRows(),
		commandRows(),
		loosenedRows(),
		openSessionRows(),
		judgeEditRows(),
		unjudgedEditRows(),
		parentAskRows(),
	)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t)
		})
	}
}

// noJudgeRows returns the rows for the passes that are Done with no capture, compare or judge.
func noJudgeRows() []verifyCase {
	noJudge := func(name string, change func(*ScopeRecord), wantReason string) verifyCase {
		return verifyCase{
			name: name,
			seed: func(_ *testing.T, a *askingJudge) {
				if change != nil {
					scope := countedScope()
					change(&scope)
					a.seed(scope, verifyBaseline)
				}
				a.current = verifyChanged
			},
			passes: []verifyPass{{reason: wantReason, check: func(t *testing.T, a *askingJudge, _ string) {
				if a.captures != 0 || a.compares != 0 || !a.untouched() {
					t.Errorf("%d captures, %d compares, judge untouched %v; want no capture, no compare and no judge", a.captures, a.compares, a.untouched())
				}
			}}},
		}
	}
	commits := 0
	return []verifyCase{
		noJudge("no scope record", nil, "no scope is recorded"),
		noJudge("scope off names its source", func(s *ScopeRecord) { s.Scope, s.ScopeSource = ScopeOff, "drift.scope" }, "set by drift.scope"),
		noJudge("a deferred capture", func(s *ScopeRecord) { s.Deferred = true }, "deferred"),
		noJudge("a deferred capture under command", func(s *ScopeRecord) { s.Deferred, s.Diff = true, DiffCommand }, "deferred"),
		noJudge("a waiver", func(s *ScopeRecord) { s.WaivedAt, s.WaivedReason = checkedAt, "no profile" }, "no profile"),
		noJudge("the head of the last pass with no amendment since", func(s *ScopeRecord) { s.LastPassHead = "code-head-0" }, "code-head-0"),
		{
			name: "drift switched off makes no commit and no capture",
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				commits = len(a.store.commits)
				a.config.Enabled = false
			},
			passes: []verifyPass{{reason: "drift.enabled = false", check: func(t *testing.T, a *askingJudge, _ string) {
				if len(a.store.commits) != commits || a.captures != 0 {
					t.Errorf("%d new commits, %d captures; want none", len(a.store.commits)-commits, a.captures)
				}
			}}},
		},
	}
}

// preJudgeHaltRows returns the rows for the passes that stop for the parent before any judge.
func preJudgeHaltRows() []verifyCase {
	halt := func(name string, seed func(t *testing.T, a *askingJudge), pass verifyPass, check func(t *testing.T, a *askingJudge)) verifyCase {
		pass.check = func(t *testing.T, a *askingJudge, _ string) {
			if !a.untouched() || a.compares != 0 {
				t.Errorf("judge untouched %v, %d compares; want no judge and no compare", a.untouched(), a.compares)
			}
			if check != nil {
				check(t, a)
			}
		}
		return verifyCase{name: name, seed: seed, passes: []verifyPass{pass}}
	}
	removeAll := func(t *testing.T, path string) {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
	}
	changed := func(expected string) func(*testing.T, *askingJudge) {
		return func(_ *testing.T, a *askingJudge) { a.seedChanged(expected) }
	}
	underRows := func(rows []string, expected string) func(*testing.T, *askingJudge) {
		return func(_ *testing.T, a *askingJudge) {
			a.deps.Rows = rows
			a.seedChanged(expected)
		}
	}
	return []verifyCase{
		halt("a records mismatch", func(t *testing.T, a *askingJudge) {
			a.seedChanged(expectsY)
			filekit.Write(t, a.paths.Scope, `{"scope":"full","awaited_at":"2026-01-01T00:00:00Z","diff":"lines"}`)
		}, verifyPass{halt: []string{"differ from their newest committed copy", "lym drift amend <slug> --restore", "lym loom resume"}}, nil),
		halt("a capture that never counted", func(_ *testing.T, a *askingJudge) {
			scope := countedScope()
			scope.AwaitedAt = ""
			a.seed(scope, verifyBaseline)
		}, verifyPass{halt: []string{"never counted", "lym drift defer", "lym loom resume"}, deferred: true}, nil),
		halt("a missing baseline with no capture record", func(t *testing.T, a *askingJudge) {
			a.seedChanged(expectsY)
			removeAll(t, a.paths.BaselineDir)
			removeAll(t, a.paths.Capture)
		}, verifyPass{halt: []string{"baseline directory", "lym drift defer", "lym loom resume"}, deferred: true}, nil),
		halt("an edited baseline", func(t *testing.T, a *askingJudge) {
			a.seedChanged(expectsY)
			writeTree(t, a.paths.BaselineDir, map[string]string{"a.txt": "x=1\ny=9\n"})
		}, verifyPass{halt: []string{"no longer matches", "lym drift defer"}, deferred: true}, nil),
		halt("an expectation with no seal commit", func(t *testing.T, a *askingJudge) {
			a.seedChanged("")
			writeTree(t, filepath.Dir(a.paths.Expected), map[string]string{expectedFileName: expectsY})
		}, verifyPass{halt: []string{"no commit sealed it", "lym drift amend <slug> --discard"}}, func(t *testing.T, a *askingJudge) {
			if a.scope().Unsealed {
				t.Errorf("the scope record reads unsealed beside an expected.yaml; want it left unmarked")
			}
		}),
		halt("a failed current capture", func(_ *testing.T, a *askingJudge) {
			a.seedChanged(expectsY)
			a.captureFails = true
		}, verifyPass{halt: []string{"exit 3", "/logs/current.log", "lym loom resume", "lym loom goto --to Darn-Write then lym loom resume", "lym drift defer"}, deferred: true}, nil),
		halt("an unexpected cell of an unsealed run under darn's rows", changed(""),
			verifyPass{halt: []string{`changed in case "a.txt"`, `key "y"`, `old "2"`, `new "3"`, "lym drift amend <slug>", "lym loom goto --to Darn-Write then lym loom resume"}},
			func(t *testing.T, a *askingJudge) {
				scope := a.scope()
				if !scope.Unsealed || scope.LastCheck.Passed || scope.LastCheck.Unexpected != 1 || scope.LastCheck.Changed != 1 {
					t.Errorf("scope = unsealed %v, last check %+v; want an unsealed run whose last check found one unexpected cell", scope.Unsealed, scope.LastCheck)
				}
			}),
		halt("an unexpected cell under tapestry's rows", underRows(tapestryRows, expectsX),
			verifyPass{halt: []string{`key "y"`, "lym drift amend <slug>", "lym loom goto --to Weave then lym loom resume"}, absent: []string{"Darn-Write"}}, nil),
		halt("an unexpected cell under sampler's rows", underRows(samplerRows, expectsX),
			verifyPass{halt: []string{`key "y"`, "lym drift amend <slug>", "lym loom goto --to Sampler-Session then lym loom resume"}, absent: []string{"Darn-Write", "Weave"}}, nil),
		halt("a stored ruling of does not match", func(_ *testing.T, a *askingJudge) {
			a.seedChanged(expectsY)
			a.storeRuling(JudgedTuple{Case: "a.txt", Identity: Identity{Key: "y", N: 1}, Kind: CellChanged, Old: "2", New: "3", Ruling: RulingNoMatch, Reason: "wrong direction"})
		}, verifyPass{halt: []string{`key "y"`, "wrong direction", "lym drift amend <slug>", "lym loom goto --to Darn-Write then lym loom resume"}}, nil),
	}
}

// rulingRows returns the rows for the passes over stored rulings,
// the judge's request and its rulings in the lines mode.
func rulingRows() []verifyCase {
	storedMatch := func(name string, current map[string]string, judges, wantTuples, wantReused int) verifyCase {
		return verifyCase{
			name: name,
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.current = current
				a.storeRuling(JudgedTuple{Case: "a.txt", Identity: Identity{Key: "y", N: 1}, Kind: CellChanged, Old: "2", New: "3", Ruling: RulingMatches, Reason: "seeded"})
			},
			passes: []verifyPass{{judges: judges, check: func(t *testing.T, a *askingJudge, _ string) {
				scope, judged := a.records().Scope, a.records().Judged
				if !scope.LastCheck.Passed || scope.LastPassHead != "code-head-0" || scope.LastPassAmendments != 0 || scope.LastCheck.At != checkedAt {
					t.Errorf("scope = last check %+v, last pass %q at %d amendments; want a pass at code-head-0 with none", scope.LastCheck, scope.LastPassHead, scope.LastPassAmendments)
				}
				if len(judged.Tuples) != wantTuples || scope.LastCheck.Reused != wantReused || scope.LastCheck.Expected != 1 {
					t.Errorf("%d stored tuples and %d reused in %+v; want %d and %d", len(judged.Tuples), scope.LastCheck.Reused, scope.LastCheck, wantTuples, wantReused)
				}
			}}},
		}
	}
	wantRange := JudgedRange{Case: "a.txt", Range: "1-", Why: "the free text is rewritten", Checked: "first look", At: checkedAt}
	var recorded ScopeRecord
	return []verifyCase{
		storedMatch("a reproduced tuple reuses its stored ruling", verifyChanged, 0, 1, 1),
		storedMatch("a changed new value is judged again", map[string]string{"a.txt": "x=1\ny=4\n"}, 1, 2, 0),
		{
			name: "a cell with no stored ruling spawns one judge whose request lists it",
			seed: func(t *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				writeTree(t, filepath.Dir(a.paths.Judgement), map[string]string{judgementFileName: "spawn_id: stale\n"})
			},
			passes: []verifyPass{{judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
				if len(a.requests) != 1 {
					t.Fatalf("%d requests; want one judge", len(a.requests))
				}
				request := a.requests[0]
				wantCell := JudgeCell{ID: "c1", Case: "a.txt", Identity: JudgeIdentity{Key: "y", N: 1}, Kind: CellChanged, Old: "2", New: "3", Why: "tuned the setting"}
				if !strings.HasPrefix(request.SpawnID, "judge-") || request.Mode != DiffLines || !slices.Equal(request.Cells, []JudgeCell{wantCell}) || request.Expectation != expectsY || request.Amendments != "" {
					t.Errorf("request = %+v; want one lines-mode cell %+v under a fresh spawn id with the sealed expectation and no amendments", request, wantCell)
				}
				if a.compares != 0 {
					t.Errorf("%d compares under diff lines; want none", a.compares)
				}
				if a.judgementPresent[0] {
					t.Errorf("a stale judgement.yaml was still there when the judge arrived; want it removed before the spawn")
				}
				if mark := a.marksAtArrival[0]; !mark.Open || mark.SpawnID != request.SpawnID {
					t.Errorf("session mark at the judge's arrival = %+v; want it open under the request's spawn id %q", mark, request.SpawnID)
				}
				if _, found, err := ReadJudgeSnapshot(a.deps); err != nil || !found {
					t.Errorf("ReadJudgeSnapshot() = _, %v, %v; want the snapshot taken before the spawn", found, err)
				}
				requireJudgeGates(t, a, 0, "judgement")

				scope, judged := a.records().Scope, a.records().Judged
				wantTuple := JudgedTuple{Case: "a.txt", Identity: Identity{Key: "y", N: 1}, Kind: CellChanged, Old: "2", New: "3", Ruling: RulingMatches, Reason: judgedReason, At: checkedAt}
				if !slices.Equal(judged.Tuples, []JudgedTuple{wantTuple}) {
					t.Errorf("stored tuples = %+v; want %+v", judged.Tuples, wantTuple)
				}
				if scope.JudgeSession.Open || !scope.LastCheck.Passed || scope.LastCheck.Matched != 1 || scope.LastPassHead != "code-head-0" {
					t.Errorf("scope = mark %+v, last check %+v, last pass %q; want a closed mark and a pass with one matched cell", scope.JudgeSession, scope.LastCheck, scope.LastPassHead)
				}
				if !a.judgementGone() {
					t.Errorf("judgement.yaml is still there after the Done; want it removed once the rulings are stored")
				}
			}}},
		},
		{
			name: "a snapshot that fails on a fresh judge session leaves no session mark open",
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.checkoutsErr = errors.New("checkouts unreadable")
			},
			passes: []verifyPass{{fails: true, check: func(t *testing.T, a *askingJudge, _ string) {
				if a.scope().JudgeSession.Open {
					t.Errorf("mark %+v after the failed snapshot; want no open mark", a.scope().JudgeSession)
				}
			}}},
		},
		{
			name: "a judge ruling does not match stops naming the cell and stores the ruling",
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.rulings = map[string]Ruling{"a.txt y": RulingNoMatch}
			},
			passes: []verifyPass{{
				halt:   []string{`key "y"`, judgedReason, "lym drift amend <slug>", "lym loom goto --to Darn-Write then lym loom resume"},
				judges: 1,
				check: func(t *testing.T, a *askingJudge, _ string) {
					scope, judged := a.records().Scope, a.records().Judged
					if len(judged.Tuples) != 1 || judged.Tuples[0].Ruling != RulingNoMatch {
						t.Errorf("stored tuples = %+v; want the one ruling of does not match", judged.Tuples)
					}
					if scope.JudgeSession.Open || scope.LastCheck.Passed || scope.LastPassHead != "" {
						t.Errorf("scope = mark %+v, last check %+v, last pass %q; want a closed mark and no pass", scope.JudgeSession, scope.LastCheck, scope.LastPassHead)
					}
					if !a.judgementGone() {
						t.Errorf("judgement.yaml is still there after the does-not-match Stuck; want it removed once the rulings are stored")
					}
				},
			}},
		},
		{
			name: "a cell of an added case names the case's file in the current capture",
			seed: func(_ *testing.T, a *askingJudge) {
				a.seed(countedScope(), map[string]string{"a.txt": "x=1\n"})
				a.seal("added:\n  - case: b.txt\n    why: the task adds b\n")
				a.current = map[string]string{"a.txt": "x=1\n", "b.txt": "x=1\n"}
			},
			passes: []verifyPass{{judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
				want := JudgeCell{ID: "c1", Case: "b.txt", Kind: CellAddedCase, Why: "the task adds b", File: filepath.Join(a.captureDir, "b.txt")}
				if len(a.requests) != 1 || !slices.Equal(a.requests[0].Cells, []JudgeCell{want}) {
					t.Errorf("requests = %+v; want the one added-case cell %+v", a.requests, want)
				}
			}}},
		},
		{
			name: "an open range is stored with its why and the judge's sentence, and a later listing replaces it",
			seed: func(_ *testing.T, a *askingJudge) {
				a.seed(countedScope(), map[string]string{"a.txt": "x=1\nfree\nmore\n"})
				a.seal("cases:\n  a.txt:\n    lines:\n      - range: \"1-\"\n        why: the free text is rewritten\n")
				a.current = map[string]string{"a.txt": "x=1\nfree2\nmore2\n"}
				a.rangeChecked = "first look"
			},
			passes: []verifyPass{
				{judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
					wantOpen := []JudgeOpenRange{{Case: "a.txt", Range: "1-", Why: "the free text is rewritten"}}
					if len(a.requests) != 1 || !slices.Equal(a.requests[0].OpenRanges, wantOpen) {
						t.Fatalf("requests = %+v; want the one open range %+v listed once for both cells", a.requests, wantOpen)
					}
					if got := a.records().Judged.Ranges; !slices.Equal(got, []JudgedRange{wantRange}) {
						t.Errorf("stored ranges = %+v; want %+v", got, wantRange)
					}
				}},
				{
					before: func(_ *testing.T, a *askingJudge) {
						a.moveHead("code-head-1")
						a.current = map[string]string{"a.txt": "x=1\nfree3\nmore3\n"}
						a.rangeChecked = "second look"
					},
					judges: 2,
					check: func(t *testing.T, a *askingJudge, _ string) {
						want := wantRange
						want.Checked = "second look"
						if got := a.records().Judged.Ranges; !slices.Equal(got, []JudgedRange{want}) {
							t.Errorf("stored ranges after a later judge = %+v; want the one range replaced by %+v", got, want)
						}
					},
				},
			},
		},
		{
			name: "a record with no diff records the config's, and a later config change moves neither",
			seed: func(_ *testing.T, a *askingJudge) {
				scope := countedScope()
				scope.Diff, scope.KeyPatterns = "", nil
				a.seed(scope, verifyBaseline)
				a.current = verifyBaseline
				a.config.Volatile = Volatile{Files: []string{"_source.txt"}}
			},
			passes: []verifyPass{
				{check: func(t *testing.T, a *askingJudge, _ string) {
					recorded = a.scope()
					if recorded.Diff != DiffLines || !slices.Equal(recorded.KeyPatterns, []string{keyValuePattern}) || !slices.Equal(recorded.Volatile.Files, a.config.Volatile.Files) {
						t.Fatalf("scope diff %q, patterns %q and volatile %+v; want the config's %q, %q and %+v", recorded.Diff, recorded.KeyPatterns, recorded.Volatile, DiffLines, keyValuePattern, a.config.Volatile)
					}
				}},
				{
					before: func(_ *testing.T, a *askingJudge) {
						a.config.Diff, a.config.KeyPatterns, a.config.Volatile = DiffCommand, []string{`^(?P<key>\w+):(?P<value>.*)$`}, Volatile{}
						a.moveHead("code-head-1")
					},
					check: func(t *testing.T, a *askingJudge, _ string) {
						if again := a.scope(); again.Diff != DiffLines || !slices.Equal(again.KeyPatterns, recorded.KeyPatterns) || !slices.Equal(again.Volatile.Files, recorded.Volatile.Files) {
							t.Errorf("scope diff %q, patterns %q and volatile %+v after the config changed; want %q, %q and %+v kept", again.Diff, again.KeyPatterns, again.Volatile, DiffLines, recorded.KeyPatterns, recorded.Volatile)
						}
					},
				},
			},
		},
		{
			name: "the Drift-Recheck row runs the same pass",
			seed: func(_ *testing.T, a *askingJudge) {
				a.row = "Drift-Recheck"
				a.seedChanged(expectsY)
			},
			passes: []verifyPass{{judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
				if !a.records().Scope.LastCheck.Passed {
					t.Errorf("last check %+v; want a pass", a.records().Scope.LastCheck)
				}
			}}},
		},
		{
			name: "a judgement entry that fails every attempt ends Stuck and the next entry respawns the judge",
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.badJudgement = true
			},
			passes: []verifyPass{
				{shedStuck: true, judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
					if !a.scope().JudgeSession.Open || len(a.records().Judged.Tuples) != 0 {
						t.Fatalf("scope mark %+v and %d tuples; want the mark left open and nothing stored", a.scope().JudgeSession, len(a.records().Judged.Tuples))
					}
				}},
				{
					before: func(_ *testing.T, a *askingJudge) { a.badJudgement = false },
					judges: 2,
					check: func(t *testing.T, a *askingJudge, _ string) {
						if a.requests[len(a.requests)-1].SpawnID != a.requests[0].SpawnID {
							t.Errorf("spawn ids %q and %q; want a respawn under the same spawn id", a.requests[0].SpawnID, a.requests[len(a.requests)-1].SpawnID)
						}
					},
				},
			},
		},
	}
}

// haltFindingsRows returns the rows for the halts over many ruled cells.
// Each halt leads with the way forward, groups the cells, caps the text and writes every one to the findings file.
func haltFindingsRows() []verifyCase {
	const rows, cases = 150, 100
	var repeatedBase, repeatedNow strings.Builder
	for i := range rows {
		fmt.Fprintf(&repeatedBase, "t=%d\n", i)
		fmt.Fprintf(&repeatedNow, "t=%d\n", i+1)
	}
	manyBase, manyNow := map[string]string{}, map[string]string{}
	var manyExpected strings.Builder
	manyRulings := map[string]Ruling{}
	manyExpected.WriteString("cases:\n")
	for i := range cases {
		name := fmt.Sprintf("c%03d.txt", i)
		manyBase[name], manyNow[name] = "y=2\n", "y=3\n"
		fmt.Fprintf(&manyExpected, "  %s:\n    keys:\n      - key: y\n        why: tuned the setting\n", name)
		manyRulings[name+" y"] = RulingNoMatch
	}
	const repeatedExpected = "cases:\n  a.txt:\n    keys:\n      - key: t\n        why: shifted the series\n"
	repeatedFragments := []string{
		fmt.Sprintf("%d findings", rows),
		fmt.Sprintf(`changed in case "a.txt" at key "t" n 1 to %d, %d rows, first old "0", new "1", last old "%d", new "%d": compared the old and the new value`, rows, rows, rows-1, rows),
	}
	repeatedLast := fmt.Sprintf(`changed in case "a.txt" at key "t" n %d: old "%d", new "%d": compared the old and the new value`, rows, rows-1, rows)
	manyLast := fmt.Sprintf(`changed in case "c%03d.txt" at key "y": old "2", new "3": compared the old and the new value`, cases-1)

	// ruled is one variant of a halt over ruled cells: the files, the judge's rulings and what the halt must hold.
	type ruled struct {
		name      string
		baseline  map[string]string
		current   map[string]string
		expected  string
		rulings   map[string]Ruling
		findings  int
		fragments []string
		shown     int
		// reasonOf sets the judge's reason per cell, and reversed makes it rule the cells in reverse order.
		reasonOf func(cell JudgeCell) string
		reversed bool
		// groups is how many findings the reason carries, those it leaves out included.
		groups int
		// inFile holds the exact line of a cell the reason leaves out, which the findings file must still hold.
		inFile []string
		// absent holds text the reason must not carry.
		absent []string
		// cutToTheLimit says the one finding passes the limit, so the reason ends it with an ellipsis.
		cutToTheLimit bool
	}
	variants := []ruled{
		{
			name:      "a repeated key is one group",
			baseline:  map[string]string{"a.txt": repeatedBase.String()},
			current:   map[string]string{"a.txt": repeatedNow.String()},
			expected:  repeatedExpected,
			rulings:   map[string]Ruling{"a.txt t": RulingNoMatch},
			findings:  rows,
			fragments: repeatedFragments,
			shown:     1,
			groups:    1,
			inFile:    []string{repeatedLast},
		},
		{
			name:      "group ends follow the rows when the judge rules them out of order",
			baseline:  map[string]string{"a.txt": repeatedBase.String()},
			current:   map[string]string{"a.txt": repeatedNow.String()},
			expected:  repeatedExpected,
			rulings:   map[string]Ruling{"a.txt t": RulingNoMatch},
			reversed:  true,
			findings:  rows,
			fragments: repeatedFragments,
			shown:     1,
			groups:    1,
			inFile:    []string{repeatedLast},
		},
		{
			name:      "many groups are capped",
			baseline:  manyBase,
			current:   manyNow,
			expected:  manyExpected.String(),
			rulings:   manyRulings,
			findings:  cases,
			fragments: []string{fmt.Sprintf("%d findings", cases), " more; every finding is in "},
			groups:    cases,
			inFile:    []string{manyLast},
		},
		{
			name:     "cells that differ only in reason stay apart",
			baseline: map[string]string{"a.txt": "t=0\nt=1\nt=2\nt=3\n"},
			current:  map[string]string{"a.txt": "t=1\nt=2\nt=3\nt=4\n"},
			expected: repeatedExpected,
			rulings:  map[string]Ruling{"a.txt t": RulingNoMatch},
			reasonOf: func(cell JudgeCell) string {
				if cell.Identity.N <= 2 {
					return "reason A"
				}
				return "reason B"
			},
			findings: 4,
			fragments: []string{
				`changed in case "a.txt" at key "t" n 1 to 2, 2 rows, first old "0", new "1", last old "1", new "2": reason A`,
				`changed in case "a.txt" at key "t" n 3 to 4, 2 rows, first old "2", new "3", last old "3", new "4": reason B`,
			},
			groups: 2,
		},
		{
			name:      "unkeyed lines word a line range",
			baseline:  map[string]string{"a.txt": "alpha\nbeta\ngamma\n"},
			current:   map[string]string{"a.txt": "ALPHA\nBETA\ngamma\n"},
			expected:  "cases:\n  a.txt:\n    lines:\n      - range: \"1-\"\n        why: the free text is rewritten\n",
			rulings:   map[string]Ruling{"a.txt ": RulingNoMatch},
			findings:  2,
			fragments: []string{`changed in case "a.txt" at lines #1 to #2, 2 rows, first old "alpha", new "ALPHA", last old "beta", new "BETA": compared the old and the new value`},
			groups:    1,
		},
		{
			name:     "added cases stay one finding each",
			baseline: map[string]string{"a.txt": "x=1\n"},
			current:  map[string]string{"a.txt": "x=1\n", "b.txt": "x=1\n", "c.txt": "x=1\n"},
			expected: "added:\n  - case: b.txt\n    why: the task adds b\n  - case: c.txt\n    why: the task adds c\n",
			rulings:  map[string]Ruling{"b.txt ": RulingNoMatch, "c.txt ": RulingNoMatch},
			findings: 2,
			fragments: []string{
				`added case "b.txt": compared the old and the new value`,
				`added case "c.txt": compared the old and the new value`,
			},
			groups: 2,
			absent: []string{" rows,"},
		},
		{
			name:          "a long finding is cut to the limit",
			baseline:      map[string]string{"a.txt": "y=2\n"},
			current:       map[string]string{"a.txt": "y=3\n"},
			expected:      expectsY,
			rulings:       map[string]Ruling{"a.txt y": RulingNoMatch},
			reasonOf:      func(JudgeCell) string { return strings.Repeat("x", 2*haltFindingsLimit) },
			findings:      1,
			groups:        1,
			cutToTheLimit: true,
		},
	}

	var table []verifyCase
	for _, tt := range variants {
		check := func(t *testing.T, a *askingJudge, reason string) {
			findingsRel, relErr := filepath.Rel(a.deps.WorktreeRoot, a.paths.Findings)
			if relErr != nil {
				t.Fatal(relErr)
			}
			if want := "every finding is in " + filepath.ToSlash(findingsRel); !strings.Contains(reason, want) {
				t.Errorf("reason %q does not name %q", reason, want)
			}
			if way, findings := strings.Index(reason, "way forward"), strings.Index(reason, "findings: "); way < 0 || way > findings {
				t.Errorf("reason %q puts the way forward at %d and the findings at %d; want the way forward first", reason, way, findings)
			}
			if limit := haltFindingsLimit + 1000; len(reason) > limit {
				t.Errorf("reason is %d characters; want at most %d", len(reason), limit)
			}
			if tt.shown > 0 {
				if got := strings.Count(reason, judgedReason); got != tt.shown {
					t.Errorf("reason carries %d rulings; want %d", got, tt.shown)
				}
			}

			const findingsMark, findingsEnd = "findings: ", "; every finding is in "
			start := strings.Index(reason, findingsMark) + len(findingsMark)
			part := reason[start:strings.Index(reason, findingsEnd)]
			if len(part) > haltFindingsLimit {
				t.Errorf("the findings part is %d characters; want at most %d", len(part), haltFindingsLimit)
			}
			if got := strings.HasSuffix(part, findingsEllipsis); got != tt.cutToTheLimit {
				t.Errorf("the findings part %q ends with the ellipsis = %v; want %v", part, got, tt.cutToTheLimit)
			}
			pieces, omitted := strings.Split(part, findingsSeparator), 0
			if note := pieces[len(pieces)-1]; strings.HasPrefix(note, "and ") {
				if _, scanErr := fmt.Sscanf(note, "and %d more", &omitted); scanErr != nil {
					t.Fatalf("read the omission note %q: %v", note, scanErr)
				}
				pieces = pieces[:len(pieces)-1]
			}
			if got := len(pieces) + omitted; got != tt.groups {
				t.Errorf("the findings part carries %d findings and omits %d, %d in all; want %d", len(pieces), omitted, got, tt.groups)
			}

			data := readFileString(t, a.paths.Findings)
			if got := strings.Count(data, "\n- "); got != tt.findings {
				t.Errorf("the findings file holds %d findings; want %d", got, tt.findings)
			}
			for _, line := range tt.inFile {
				if !strings.Contains(data, "\n- "+line+"\n") {
					t.Errorf("the findings file lacks the line %q", line)
				}
			}
		}
		table = append(table, verifyCase{
			name: tt.name,
			seed: func(_ *testing.T, a *askingJudge) {
				a.seed(countedScope(), tt.baseline)
				a.seal(tt.expected)
				a.current = tt.current
				a.rulings = tt.rulings
				a.reasonOf, a.reverseCells = tt.reasonOf, tt.reversed
			},
			// The shared fragment keeps halt non-nil for a variant with none of its own, so its pass must still be Stuck.
			passes: []verifyPass{{halt: append([]string{"every finding is in "}, tt.fragments...), absent: tt.absent, judges: 1, check: check}},
		})
	}
	return table
}

// commandRows returns the rows for the passes under diff command, where the compare decides
// and the judge rules each case.
func commandRows() []verifyCase {
	const amended = "cases:\n  b.txt:\n    why: the amendment explains b\n"
	change := func(t *testing.T, a *askingJudge, mutate func(*ScopeRecord, *JudgedRecord)) {
		t.Helper()
		err := WriteRecords(a.deps, func(scope *ScopeRecord, judged *JudgedRecord) error {
			mutate(scope, judged)
			return nil
		})
		if err != nil {
			t.Fatalf("WriteRecords() = %v; want nil", err)
		}
	}
	wrongDirection := JudgedCase{CodeHead: "code-head-0", Case: "a.txt", Ruling: RulingNoMatch, Reason: "wrong direction", At: "2026-01-01T06:00:00Z"}

	unmatched := func(name string, ruling Ruling) verifyCase {
		return verifyCase{
			name: name,
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedCommand()
				a.caseRulings = map[string]Ruling{"a.txt": ruling}
			},
			passes: []verifyPass{{
				halt:   []string{`case "a.txt"`, string(ruling), judgedReason, "lym drift amend <slug>", "lym loom goto --to Darn-Write then lym loom resume"},
				judges: 1,
				check: func(t *testing.T, a *askingJudge, _ string) {
					want := JudgedCase{CodeHead: "code-head-0", Case: "a.txt", Ruling: ruling, Reason: judgedReason, At: checkedAt}
					if got := a.records().Judged.Cases; !slices.Equal(got, []JudgedCase{want}) {
						t.Errorf("stored cases = %+v; want %+v", got, want)
					}
					scope := a.scope()
					if scope.JudgeSession.Open || scope.LastCheck.Passed || scope.LastPassHead != "" {
						t.Errorf("scope = mark %+v, last check %+v, last pass %q; want a closed mark and no pass", scope.JudgeSession, scope.LastCheck, scope.LastPassHead)
					}
					if !a.judgementGone() {
						t.Errorf("judgement.yaml is still there after the Stuck; want it removed once the rulings are stored")
					}
				},
			}},
		}
	}
	// stored says a non-matching ruling on the marked case is already stored at the code head;
	// ruling is what the judge gives the marked case.
	marked := func(name string, stored bool, ruling Ruling) verifyCase {
		return verifyCase{
			name: name,
			seed: func(t *testing.T, a *askingJudge) {
				a.seedCommand()
				change(t, a, func(scope *ScopeRecord, judged *JudgedRecord) {
					scope.Metadata = Volatile{Files: []string{"a.txt"}}
					if stored {
						judged.Cases = []JudgedCase{wrongDirection}
					}
				})
				a.caseRulings = map[string]Ruling{"a.txt": ruling}
			},
			passes: []verifyPass{{judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
				scope := a.scope()
				if len(a.records().Judged.Cases) != 0 || !scope.LastCheck.Passed || scope.LastCheck.Matched != 1 {
					t.Errorf("stored cases %+v, last check %+v; want no stored ruling and a pass with one matched case", a.records().Judged.Cases, scope.LastCheck)
				}
			}}},
		}
	}
	return []verifyCase{
		{
			name: "a passing compare is Done with no judge and no capture",
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedCommand()
				a.compare = passingCompare
			},
			passes: []verifyPass{{check: func(t *testing.T, a *askingJudge, _ string) {
				scope := a.scope()
				if a.compares != 1 || a.captures != 0 || !a.untouched() {
					t.Errorf("%d compares, %d captures, judge untouched %v; want one compare, no capture and no judge", a.compares, a.captures, a.untouched())
				}
				if !scope.LastCheck.Passed || scope.LastCheck.Mode != DiffCommand || scope.LastPassHead != "code-head-0" {
					t.Errorf("last check %+v, last pass %q; want a command-mode pass at code-head-0", scope.LastCheck, scope.LastPassHead)
				}
			}}},
		},
		{
			name: "a failing compare spawns one judge over the log, expectation and amendments, and all matches records the pass",
			seed: func(t *testing.T, a *askingJudge) {
				a.seedCommand()
				change(t, a, func(scope *ScopeRecord, _ *JudgedRecord) {
					scope.Amendments = []Amendment{{By: "parent", At: "2026-01-01T12:00:00Z", Kind: amendmentKindEntries, Entries: amended}}
				})
				a.caseRulings = map[string]Ruling{"a.txt": RulingMatches}
			},
			passes: []verifyPass{
				{judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
					if len(a.requests) != 1 {
						t.Fatalf("%d requests; want one judge", len(a.requests))
					}
					request := a.requests[0]
					wantAmendments := "# amendment entries by parent at 2026-01-01T12:00:00Z\n" + amended
					if request.Mode != DiffCommand || request.CompareLog != failingCompare.Log || request.Expectation != expectsCommandCase || request.Amendments != wantAmendments || len(request.Cells) != 0 {
						t.Errorf("request = %+v; want the command mode, the compare's log, the sealed expectation, the amendments as text and no cells", request)
					}
					scope := a.scope()
					if len(a.records().Judged.Cases) != 0 || scope.JudgeSession.Open || !scope.LastCheck.Passed || scope.LastCheck.CompareExit != 1 || scope.LastCheck.Matched != 1 {
						t.Errorf("cases %+v, mark %+v, last check %+v; want no stored ruling, a closed mark and a pass with one matched case", a.records().Judged.Cases, scope.JudgeSession, scope.LastCheck)
					}
					if !a.judgementGone() {
						t.Errorf("judgement.yaml is still there after the Done; want it removed once the rulings are stored")
					}
				}},
				// A second entry at the same head reuses the pass with no compare and no judge.
				{judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
					if a.compares != 1 {
						t.Errorf("%d compares after a second entry at the same head; want the pass reused", a.compares)
					}
				}},
			},
		},
		unmatched("a case ruling of unexpected stops naming the case and is stored", RulingUnexpected),
		unmatched("a case ruling of does not match stops naming the case and is stored", RulingNoMatch),
		{
			name: "a stored ruling stops a resumed row with no judge, also after a rejection, and entries recorded since judge the case again",
			seed: func(t *testing.T, a *askingJudge) {
				a.seedCommand()
				change(t, a, func(_ *ScopeRecord, judged *JudgedRecord) { judged.Cases = []JudgedCase{wrongDirection} })
			},
			passes: []verifyPass{
				{halt: []string{`case "a.txt"`, "wrong direction", "lym drift amend <slug>"}, check: func(t *testing.T, a *askingJudge, _ string) {
					if !a.untouched() || a.compares != 1 {
						t.Fatalf("judge untouched %v, %d compares; want the compare run once and no judge", a.untouched(), a.compares)
					}
				}},
				{
					before: func(t *testing.T, a *askingJudge) {
						change(t, a, func(scope *ScopeRecord, _ *JudgedRecord) {
							scope.Amendments = []Amendment{{By: "parent", At: "2026-01-02T00:00:00Z", Kind: amendmentKindReject, Why: "a.txt must not change"}}
						})
					},
					halt: []string{`case "a.txt"`, "wrong direction"},
				},
				{
					before: func(t *testing.T, a *askingJudge) {
						change(t, a, func(scope *ScopeRecord, _ *JudgedRecord) {
							scope.Amendments = []Amendment{{By: "parent", At: "2026-01-02T00:00:00Z", Kind: amendmentKindEntries, Entries: expectsCommandCase}}
						})
						a.caseRulings = map[string]Ruling{"a.txt": RulingMatches}
					},
					judges: 1,
					check: func(t *testing.T, a *askingJudge, _ string) {
						if got := a.records().Judged.Cases; len(got) != 0 {
							t.Errorf("stored cases %+v; want the old ruling dropped once the case matches", got)
						}
					},
				},
			},
		},
		marked("a stored ruling on a case the metadata marks stops nothing", true, RulingMatches),
		marked("a judge's does not match on a case the metadata marks counts as matches", false, RulingNoMatch),
	}
}

// loosenedRows returns the rows for the passes over a loosened check in the review range.
func loosenedRows() []verifyCase {
	const limitsTest = "limits_test.go"
	const trailer = "Loosened-Check: TestLimit — the limit from 5 to 50 — measured 40 under load"
	widened := []fabriclayout.FileDiff{{Path: limitsTest, Diff: "-\tlimit := 5\n+\tlimit := 50\n"}}
	uncaused := map[string][]LoosenedRuling{limitsTest: {{Test: "TestLimit", Loosened: "the limit from 5 to 50", Ruling: RulingUncaused, Reason: "no measurement is named"}}}
	caused := map[string][]LoosenedRuling{limitsTest: {{Test: "TestLimit", Loosened: "the limit from 5 to 50", Ruling: RulingCaused, Cause: "measured 40 under load", Reason: "the trailer names a measurement"}}}
	wantUncaused := LoosenedCheck{Path: limitsTest, Test: "TestLimit", Loosened: "the limit from 5 to 50", Ruling: RulingUncaused, Reason: "no measurement is named"}
	wantCaused := LoosenedCheck{Path: limitsTest, Test: "TestLimit", Loosened: "the limit from 5 to 50", Ruling: RulingCaused, Cause: "measured 40 under load", Reason: "the trailer names a measurement"}

	// unchangedCapture seeds a capture equal to the baseline with the widened limit in the range.
	unchangedCapture := func(a *askingJudge) {
		a.seed(countedScope(), verifyBaseline)
		a.current = verifyBaseline
		a.changedFiles = widened
	}
	requireStoredLoosened := func(t *testing.T, a *askingJudge) {
		t.Helper()
		judged := a.records().Judged
		if len(judged.Files) != 1 || judged.Files[0].Path != limitsTest || judged.Files[0].Key != fileRulingKey(widened[0].Diff, nil) || judged.Files[0].Ruling != RulingLoosened {
			t.Errorf("stored files = %+v; want the one loosened ruling under the key of the diff with no trailer", judged.Files)
		}
	}
	noMatchFirst := func(t *testing.T, _ *askingJudge, reason string) {
		t.Helper()
		if strings.Index(reason, "does not match") > strings.Index(reason, "has no measured cause") {
			t.Errorf("reason %q names the uncaused check before the no-match one; want the no-match reason first", reason)
		}
	}

	const movedTo = "limits_class_test.go"
	const untouchedTest = "names_test.go"
	before := fabriclayout.FileDiff{Path: movedTo, Diff: "+type limitsClass struct{}\n"}
	added := fabriclayout.FileDiff{Path: movedTo, Diff: before.Diff + "+\tif got > 5 {\n+\t\tt.Errorf(\"limit exceeded\")\n"}
	untouched := fabriclayout.FileDiff{Path: untouchedTest, Diff: "+\tname := \"limit\"\n"}
	storedUntouched := func(t *testing.T, a *askingJudge) JudgedFile {
		t.Helper()
		files := a.records().Judged.Files
		index := slices.IndexFunc(files, func(held JudgedFile) bool { return held.Path == untouchedTest })
		if index < 0 {
			t.Fatalf("stored files = %+v; want a ruling on %s", files, untouchedTest)
		}
		return files[index]
	}
	var ruledFirst JudgedFile

	// droppedChecks halts on the uncaused ruling.
	// It then judges again once a later commit adds the dropped checks as later does.
	droppedChecks := func(name string, seed func(a *askingJudge), first, later func(t *testing.T, a *askingJudge), check func(t *testing.T, a *askingJudge)) verifyCase {
		return verifyCase{
			name: name,
			seed: func(_ *testing.T, a *askingJudge) {
				unchangedCapture(a)
				a.fileRulings = uncaused
				seed(a)
			},
			passes: []verifyPass{
				{
					halt:   []string{"has no measured cause", "commit the dropped checks in a test", "has the judge rule again on a file whose stored ruling the new commits may answer"},
					judges: 1,
					check: func(t *testing.T, a *askingJudge, _ string) {
						if first != nil {
							first(t, a)
						}
					},
				},
				{
					before: func(t *testing.T, a *askingJudge) {
						a.moveHead("code-head-1")
						a.fileRulings = nil
						later(t, a)
					},
					judges: 2,
					check: func(t *testing.T, a *askingJudge, _ string) {
						if !a.scope().LastCheck.Passed {
							t.Errorf("last check = %+v; want a pass", a.scope().LastCheck)
						}
						check(t, a)
					},
				},
			},
		}
	}

	return []verifyCase{
		{
			name: "a widened limit with no trailer halts, a trailer-only commit passes, and an unchanged range reuses the ruling",
			seed: func(_ *testing.T, a *askingJudge) {
				unchangedCapture(a)
				a.commitMessages = []string{"3: widen the limit\n"}
				a.fileRulings = uncaused
			},
			passes: []verifyPass{
				{
					halt: []string{"has no measured cause", limitsTest + ": TestLimit: the limit from 5 to 50: no measurement is named",
						`"Loosened-Check: <test> — <what was loosened> — <measured cause>" trailer`, "commit a revert of the loosening", "lym loom resume"},
					judges: 1,
					check: func(t *testing.T, a *askingJudge, _ string) {
						wantFile := JudgeFile{ID: "f1", Path: limitsTest, Diff: widened[0].Diff}
						if len(a.requests) != 1 || len(a.requests[0].Cells) != 0 || !slices.Equal(a.requests[0].Files, []JudgeFile{wantFile}) || !slices.Equal(a.requests[0].CommitMessages, a.commitMessages) {
							t.Fatalf("requests = %+v; want one judge listing %+v and the range's messages, with no cell", a.requests, wantFile)
						}
						if !slices.Equal(a.changedFilesBases, []string{"review-base"}) || !slices.Equal(a.commitMessagesBases, []string{"review-base"}) || !slices.Equal(a.rangeDiffBases, []string{"review-base"}) {
							t.Errorf("ChangedFiles bases %q, CommitMessages bases %q and RangeDiff bases %q; want the review base alone, not the branch point", a.changedFilesBases, a.commitMessagesBases, a.rangeDiffBases)
						}
						requireStoredLoosened(t, a)
						if scope := a.scope(); scope.LastCheck.Passed || !slices.Equal(scope.LastCheck.Loosened, []LoosenedCheck{wantUncaused}) {
							t.Errorf("last check = %+v; want it not passed, recording %+v", scope.LastCheck, wantUncaused)
						}
					},
				},
				// A resume with no new commit halts on the stored ruling with no judge.
				{halt: []string{"has no measured cause"}, judges: 1},
				{
					before: func(_ *testing.T, a *askingJudge) {
						a.moveHead("code-head-1")
						a.commitMessages = []string{"record the cause\n\n" + trailer + "\n", "3: widen the limit\n"}
						a.fileRulings = caused
					},
					judges: 2,
					check: func(t *testing.T, a *askingJudge, _ string) {
						scope, judged := a.records().Scope, a.records().Judged
						if len(judged.Files) != 1 || judged.Files[0].Key != fileRulingKey(widened[0].Diff, []string{trailer}) {
							t.Errorf("stored files = %+v; want the one ruling replaced, under the key that holds the trailer", judged.Files)
						}
						if !scope.LastCheck.Passed || !slices.Equal(scope.LastCheck.Loosened, []LoosenedCheck{wantCaused}) {
							t.Errorf("last check = %+v; want a pass recording %+v", scope.LastCheck, wantCaused)
						}
					},
				},
				{
					before: func(_ *testing.T, a *askingJudge) { a.moveHead("code-head-2") },
					judges: 2,
					check: func(t *testing.T, a *askingJudge, _ string) {
						if !slices.Equal(a.scope().LastCheck.Loosened, []LoosenedCheck{wantCaused}) {
							t.Errorf("last check %+v over an unchanged range; want the ruling reused", a.scope().LastCheck)
						}
					},
				},
			},
		},
		droppedChecks("a later commit that adds the dropped checks to another test has the uncaused ruling judged again",
			func(a *askingJudge) {
				a.changedFiles = []fabriclayout.FileDiff{widened[0], before, untouched}
				a.commitMessages = []string{"3: widen the limit\n"}
			},
			func(t *testing.T, a *askingJudge) { ruledFirst = storedUntouched(t, a) },
			func(_ *testing.T, a *askingJudge) {
				a.changedFiles = []fabriclayout.FileDiff{widened[0], added, untouched}
				a.commitMessages = []string{"4: add the dropped checks\n", "3: widen the limit\n"}
			},
			func(t *testing.T, a *askingJudge) {
				wantFiles := []JudgeFile{{ID: "f1", Path: limitsTest, Diff: widened[0].Diff}, {ID: "f2", Path: movedTo, Diff: added.Diff}}
				if !slices.Equal(a.requests[1].Files, wantFiles) {
					t.Fatalf("requests %+v; want a second judge listing %+v", a.requests, wantFiles)
				}
				if got := storedUntouched(t, a); !reflect.DeepEqual(got, ruledFirst) {
					t.Errorf("stored ruling on %s = %+v; want it reused as %+v", untouchedTest, got, ruledFirst)
				}
				if got := a.scope().LastCheck.Loosened; len(got) != 0 {
					t.Errorf("loosened = %+v; want no loosened check", got)
				}
			}),
		droppedChecks("a later commit that adds the dropped checks in a new test file has the uncaused ruling judged again",
			func(*askingJudge) {},
			nil,
			func(_ *testing.T, a *askingJudge) { a.addedDiff = movedTo + "\n+\tif got > 5 {\n" },
			func(*testing.T, *askingJudge) {}),
		{
			name: "a ruling that names a carrying file the range adds is judged again once that file changes",
			seed: func(_ *testing.T, a *askingJudge) {
				unchangedCapture(a)
				a.addedDiff = movedTo + "\n+\tif got > 5 {\n"
				a.fileCarriedBy = map[string][]string{limitsTest: {movedTo}}
			},
			passes: []verifyPass{
				{judges: 1},
				{
					before: func(_ *testing.T, a *askingJudge) {
						a.moveHead("code-head-1")
						a.addedDiff = movedTo + "\n+type limitsClass struct{}\n"
					},
					judges: 2,
					check: func(t *testing.T, a *askingJudge, _ string) {
						wantFiles := []JudgeFile{{ID: "f1", Path: limitsTest, Diff: widened[0].Diff}}
						if !slices.Equal(a.requests[1].Files, wantFiles) {
							t.Errorf("requests %+v; want a second judge listing %+v", a.requests, wantFiles)
						}
					},
				},
			},
		},
		{
			name: "a judge ruling a cell does not match and a file uncaused halts with both reasons, the no-match one first",
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.rulings = map[string]Ruling{"a.txt y": RulingNoMatch}
				a.changedFiles = widened
				a.fileRulings = uncaused
			},
			passes: []verifyPass{{halt: []string{"does not match", "has no measured cause"}, judges: 1, check: noMatchFirst}},
		},
		{
			name: "a nil review base lists no file",
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.deps.ReviewBase = nil
				a.changedFiles = widened
				a.fileRulings = uncaused
			},
			passes: []verifyPass{{judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
				if len(a.requests) != 1 || len(a.requests[0].Files) != 0 || len(a.changedFilesBases)+len(a.commitMessagesBases)+len(a.rangeDiffBases) != 0 {
					t.Errorf("requests = %+v, range reads %q, %q and %q; want one judge for the cell alone and no range read", a.requests, a.changedFilesBases, a.commitMessagesBases, a.rangeDiffBases)
				}
			}}},
		},
		{
			name: "under command a compare that exits 0 still spawns the judge for an unruled file and halts on its uncaused ruling",
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedCommand()
				a.compare = passingCompare
				a.changedFiles = widened
				a.fileRulings = uncaused
			},
			passes: []verifyPass{{halt: []string{"has no measured cause", "lym loom resume"}, judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
				if a.compares != 1 || len(a.requests) != 1 {
					t.Fatalf("%d compares and %d requests; want one compare and one judge", a.compares, len(a.requests))
				}
				request := a.requests[0]
				if request.Mode != DiffCommand || request.CompareLog != "" || len(request.Cells) != 0 || len(request.Files) != 1 {
					t.Errorf("request = %+v; want the command mode with no compare log, no cell and the one file", request)
				}
				scope := a.scope()
				if scope.LastCheck.Passed || scope.LastCheck.CompareExit != 0 || !slices.Equal(scope.LastCheck.Loosened, []LoosenedCheck{wantUncaused}) {
					t.Errorf("last check = %+v; want it not passed, with exit 0 and %+v", scope.LastCheck, wantUncaused)
				}
			}}},
		},
		{
			name: "under command a failing compare and an uncaused file halt with the no-match reason first and store the file ruling",
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedCommand()
				a.caseRulings = map[string]Ruling{"a.txt": RulingNoMatch}
				a.changedFiles = widened
				a.fileRulings = uncaused
			},
			passes: []verifyPass{{halt: []string{"does not match", "has no measured cause"}, judges: 1, check: func(t *testing.T, a *askingJudge, reason string) {
				noMatchFirst(t, a, reason)
				requireStoredLoosened(t, a)
			}}},
		},
		{
			name: "under command a compare that exits 0 over a file already ruled reuses the ruling with no judge",
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedCommand()
				a.compare = passingCompare
				a.changedFiles = widened
				a.fileRulings = caused
			},
			passes: []verifyPass{
				{judges: 1},
				{
					before: func(_ *testing.T, a *askingJudge) { a.moveHead("code-head-1") },
					judges: 1,
					check: func(t *testing.T, a *askingJudge, _ string) {
						if !a.scope().LastCheck.Passed || !slices.Equal(a.scope().LastCheck.Loosened, []LoosenedCheck{wantCaused}) {
							t.Errorf("last check %+v over a ruled file; want a pass recording %+v", a.scope().LastCheck, wantCaused)
						}
					},
				},
			},
		},
	}
}

// openSessionRows returns the rows for the passes over a session an earlier entry left open.
func openSessionRows() []verifyCase {
	// marked seeds an open session under the spawn id judge-recorded, with the checkouts' snapshot when snapshot is set.
	marked := func(a *askingJudge, snapshot, liveChair bool) {
		a.seedChanged(expectsY)
		a.seedMark("judge-recorded", snapshot)
		a.liveChair = liveChair
	}
	requireRecordedSpawn := func(t *testing.T, a *askingJudge) {
		t.Helper()
		if len(a.requests) != 1 || a.requests[0].SpawnID != "judge-recorded" {
			t.Errorf("requests = %+v; want the one judge under the recorded spawn id", a.requests)
		}
	}
	reentered := func(name string, liveChair bool, wantRuns, wantResumes int) verifyCase {
		return verifyCase{
			name: name,
			seed: func(_ *testing.T, a *askingJudge) { marked(a, true, liveChair) },
			passes: []verifyPass{{judges: wantRuns, check: func(t *testing.T, a *askingJudge, _ string) {
				if a.seats.ResumeCalls != wantResumes || a.seats.ProbeCalls == 0 {
					t.Errorf("%d resumes and %d probes; want %d resumes and a probe", a.seats.ResumeCalls, a.seats.ProbeCalls, wantResumes)
				}
				requireRecordedSpawn(t, a)
				if a.scope().JudgeSession.Open || len(a.records().Judged.Tuples) != 1 {
					t.Errorf("scope mark %+v and %d tuples; want the mark closed and the ruling stored", a.scope().JudgeSession, len(a.records().Judged.Tuples))
				}
			}}},
		}
	}
	ownCommit := func(name, changed string) verifyCase {
		return verifyCase{
			name: name,
			seed: func(t *testing.T, a *askingJudge) {
				marked(a, true, false)
				filekit.WriteIn(t, a.recordsCheckout.Root, changed, "{}")
				a.recordsCheckout.Head, a.recordsChanged = "records-2", []string{changed}
			},
			passes: []verifyPass{{judges: 1}},
		}
	}
	// laterWrite resumes over a change named by the check, and writes the file again before the next entry.
	// wantLater is what the halt over the later write names;
	// empty means the guard leaves the write out and the pass goes on.
	laterWrite := func(name string, liveChair bool, wantLater string) verifyCase {
		edit := func(t *testing.T, a *askingJudge, at time.Time) {
			writeTestFileAt(t, a.codeCheckout.Root, "a.go", "edited at "+at.String(), at)
		}
		second := verifyPass{
			before: func(t *testing.T, a *askingJudge) {
				later := a.deps.Now().Add(6 * time.Minute)
				edit(t, a, later)
				// The clock moves on to the resume, so a resumed judge's window opens after the later write.
				resumedAt := later.Add(4 * time.Minute)
				a.deps.Now = func() time.Time { return resumedAt }
			},
			judges: 1,
		}
		if wantLater != "" {
			second.halt, second.judges = []string{wantLater}, 0
		}
		return verifyCase{
			name: name,
			seed: func(t *testing.T, a *askingJudge) {
				marked(a, true, liveChair)
				edit(t, a, a.deps.Now())
				a.codeCheckout.Changed = []string{"a.go"}
			},
			passes: []verifyPass{{halt: []string{"code: a.go was changed"}}, second},
		}
	}
	return []verifyCase{
		reentered("a live chair is resumed under the recorded spawn id", true, 0, 1),
		reentered("no live chair respawns under the recorded spawn id", false, 1, 0),
		ownCommit("the row's status commit is no judge edit", testStatusRel),
		ownCommit("a friction note commit is no judge edit", testFrictionRel+"/halt.md"),
		ownCommit("a scope record commit is no judge edit", "_lym/drift/scope.json"),
		ownCommit("a judged record commit is no judge edit", "_lym/drift/judged.json"),
		ownCommit("a compare log is no judge edit", "_lym/drift/logs/compare-1.log"),
		{
			name: "a gone snapshot with no live chair takes a new one and goes on under the recorded spawn id",
			seed: func(_ *testing.T, a *askingJudge) {
				marked(a, false, false)
				a.recordsCheckout.Root = a.store.root
				a.onArrival = func() {
					a.recordsCheckout.Head, a.recordsChanged = "records-2", []string{"_lym/drift/scope.json", "_lym/drift/judged.json"}
				}
			},
			passes: []verifyPass{{judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
				if _, found, err := ReadJudgeSnapshot(a.deps); err != nil || !found {
					t.Errorf("ReadJudgeSnapshot() = _, %v, %v; want the new snapshot", found, err)
				}
				if a.scope().SnapshotLost || a.scope().JudgeSession.Open {
					t.Errorf("scope = lost %v, mark %+v; want the flag cleared and the mark closed", a.scope().SnapshotLost, a.scope().JudgeSession)
				}
				requireRecordedSpawn(t, a)
			}}},
		},
		{
			name: "a gone snapshot under a live chair stops recording it lost, and the next entry takes a new snapshot and resumes",
			seed: func(_ *testing.T, a *askingJudge) { marked(a, false, true) },
			passes: []verifyPass{
				{halt: []string{"while its session was live", "cannot be told", "lym loom resume"}, check: func(t *testing.T, a *askingJudge, _ string) {
					if !a.scope().SnapshotLost || a.seats.ResumeCalls != 0 {
						t.Fatalf("snapshot lost %v, %d resumes; want it recorded lost and no judge", a.scope().SnapshotLost, a.seats.ResumeCalls)
					}
				}},
				{check: func(t *testing.T, a *askingJudge, _ string) {
					if a.seats.ResumeCalls != 1 || a.scope().SnapshotLost || a.scope().JudgeSession.Open {
						t.Errorf("%d resumes, lost %v, mark %+v; want the chair resumed, the flag cleared and the mark closed", a.seats.ResumeCalls, a.scope().SnapshotLost, a.scope().JudgeSession)
					}
				}},
			},
		},
		{
			name: "a snapshot gone while the judge ran stops, and the next entry takes a new one",
			seed: func(t *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.onArrival = func() {
					if err := os.RemoveAll(a.deps.JudgeSnapshotDir); err != nil {
						t.Fatal(err)
					}
				}
			},
			passes: []verifyPass{
				{halt: []string{"while its session was live", "lym loom resume"}, judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
					if !a.scope().SnapshotLost || !a.scope().JudgeSession.Open {
						t.Fatalf("snapshot lost %v, mark %+v; want it recorded lost and the mark left open", a.scope().SnapshotLost, a.scope().JudgeSession)
					}
				}},
				{
					before: func(_ *testing.T, a *askingJudge) { a.onArrival = nil },
					judges: 2,
					check: func(t *testing.T, a *askingJudge, _ string) {
						if a.scope().SnapshotLost || a.scope().JudgeSession.Open {
							t.Errorf("lost %v, mark %+v; want the flag cleared and the mark closed", a.scope().SnapshotLost, a.scope().JudgeSession)
						}
						if mark := a.marksAtArrival[1]; mark.CheckedAt != stamp(a.deps.Now()) || mark.GuardHalt != nil {
							t.Errorf("mark at the resumed arrival %+v; want a new window from %s and no guard halt", mark, stamp(a.deps.Now()))
						}
					},
				},
			},
		},
		laterWrite("a resume whose check names a change ends the window there with no live chair", false, ""),
		laterWrite("a resume whose check names a change keeps the window open over a live chair", true, "so by the judge session or a process working beside it"),
	}
}

// judgeEditRows returns the rows for the passes where the judge session changes what it may not,
// and the resumes after.
func judgeEditRows() []verifyCase {
	sessionEdit := func(name string, edit, undo func(t *testing.T, a *askingJudge), fragment string) verifyCase {
		var spawn string
		return verifyCase{
			name: name,
			seed: func(t *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.onArrival = func() { edit(t, a) }
			},
			passes: []verifyPass{
				{halt: []string{fragment, "keeps the snapshot directory", "lym loom resume"}, judges: 1, check: func(t *testing.T, a *askingJudge, reason string) {
					if !strings.Contains(reason, a.deps.JudgeSnapshotDir) || !strings.Contains(reason, a.captureDir) {
						t.Errorf("reason %q does not name the snapshot and capture directories", reason)
					}
					if !a.scope().JudgeSession.Open || len(a.records().Judged.Tuples) != 0 {
						t.Fatalf("scope mark %+v and %d tuples; want the mark left open and nothing stored", a.scope().JudgeSession, len(a.records().Judged.Tuples))
					}
					spawn = a.requests[0].SpawnID
				}},
				// The edit is still there, so the guard stops the resume with no spawn.
				{halt: []string{fragment}, judges: 1},
				{
					before: func(t *testing.T, a *askingJudge) {
						a.onArrival = nil
						undo(t, a)
					},
					judges: 2,
					check: func(t *testing.T, a *askingJudge, _ string) {
						if a.requests[1].SpawnID != spawn || a.scope().JudgeSession.Open {
							t.Errorf("resumed spawn %q, mark %+v; want a respawn under %q and a closed mark", a.requests[1].SpawnID, a.scope().JudgeSession, spawn)
						}
					},
				},
			},
		}
	}
	handEdit := func(file string) verifyCase {
		rel := durableRel(file)
		return verifyCase{
			name: "a hand edit of " + file + " stops and clears with a restore",
			seed: func(t *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.onArrival = func() {
					// An empty judged record serializes as {}, so the edit must differ from that to be a hand edit.
					filekit.WriteIn(t, a.store.root, rel, `{"hand_edit": true}`)
					filekit.WriteIn(t, a.recordsCheckout.Root, rel, `{"hand_edit": true}`)
					a.recordsCheckout.Changed = []string{rel}
				}
			},
			passes: []verifyPass{
				{halt: []string{"records: " + rel + " was changed"}, judges: 1},
				{
					before: func(_ *testing.T, a *askingJudge) { a.onArrival = nil },
					halt:   []string{"lym drift amend <slug> --restore"},
					judges: 1,
				},
				{
					before: func(t *testing.T, a *askingJudge) {
						if err := RestoreRecords(a.deps); err != nil {
							t.Fatalf("RestoreRecords() = %v; want nil", err)
						}
						removeTestFile(t, a.recordsCheckout.Root, rel)
						a.recordsCheckout.Changed = nil
					},
					judges: 2,
				},
			},
		}
	}

	// opened is the fixture's clock, at which the guard first halts, and inWindow the halt's wording of one file's edit.
	var opened time.Time
	inWindow := func(file string) string {
		at := stamp(opened)
		return fmt.Sprintf("code: %s was changed (modified at %s, inside the judge session's window from %s to %s", file, at, at, at)
	}
	editCode := func(t *testing.T, a *askingJudge, rel string, at time.Time) {
		writeTestFileAt(t, a.codeCheckout.Root, rel, "edited at "+at.String(), at)
	}
	fixtureNow := time.Date(2026, 1, 2, 3, 4, 5, 700_000_000, time.UTC)
	later := fixtureNow.Add(6 * time.Minute)

	return []verifyCase{
		sessionEdit("a tracked file the session changes stops until undone",
			func(t *testing.T, a *askingJudge) {
				writeTestFileAt(t, a.codeCheckout.Root, "a.go", "edited", a.deps.Now())
				a.codeCheckout.Changed = []string{"a.go"}
			},
			func(t *testing.T, a *askingJudge) {
				removeTestFile(t, a.codeCheckout.Root, "a.go")
				a.codeCheckout.Changed = nil
			},
			"code: a.go was changed"),
		sessionEdit("an untracked file the session adds stops until undone",
			func(t *testing.T, a *askingJudge) {
				writeTestFileAt(t, a.codeCheckout.Root, "new.txt", "added", a.deps.Now())
				a.codeCheckout.Untracked = []string{"new.txt"}
			},
			func(t *testing.T, a *askingJudge) {
				removeTestFile(t, a.codeCheckout.Root, "new.txt")
				a.codeCheckout.Untracked = nil
			},
			"code: new.txt was added"),
		sessionEdit("a commit on the code side stops until undone",
			func(_ *testing.T, a *askingJudge) { a.commit()() },
			func(_ *testing.T, a *askingJudge) { a.codeCheckout.Head = "code-1" },
			`code: HEAD moved from "code-1" to "code-2"`),
		sessionEdit("a commit on the records side stops until undone",
			func(t *testing.T, a *askingJudge) {
				writeTestFileAt(t, a.recordsCheckout.Root, "notes.md", "added", a.deps.Now())
				a.recordsCheckout.Head, a.recordsChanged = "records-2", []string{"notes.md"}
			},
			func(t *testing.T, a *askingJudge) {
				removeTestFile(t, a.recordsCheckout.Root, "notes.md")
				a.recordsCheckout.Head, a.recordsChanged = "records-1", nil
			},
			"records: notes.md was changed"),
		handEdit(scopeFileName),
		handEdit(judgedFileName),
		{
			name: "a resume names what still differs, what was restored and when each file changed",
			seed: func(t *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				opened = a.deps.Now()
				a.onArrival = func() {
					for _, rel := range []string{"a.go", "b.go", "d.go"} {
						editCode(t, a, rel, opened)
					}
					a.codeCheckout.Changed = []string{"a.go", "b.go", "d.go"}
				}
			},
			passes: []verifyPass{
				{
					halt:   []string{"the judge session changed what it may not", "code: a.go was changed (modified at " + stamp(fixtureNow) + ", inside the judge session's window from "},
					judges: 1,
					check: func(t *testing.T, a *askingJudge, reason string) {
						if !strings.Contains(reason, inWindow("a.go")) {
							t.Errorf("reason %q does not name %q", reason, inWindow("a.go"))
						}
						want := []string{"code: a.go was changed", "code: b.go was changed", "code: d.go was changed"}
						if halt := a.scope().JudgeSession.GuardHalt; halt == nil || halt.At != stamp(opened) || !slices.Equal(halt.Changes, want) {
							t.Fatalf("guard halt %+v; want it at %s naming every file", halt, stamp(opened))
						}
					},
				},
				{
					// d.go is written again after the halt by another process, so its change is no longer the judge's.
					before: func(t *testing.T, a *askingJudge) {
						a.onArrival = nil
						removeTestFile(t, a.codeCheckout.Root, "a.go")
						editCode(t, a, "c.go", later)
						editCode(t, a, "d.go", later)
						a.codeCheckout.Changed = []string{"b.go", "c.go", "d.go"}
					},
					halt: []string{"the resume re-checked the judge guard",
						"restored or accepted since the last check: code: a.go was changed; left out as another process's since the last check: code: d.go was changed;"},
					absent: []string{"c.go"},
					judges: 1,
					check: func(t *testing.T, a *askingJudge, reason string) {
						if !strings.Contains(reason, inWindow("b.go")) {
							t.Errorf("reason %q does not name %q", reason, inWindow("b.go"))
						}
						if halt := a.scope().JudgeSession.GuardHalt; halt == nil || halt.At != stamp(opened) || !slices.Equal(halt.Changes, []string{"code: b.go was changed"}) {
							t.Fatalf("guard halt after the resume %+v; want the first halt's time %s and only b.go", halt, stamp(opened))
						}
					},
				},
				{
					before: func(t *testing.T, a *askingJudge) {
						removeTestFile(t, a.codeCheckout.Root, "b.go")
						a.codeCheckout.Changed = []string{"c.go", "d.go"}
						a.captureFails = true
					},
					halt:     []string{"the current capture did not pass"},
					deferred: true,
					judges:   1,
					check: func(t *testing.T, a *askingJudge, _ string) {
						if mark := a.scope().JudgeSession; !mark.Open || mark.GuardHalt != nil {
							t.Fatalf("mark %+v after a check that found nothing of the judge's; want it open with the guard halt cleared", mark)
						}
					},
				},
				{
					// The fixture's clock stands still, so c.go and d.go would date inside the resumed judge run's window.
					before: func(t *testing.T, a *askingJudge) {
						removeTestFile(t, a.codeCheckout.Root, "c.go")
						removeTestFile(t, a.codeCheckout.Root, "d.go")
						a.codeCheckout.Changed = nil
						a.captureFails = false
					},
					judges: 2,
				},
			},
		},
	}
}

// unjudgedEditRows returns the rows for changes at the bounds of the judge session's window and outside it,
// and for a session that never returned and a baseline edited during the session.
func unjudgedEditRows() []verifyCase {
	editCode := func(t *testing.T, a *askingJudge, rel string, at time.Time) {
		writeTestFileAt(t, a.codeCheckout.Root, rel, "edited at "+at.String(), at)
	}
	// ended is the time the judge of the row's first pass stopped with no ruling.
	requireEndRecorded := func(t *testing.T, a *askingJudge, _ string) {
		t.Helper()
		if got := a.scope().JudgeSession.EndedAt; got != stamp(a.deps.Now()) {
			t.Fatalf("judge ended at %q; want %s", got, stamp(a.deps.Now()))
		}
	}
	requireMarkOpen := func(t *testing.T, a *askingJudge, _ string) {
		t.Helper()
		if !a.scope().JudgeSession.Open {
			t.Fatalf("mark %+v; want it left open", a.scope().JudgeSession)
		}
	}
	var opened, clock, whileHalted time.Time
	badJudgement := func(_ *testing.T, a *askingJudge) {
		a.seedChanged(expectsY)
		a.badJudgement = true
	}
	return []verifyCase{
		{
			name: "a change dated before the session opened is no judge edit",
			seed: func(t *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.onArrival = func() {
					editCode(t, a, "a.go", a.deps.Now().Add(-time.Hour))
					a.codeCheckout.Changed = []string{"a.go"}
				}
			},
			passes: []verifyPass{{judges: 1}},
		},
		{
			name: "a change made before the spawn is no judge edit",
			seed: func(t *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				filekit.WriteIn(t, a.codeCheckout.Root, "a.go", "before")
				a.codeCheckout.Changed = []string{"a.go"}
			},
			passes: []verifyPass{{judges: 1}},
		},
		{
			name: "a change after a judge ended without rulings is no judge edit",
			seed: badJudgement,
			passes: []verifyPass{
				{shedStuck: true, judges: 1, check: requireEndRecorded},
				{
					before: func(t *testing.T, a *askingJudge) {
						later := a.deps.Now().Add(10 * time.Minute)
						editCode(t, a, "a.go", later)
						a.codeCheckout.Changed = []string{"a.go"}
						resumedAt := later.Add(time.Minute)
						a.deps.Now = func() time.Time { return resumedAt }
						a.badJudgement = false
					},
					judges: 2,
				},
			},
		},
		{
			name: "a resumed run's window starts at the check that found nothing",
			seed: func(t *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				opened = a.deps.Now()
				clock = opened
				a.deps.Now = func() time.Time { return clock }
				a.onArrival = func() {
					editCode(t, a, "a.go", opened)
					a.codeCheckout.Changed = []string{"a.go"}
				}
			},
			passes: []verifyPass{
				{halt: []string{"the judge session changed what it may not"}, judges: 1},
				{
					before: func(t *testing.T, a *askingJudge) {
						whileHalted = opened.Add(10 * time.Minute)
						clock = opened.Add(30 * time.Minute)
						removeTestFile(t, a.codeCheckout.Root, "a.go")
						a.codeCheckout.Changed = nil
						a.onArrival = func() {
							editCode(t, a, "b.go", whileHalted)
							editCode(t, a, "c.go", clock)
							a.codeCheckout.Changed = []string{"b.go", "c.go"}
						}
					},
					halt:   []string{"the judge session changed what it may not", "code: c.go was changed (modified at "},
					absent: []string{"b.go"},
					judges: 2,
					check: func(t *testing.T, _ *askingJudge, reason string) {
						resumed := stamp(clock)
						want := fmt.Sprintf("code: c.go was changed (modified at %s, inside the judge session's window from %s to %s", resumed, resumed, resumed)
						if !strings.Contains(reason, want) {
							t.Errorf("reason %q does not name %q", reason, want)
						}
					},
				},
			},
		},
		{
			name: "a resume over a session that never returned names what was restored",
			seed: badJudgement,
			passes: []verifyPass{
				{shedStuck: true, judges: 1, check: requireMarkOpen},
				{
					before: func(t *testing.T, a *askingJudge) {
						for _, rel := range []string{"a.go", "b.go"} {
							writeTestFileAt(t, a.codeCheckout.Root, rel, "edited", a.deps.Now())
						}
						a.codeCheckout.Changed = []string{"a.go", "b.go"}
					},
					halt:   []string{"the judge session changed what it may not"},
					judges: 1,
					check: func(t *testing.T, a *askingJudge, _ string) {
						// The judge's recorded end bounds the window, so the halt records no time.
						want := []string{"code: a.go was changed", "code: b.go was changed"}
						if halt := a.scope().JudgeSession.GuardHalt; halt == nil || halt.At != "" || !slices.Equal(halt.Changes, want) {
							t.Fatalf("guard halt %+v; want the changes of both files and no time", halt)
						}
					},
				},
				{
					before: func(t *testing.T, a *askingJudge) {
						removeTestFile(t, a.codeCheckout.Root, "a.go")
						a.codeCheckout.Changed = []string{"b.go"}
					},
					halt:   []string{"the resume re-checked the judge guard", "restored or accepted since the last check: code: a.go was changed"},
					judges: 1,
				},
			},
		},
		{
			name: "a goto onto the row takes a fresh snapshot and window",
			seed: func(t *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				before := len(a.store.commits)
				if err := ReopenJudgeWindow(a.deps); err != nil || len(a.store.commits) != before {
					t.Fatalf("ReopenJudgeWindow() with no open session = %v, %d new commits; want nil and none", err, len(a.store.commits)-before)
				}
				a.badJudgement = true
			},
			passes: []verifyPass{
				{shedStuck: true, judges: 1, check: requireMarkOpen},
				{
					before: func(t *testing.T, a *askingJudge) {
						// The code the run committed after the halt moved HEAD past the snapshot's.
						a.codeCheckout.Head = "code-2"
						a.badJudgement = false
						filekit.Write(t, a.paths.Scope, `{"scope":"full"}`)
						if err := ReopenJudgeWindow(a.deps); !errors.Is(err, ErrRecordsDiffer) {
							t.Fatalf("ReopenJudgeWindow() over hand-edited records = %v; want %v", err, ErrRecordsDiffer)
						}
						if err := RestoreRecords(a.deps); err != nil {
							t.Fatalf("RestoreRecords() = %v; want nil", err)
						}
						if err := ReopenJudgeWindow(a.deps); err != nil || !a.scope().SnapshotLost {
							t.Fatalf("ReopenJudgeWindow() = %v, snapshot lost %v; want nil and the snapshot set aside", err, a.scope().SnapshotLost)
						}
					},
					judges: 2,
				},
			},
		},
		{
			name: "a baseline edited during the session stops naming defer",
			seed: func(t *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.onArrival = func() { writeTree(t, a.paths.BaselineDir, map[string]string{"a.txt": "x=1\ny=9\n"}) }
			},
			passes: []verifyPass{{halt: []string{"lym drift defer"}, deferred: true, judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
				if !a.scope().JudgeSession.Open || len(a.records().Judged.Tuples) != 0 {
					t.Errorf("scope mark %+v and %d tuples; want the mark left open and nothing stored", a.scope().JudgeSession, len(a.records().Judged.Tuples))
				}
			}}},
		},
	}
}

// endedAskPass returns the pass halted by a judge ask that ended in state:
// no ruling stored, judgement.yaml kept and the session mark open.
func endedAskPass(state burlerengine.ParentAskState) verifyPass {
	return verifyPass{
		halt:   []string{"the judge's ask", "ended " + string(state), "lym loom resume"},
		judges: 1,
		check: func(t *testing.T, a *askingJudge, _ string) {
			t.Helper()
			records := a.records()
			if len(records.Judged.Tuples) != 0 || len(records.Judged.Cases) != 0 || a.judgementGone() || !records.Scope.JudgeSession.Open {
				t.Errorf("tuples %d, cases %d, judgement gone %v, mark %+v; want no ruling stored, judgement.yaml kept and the mark open",
					len(records.Judged.Tuples), len(records.Judged.Cases), a.judgementGone(), records.Scope.JudgeSession)
			}
		},
	}
}

// timedOutPass returns the pass whose first ask times out before any answer.
func timedOutPass() verifyPass {
	pass := endedAskPass(burlerengine.ParentAskTimeout)
	pass.before = func(_ *testing.T, a *askingJudge) { a.atArrival[2] = a.moveClockPastTheWait }
	return pass
}

// requireJudgeGates checks the names of the gate entries of the judge's table number run, counted from 0.
func requireJudgeGates(t *testing.T, a *askingJudge, run int, want ...string) {
	t.Helper()
	var got []string
	for _, entry := range a.seats.GotTables[run].Gate {
		got = append(got, entry.Name)
	}
	if !slices.Equal(got, want) {
		t.Errorf("judge table gate entries = %v; want %v", got, want)
	}
}

// parentAskRows returns the rows for the passes where the judge asks the run's parent orch, and the resumes after.
func parentAskRows() []verifyCase {
	changed := func(_ *testing.T, a *askingJudge) { a.seedChanged(expectsY) }

	// endsUnanswered is a first ask that ends in state without an answer; arrive sets up how.
	endsUnanswered := func(name string, state burlerengine.ParentAskState, noStrand bool, arrive func(a *askingJudge)) verifyCase {
		pass := endedAskPass(state)
		halted := pass.check
		pass.check = func(t *testing.T, a *askingJudge, reason string) {
			if asks := a.asks(); len(asks) != 1 || asks[0].State != state {
				t.Fatalf("asks = %+v; want one ask in state %s", asks, state)
			}
			halted(t, a, reason)
		}
		return verifyCase{
			name: name, asks: true, noStrand: noStrand,
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				arrive(a)
			},
			passes: []verifyPass{pass},
		}
	}

	// answeredResume halts on a timed-out ask, and the resume asks again over the same rulings and stores them on the answer.
	answeredResume := func(command bool) verifyCase {
		var runsBefore int
		resume := verifyPass{
			before: func(_ *testing.T, a *askingJudge) {
				runsBefore = a.runs()
				a.onSleep(a.answerLatestSatisfied)
			},
			judges: 1,
			check: func(t *testing.T, a *askingJudge, _ string) {
				asks := a.asks()
				if len(asks) != 2 || !asks[0].Cleared || asks[0].State != burlerengine.ParentAskTimeout ||
					asks[1].Round != 2 || asks[1].Digest != asks[0].Digest || asks[1].State != burlerengine.ParentAskDone || asks[1].Cleared {
					t.Errorf("asks = %+v; want the timed-out ask cleared and a done ask of round 2 over the same digest", asks)
				}
				if a.runs() != runsBefore || a.sleeps != 1 {
					t.Errorf("%d runs after %d before and %d waits; want no seat started and one wait", a.runs(), runsBefore, a.sleeps)
				}
				stored := len(a.records().Judged.Tuples)
				if command {
					stored = len(a.records().Judged.Cases)
				}
				if stored != 1 || a.scope().JudgeSession.Open || !a.judgementGone() {
					t.Errorf("%d stored rulings, mark %+v, judgement gone %v; want the ruling stored, the mark closed and judgement.yaml removed", stored, a.scope().JudgeSession, a.judgementGone())
				}
			},
		}
		if !command {
			return verifyCase{
				name: "a resume clears the ended ask, asks again over the same rulings and stores them on the answer", asks: true,
				seed: changed, passes: []verifyPass{timedOutPass(), resume},
			}
		}
		resume.halt = []string{"does not match"}
		return verifyCase{
			name: "under diff command an ask that ends unanswered halts, and a resume asks again", asks: true,
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedCommand()
				a.caseRulings = map[string]Ruling{"a.txt": RulingNoMatch}
			},
			passes: []verifyPass{timedOutPass(), resume},
		}
	}

	var runsBefore int
	again := endedAskPass(burlerengine.ParentAskTimeout)
	halted := again.check
	again.before = func(_ *testing.T, a *askingJudge) { a.onSleep(a.moveClockPastTheWait) }
	again.check = func(t *testing.T, a *askingJudge, reason string) {
		halted(t, a, reason)
		if asks := a.asks(); len(asks) != 2 || asks[1].State != burlerengine.ParentAskTimeout || asks[1].Cleared {
			t.Errorf("asks = %+v; want the new ask timed out and not cleared", asks)
		}
	}
	requireNoFurtherSeat := func(t *testing.T, a *askingJudge, _ string) {
		if asks := a.asks(); len(asks) != 2 || asks[1].State != burlerengine.ParentAskDone || a.runs() != runsBefore || len(a.records().Judged.Tuples) != 1 {
			t.Errorf("asks = %+v, %d runs after %d before and %d stored tuples; want no further ask, no seat and the rulings stored", asks, a.runs(), runsBefore, len(a.records().Judged.Tuples))
		}
	}
	// carriesNone is a judge whose table holds the judgement entry alone and that records no ask.
	carriesNone := func(name string, off func(a *askingJudge)) verifyCase {
		return verifyCase{
			name: name, asks: true,
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				off(a)
			},
			passes: []verifyPass{{judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
				requireJudgeGates(t, a, 0, "judgement")
				if asks := a.asks(); len(asks) != 0 {
					t.Errorf("asks = %+v; want none", asks)
				}
			}}},
		}
	}

	return []verifyCase{
		endsUnanswered("an ask that times out halts before the rulings are stored", burlerengine.ParentAskTimeout, false,
			func(a *askingJudge) { a.atArrival[2] = a.moveClockPastTheWait }),
		endsUnanswered("an ask that is not sent halts before the rulings are stored", burlerengine.ParentAskNotSent, false,
			func(a *askingJudge) { a.atArrival[1] = func() { a.clock = a.clock.Add(judgeTimeout) } }),
		endsUnanswered("an ask with no parent strand halts before the rulings are stored", burlerengine.ParentAskNoParent, true,
			func(*askingJudge) {}),
		endsUnanswered("an ask that is undelivered halts before the rulings are stored", burlerengine.ParentAskUndelivered, false,
			func(a *askingJudge) {
				a.deps.JudgeParent.Post = func(string, string) error { return errors.New("creel: may not sign as the program") }
			}),
		{
			name: "a satisfied answer to the ask stores the rulings", asks: true,
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.atArrival[2] = a.answerLatestSatisfied
			},
			passes: []verifyPass{{judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
				if asks := a.asks(); len(asks) != 1 || asks[0].State != burlerengine.ParentAskDone || len(a.records().Judged.Tuples) != 1 {
					t.Errorf("asks = %+v and %d stored tuples; want one done ask and the rulings stored", asks, len(a.records().Judged.Tuples))
				}
				requireJudgeGates(t, a, 0, "judgement", ParentAgreementEntryName)
			}}},
		},
		{
			// A wait of two judge timeouts, so the run's start is what ends the ask.
			name: "the ask's deadline is capped to the judge run's start plus its timeout less the margin", asks: true,
			seed: func(_ *testing.T, a *askingJudge) {
				a.seedChanged(expectsY)
				a.config.JudgeParentTimeoutMin = int(2 * judgeTimeout / time.Minute)
				a.atArrival[2] = a.answerLatestSatisfied
			},
			passes: []verifyPass{{judges: 1, check: func(t *testing.T, a *askingJudge, _ string) {
				want := a.clock.Add(judgeTimeout - judgeParentMargin)
				if asks := a.asks(); len(asks) != 1 || !asks[0].Deadline.Equal(want) {
					t.Errorf("asks = %+v; want one with its deadline at %v", asks, want)
				}
			}}},
		},
		carriesNone("with the key off and no ask the judge's table carries no agreement entry",
			func(a *askingJudge) { a.config.JudgeAskParent = false }),
		carriesNone("with no parent seat the judge's table carries no agreement entry",
			func(a *askingJudge) { a.deps.JudgeParent = nil }),
		{
			name: "with the key off a held ask is still asked about again", asks: true,
			seed: changed,
			passes: []verifyPass{
				timedOutPass(),
				{
					before: func(_ *testing.T, a *askingJudge) {
						a.config.JudgeAskParent = false
						a.onSleep(a.answerLatestSatisfied)
					},
					judges: 1,
					check: func(t *testing.T, a *askingJudge, _ string) {
						if asks := a.asks(); len(asks) != 2 || asks[1].State != burlerengine.ParentAskDone {
							t.Errorf("asks = %+v; want a second ask, answered", asks)
						}
					},
				},
			},
		},
		{
			name: "with the key off a held ask keeps the agreement entry in a respawned judge's table", asks: true,
			seed: changed,
			passes: []verifyPass{
				timedOutPass(),
				{
					// With judgement.yaml gone there are no rulings to ask over again, so the judge is respawned.
					before: func(t *testing.T, a *askingJudge) {
						a.config.JudgeAskParent = false
						if err := os.Remove(a.paths.Judgement); err != nil {
							t.Fatal(err)
						}
					},
					anyOutcome: true,
					judges:     2,
					check: func(t *testing.T, a *askingJudge, _ string) {
						requireJudgeGates(t, a, 1, "judgement", ParentAgreementEntryName)
					},
				},
			},
		},
		answeredResume(false),
		answeredResume(true),
		{
			name: "a resume's guard check leaves out a file written while the judge waited on its ask", asks: true,
			seed: changed,
			passes: []verifyPass{
				timedOutPass(),
				{
					before: func(t *testing.T, a *askingJudge) {
						asked := a.asks()[0].AskedAt
						writeTestFileAt(t, a.codeCheckout.Root, "a.go", "edited while the judge waited", asked.Add(10*time.Minute))
						a.codeCheckout.Changed = []string{"a.go"}
						a.onSleep(a.answerLatestSatisfied)
					},
					judges: 1,
				},
			},
		},
		{
			name: "a resume whose new ask ends unanswered halts again", asks: true,
			seed: changed, passes: []verifyPass{timedOutPass(), again},
		},
		{
			name: "a resume after a kill mid-wait continues the open ask and records no further one", asks: true,
			seed: changed,
			passes: []verifyPass{
				timedOutPass(),
				{
					before: func(t *testing.T, a *askingJudge) {
						first := a.asks()[0]
						if err := burlerengine.ClearParentAsk(a.files, first.Number); err != nil {
							t.Fatalf("ClearParentAsk() error = %v; want nil", err)
						}
						open := burlerengine.ParentAsk{Round: 2, Seed: first.Seed, Tag: first.Tag, Digest: first.Digest, State: burlerengine.ParentAskOpen, Strand: first.Strand, AskedAt: a.clock, Deadline: a.clock.Add(parentAskWait)}
						if _, err := burlerengine.RecordParentAsk(a.files, open); err != nil {
							t.Fatalf("RecordParentAsk() error = %v; want nil", err)
						}
						runsBefore = a.runs()
						a.onSleep(a.answerLatestSatisfied)
					},
					judges: 1,
					check:  requireNoFurtherSeat,
				},
			},
		},
		{
			name: "a resume over a lost snapshot starts the judge as today", asks: true,
			seed: changed,
			passes: []verifyPass{
				timedOutPass(),
				{
					before: func(t *testing.T, a *askingJudge) {
						err := WriteRecords(a.deps, func(scope *ScopeRecord, _ *JudgedRecord) error {
							scope.SnapshotLost = true
							return nil
						})
						if err != nil {
							t.Fatalf("WriteRecords() error = %v; want nil", err)
						}
					},
					anyOutcome: true,
					judges:     2,
				},
			},
		},
	}
}

// parentAskWait is the drift.judge_parent_timeout_min of the parent-ask rows' config.
const parentAskWait = 30 * time.Minute

// askingJudge is a verifyFixture whose judge asks the run's parent orch, over a clock the rows move.
// A row whose judge asks no parent holds only the fixture.
type askingJudge struct {
	*verifyFixture
	files burlerengine.ParentReviewFiles
	// clock is the time the pass and the parent seat read.
	clock time.Time
	// arrivals counts the judge's arrivals from 1, and atArrival holds the action to run at an arrival by that number.
	arrivals  int
	atArrival map[int]func()
	// sleeps counts the waits of a resume.
	sleeps int
}

// newAskingJudge returns a fixture whose parent seat records no orch strand when noParent is set.
// Its config has the judge ask the parent.
func newAskingJudge(t *testing.T, noParent bool) *askingJudge {
	t.Helper()
	f := newVerifyFixture(t)
	a := &askingJudge{verifyFixture: f, files: burlerengine.ParentReviewFilesOf(t.TempDir()), clock: f.deps.Now(), atArrival: map[int]func(){}}
	f.config.JudgeAskParent, f.config.JudgeParentTimeoutMin = true, int(parentAskWait/time.Minute)
	f.deps.Now = func() time.Time { return a.clock }
	f.deps.JudgeParent = &JudgeParentSeat{
		Files:   a.files,
		Slug:    judgeParentSlug,
		Resolve: func() (string, bool, error) { return judgeParentStrand, !noParent, nil },
		Post:    func(string, string) error { return nil },
	}
	f.onArrival = func() {
		a.arrivals++
		if action := a.atArrival[a.arrivals]; action != nil {
			action()
		}
	}
	return a
}

// asks reads the asks the run recorded, oldest first.
func (a *askingJudge) asks() []burlerengine.ParentAsk {
	a.t.Helper()
	record, _, err := burlerengine.ReadParentAsks(a.files)
	if err != nil {
		a.t.Fatalf("ReadParentAsks() error = %v; want nil", err)
	}
	return record.Asks
}

// answerLatestSatisfied answers the latest ask with a satisfied report at the clock's time.
func (a *askingJudge) answerLatestSatisfied() {
	a.t.Helper()
	asks := a.asks()
	if _, err := burlerengine.AnswerParentAsk(a.files, asks[len(asks)-1].Number, a.clock, nil); err != nil {
		a.t.Fatalf("AnswerParentAsk() error = %v; want nil", err)
	}
}

// onSleep sets the resume's wait to run action and return at once.
func (a *askingJudge) onSleep(action func()) {
	a.deps.Sleep = func(context.Context, time.Duration) error {
		a.sleeps++
		action()
		return nil
	}
}

// moveClockPastTheWait moves the clock past the ask's deadline.
func (a *askingJudge) moveClockPastTheWait() { a.clock = a.clock.Add(parentAskWait + time.Minute) }

// runs counts the seat runner's runs and resumes.
func (a *askingJudge) runs() int { return a.seats.Calls + a.seats.ResumeCalls }
